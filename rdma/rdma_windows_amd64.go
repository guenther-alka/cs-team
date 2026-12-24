// Package rdma: listener and reliable message connections on NetworkDirect (Windows), for first tests. Same API as on
// Linux. The driver DLL of the NIC vendor runs in a helper process (helper_windows_amd64.go): if it crashes or hangs,
// the RDMA connections end and nothing else. This side only moves messages and shared memory.
package rdma

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	chunk    = 1 << 20 // one file access per buffer descriptor: every message to the helper costs time
	maxConns = 64      // per listener; every connection holds about 19 MB of locked memory
	maxPeer  = 16      // per client address, a Windows client uses 2 to 4
)

type Listener struct {
	ip           net.IP
	port         int
	recv, packet int
	ready        chan *Conn
	done         chan struct{}

	mu     sync.Mutex
	p      *process
	closed bool
}

// process: one run of the helper
type process struct {
	l     *Listener
	cmd   *exec.Cmd
	h     syscall.Handle // for DuplicateHandle
	job   uintptr
	wmu   sync.Mutex
	in    io.WriteCloser
	mu    sync.Mutex
	conns map[uint32]*Conn
	start chan error
	pong  chan struct{}
	dead  chan struct{}

	refused time.Time // last log entry about a refused connection
}

// live: addresses with a running listener; only these are offered to clients
var live = struct {
	sync.Mutex
	m map[string]int
}{m: map[string]int{}}

func (l *Listener) setLive(d int) {
	live.Lock()
	live.m[l.ip.String()] += d
	live.Unlock()
}

// Capable: clients can reach SMB Direct on this local address
func Capable(ip string) bool {
	a := net.ParseIP(ip)
	live.Lock()
	defer live.Unlock()
	return a != nil && live.m[a.String()] > 0
}

// Listen: addr like "10.0.0.1:5445"; without an address the first RDMA address of this host
func Listen(addr string, recv, packet int) (*Listener, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, err
	}
	l := &Listener{port: int(n), recv: recv, packet: packet, ready: make(chan *Conn), done: make(chan struct{})}
	if host != "" {
		if l.ip = net.ParseIP(host); l.ip == nil {
			return nil, errors.New("rdma: not an IP address: " + host)
		}
	} else if d := Devices(); len(d) > 0 {
		l.ip = net.ParseIP(d[0].Name)
	} else {
		return nil, errors.New("rdma: no RDMA address found")
	}
	if l.p, err = l.spawn(); err != nil {
		return nil, err
	}
	l.setLive(1)
	go l.supervise()
	return l, nil
}

// supervise: a crashed helper is started again, but not for ever
func (l *Listener) supervise() {
	defer l.setLive(-1)
	defer l.Close()
	var last []time.Time
	for p := l.p; ; {
		p.watch()
		if l.isClosed() {
			return
		}
		now := time.Now()
		last = append(last, now)
		for now.Sub(last[0]) > 10*time.Minute {
			last = last[1:]
		}
		if len(last) > 5 {
			log.Printf("rdma: helper process failed %d times in 10 minutes, SMB Direct stays off until the next start", len(last))
			return
		}
		log.Printf("rdma: helper process ended (%v), starting it again", p.cmd.ProcessState)
		for i := 1; ; i++ {
			select {
			case <-time.After(time.Duration(i) * time.Second):
			case <-l.done:
				return
			}
			np, err := l.spawn()
			if err != nil {
				if log.Printf("rdma: restart: %v", err); i == 5 {
					return
				}
				continue
			}
			l.mu.Lock()
			l.p = np
			closed := l.closed
			l.mu.Unlock()
			if p = np; closed {
				np.kill()
				return
			}
			log.Printf("rdma: helper process runs again (pid %d)", np.cmd.Process.Pid)
			break
		}
	}
}

// watch: until the helper has ended; one that does not answer any more is stopped
func (p *process) watch() {
	for {
		select {
		case <-p.dead:
			return
		case <-time.After(5 * time.Second):
		}
		go p.command(msg{op: cmdPing})
		select {
		case <-p.dead:
			return
		case <-p.pong:
		case <-time.After(15 * time.Second):
			log.Printf("rdma: helper process does not answer, stopping it")
			p.kill()
			<-p.dead
			return
		}
	}
}

// helperEnv: the environment without the settings of cs-team (S3 keys, passwords)
func helperEnv() (l []string) {
	for _, e := range os.Environ() {
		if k := strings.ToUpper(e); !strings.HasPrefix(k, "CS_") && !strings.HasPrefix(k, "S3_") {
			l = append(l, e)
		}
	}
	return l
}

func helperCmd(arg ...string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, append([]string{helperArg}, arg...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = helperEnv()
	return cmd, nil
}

func (l *Listener) spawn() (*process, error) {
	p := &process{l: l, conns: map[uint32]*Conn{}, start: make(chan error, 1), pong: make(chan struct{}, 1), dead: make(chan struct{})}
	var err error
	if p.cmd, err = helperCmd(); err != nil {
		return nil, err
	}
	if p.in, err = p.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := p.cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := p.cmd.Start(); err != nil {
		return nil, err
	}
	p.job = jobFor(p.cmd.Process.Pid)
	p.h, err = syscall.OpenProcess(0x100040, false, uint32(p.cmd.Process.Pid)) // SYNCHRONIZE, PROCESS_DUP_HANDLE
	logged := make(chan struct{})
	go func() { // messages of the helper, after a crash the stack
		defer close(logged)
		s := bufio.NewScanner(stderr)
		for s.Scan() {
			log.Print(s.Text())
		}
		io.Copy(io.Discard, stderr)
	}()
	go p.run(out, logged)
	if err == nil {
		m := msg{op: cmdListen, idx: uint32(l.recv), n: uint32(l.packet), port: uint16(l.port)}
		copy(m.ip[:], l.ip.To16())
		p.command(m)
		select {
		case err = <-p.start:
		case <-p.dead:
			err = errors.New("rdma: helper process ended at start (see log)")
		case <-time.After(15 * time.Second):
			err = errors.New("rdma: helper process does not answer")
		}
	}
	if err != nil {
		p.kill()
		<-p.dead
		return nil, err
	}
	return p, nil
}

// jobFor: the helper ends together with this process, also after a crash; 0 = without it
func jobFor(pid int) uintptr {
	job, _, _ := k32.NewProc("CreateJobObjectW").Call(0, 0)
	if job == 0 {
		return 0
	}
	var info [144]byte                                       // JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	binary.LittleEndian.PutUint32(info[16:], 0x2000)         // KILL_ON_JOB_CLOSE
	h, err := syscall.OpenProcess(0x101, false, uint32(pid)) // PROCESS_SET_QUOTA, PROCESS_TERMINATE
	if err == nil {
		k32.NewProc("SetInformationJobObject").Call(job, 9, uintptr(unsafe.Pointer(&info[0])), uintptr(len(info)))
		k32.NewProc("AssignProcessToJobObject").Call(job, uintptr(h))
		syscall.CloseHandle(h)
	}
	return job
}

func (p *process) kill() {
	p.cmd.Process.Kill()
	p.in.Close()
}

func (p *process) command(l ...msg) error {
	b := make([]byte, len(l)*msgSize)
	for i := range l {
		l[i].put(b[i*msgSize:])
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, err := p.in.Write(b)
	return err
}

// run: the events of the helper; when it has ended, its connections end too
func (p *process) run(out io.Reader, logged chan struct{}) {
	func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("rdma events: panic: %v\n%s", r, debug.Stack())
			}
		}()
		r := bufio.NewReaderSize(out, 64<<10)
		var b [msgSize]byte
		for {
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return
			}
			var m msg
			m.get(b[:])
			p.event(&m)
		}
	}()
	p.kill()
	<-logged
	p.cmd.Wait()
	syscall.CloseHandle(p.h)
	if p.job != 0 {
		syscall.CloseHandle(syscall.Handle(p.job))
	}
	p.mu.Lock()
	all := p.conns
	p.conns = map[uint32]*Conn{}
	p.mu.Unlock()
	for _, c := range all {
		c.fail(errors.New("rdma: helper process ended"))
		close(c.freed)
	}
	close(p.dead)
}

func (p *process) event(m *msg) {
	switch m.op {
	case evListen:
		var err error
		if m.status != 0 {
			err = errors.New("rdma: listen failed (see log)")
		}
		select {
		case p.start <- err:
		default:
		}
		return
	case evPong:
		select {
		case p.pong <- struct{}{}:
		default:
		}
		return
	case evRequest:
		p.request(m)
		return
	}
	p.mu.Lock()
	c := p.conns[m.conn]
	p.mu.Unlock()
	if c == nil {
		return
	}
	switch m.op {
	case evAccepted:
		if m.status != 0 {
			c.fail(errors.New("rdma: accept failed (see log)"))
			return
		}
		c.timer.Stop()
		go func() {
			select {
			case p.l.ready <- c:
			case <-c.done:
			case <-p.l.done:
				c.Close()
			}
		}()
	case evGone:
		if m.status != 0 {
			c.fail(fmt.Errorf("rdma: status 0x%08x", m.status))
		}
		c.fail(io.EOF)
	case evFreed:
		p.mu.Lock()
		delete(p.conns, m.conn)
		p.mu.Unlock()
		close(c.freed)
	case evDone:
		c.completion(m)
	}
}

func (p *process) request(m *msg) {
	peer := net.IP(m.ip[:])
	p.mu.Lock()
	n, same := len(p.conns), 0
	for _, c := range p.conns {
		if c.remote.(*net.TCPAddr).IP.Equal(peer) {
			same++
		}
	}
	p.mu.Unlock()
	err := fmt.Errorf("already %d connections, %d from %v", n, same, peer)
	if n < maxConns && same < maxPeer {
		var c *Conn
		if c, err = p.newConn(m); err == nil {
			p.mu.Lock()
			p.conns[m.conn] = c
			p.mu.Unlock()
			c.accept()
			return
		}
	}
	if time.Since(p.refused) > 10*time.Second { // no flood in the log
		log.Printf("rdma accept: %v", err)
		p.refused = time.Now()
	}
	go p.command(msg{op: cmdClose, conn: m.conn})
}

func (l *Listener) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

func (l *Listener) Accept() (*Conn, error) {
	select {
	case c := <-l.ready:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close: ends the helper; its port is free again afterwards
func (l *Listener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	close(l.done)
	p := l.p
	l.mu.Unlock()
	p.kill()
	select {
	case <-p.dead:
	case <-time.After(5 * time.Second):
	}
	return nil
}

type message struct{ i, n int }

type Conn struct {
	p             *process
	id            uint32
	local, remote net.Addr
	view          uintptr
	mapping       syscall.Handle
	child         syscall.Handle // the same memory, handle of the helper
	timer         *time.Timer    // accept has to end in time

	mu    sync.RWMutex // held for reading around every use of the shared memory
	gone  bool
	once  sync.Once
	err   error
	done  chan struct{}
	freed chan struct{}
	recv  chan message
	send  chan int   // free send buffers
	data  chan int   // free RDMA buffers
	res   []chan int // completions per RDMA buffer
}

func (p *process) newConn(m *msg) (*Conn, error) {
	l := p.l
	n := shmSize(l.recv, l.packet)
	h, _, err := pMapping.Call(^uintptr(0), 0, 4, 0, uintptr(n), 0) // memory of the page file, no name
	if h == 0 {
		return nil, fmt.Errorf("CreateFileMapping: %w", err)
	}
	view, err := mapView(h, n)
	if err != nil {
		syscall.CloseHandle(syscall.Handle(h))
		return nil, err
	}
	c := &Conn{p: p, id: m.conn, view: view, mapping: syscall.Handle(h), done: make(chan struct{}), freed: make(chan struct{}),
		recv: make(chan message, l.recv), send: make(chan int, sendBuffers), data: make(chan int, dataBuffers),
		local:  &net.TCPAddr{IP: l.ip, Port: l.port},
		remote: &net.TCPAddr{IP: append(net.IP(nil), m.ip[:]...), Port: int(m.port)}}
	self, _ := syscall.GetCurrentProcess()
	if err := syscall.DuplicateHandle(self, c.mapping, p.h, &c.child, 0, false, 2); err != nil {
		c.unmap()
		return nil, fmt.Errorf("DuplicateHandle: %w", err)
	}
	for i := 0; i < sendBuffers; i++ {
		c.send <- i
	}
	for i := 0; i < dataBuffers; i++ {
		c.data <- i
		c.res = append(c.res, make(chan int, slots))
	}
	return c, nil
}

func (c *Conn) accept() {
	c.timer = time.AfterFunc(15*time.Second, func() { c.fail(errors.New("rdma: accept timed out")) })
	go c.cleanup()
	go c.p.command(msg{op: cmdAccept, conn: c.id, addr: uint64(c.child)}) // the loop of the events must never block
}

func (c *Conn) unmap() {
	pUnmap.Call(c.view)
	syscall.CloseHandle(c.mapping)
}

// cleanup: after an error or Close; a helper that does not release the connection hangs and is stopped
func (c *Conn) cleanup() {
	<-c.done
	c.timer.Stop()
	go c.p.command(msg{op: cmdClose, conn: c.id}) // may block with a hanging helper
	select {
	case <-c.freed:
	case <-time.After(20 * time.Second):
		log.Printf("rdma: helper process does not release connection %d, stopping it", c.id)
		c.p.kill()
		<-c.freed
	}
	c.mu.Lock()
	c.gone = true
	c.unmap()
	c.mu.Unlock()
}

// completion: the numbers come from the helper and are checked like those of a stranger
func (c *Conn) completion(m *msg) {
	if m.status != 0 {
		c.fail(fmt.Errorf("rdma completion: 0x%08x (kind %d)", m.status, m.flag))
		return
	}
	ok := false
	switch {
	case m.flag == kindRecv && int(m.idx) < c.p.l.recv && int(m.n) <= c.p.l.packet:
		select {
		case c.recv <- message{int(m.idx), int(m.n)}:
			ok = true
		default:
		}
	case m.flag == kindSend && m.idx < sendBuffers:
		select {
		case c.send <- int(m.idx):
			ok = true
		default:
		}
	case m.flag == kindData && m.idx < dataBuffers*slots:
		select {
		case c.res[m.idx/slots] <- 0:
			ok = true
		default:
		}
	}
	if !ok {
		c.fail(fmt.Errorf("rdma completion: unexpected (kind %d, buffer %d, %d bytes)", m.flag, m.idx, m.n))
	}
}

func (c *Conn) fail(err error) {
	c.once.Do(func() {
		c.err = err
		close(c.done)
	})
}

// use: run f while the shared memory is valid
func (c *Conn) use(f func() error) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.gone {
		return net.ErrClosed
	}
	return f()
}

// NoInvalidate: NetworkDirect version 1 drivers cannot end the memory registration of the client with a reply
func (c *Conn) NoInvalidate() bool { return true }

// Recv: the next message; its receive buffer is posted again before Recv returns
func (c *Conn) Recv() (b []byte, err error) {
	var m message
	select {
	case m = <-c.recv:
	case <-c.done:
		return nil, c.err
	}
	err = c.use(func() error {
		b = append([]byte(nil), bytesAt(c.view+uintptr(m.i*c.p.l.packet), m.n)...)
		return c.p.command(msg{op: cmdRecv, conn: c.id, idx: uint32(m.i)})
	})
	return b, err
}

func (c *Conn) Send(b []byte, _ uint32) error {
	l := c.p.l
	if len(b) > l.packet {
		return errors.New("rdma: message larger than the send buffer")
	}
	var i int
	select {
	case i = <-c.send:
	case <-c.done:
		return c.err
	}
	return c.use(func() error {
		copy(bytesAt(c.view+uintptr(sendOff(l.recv, l.packet)+i*l.packet), len(b)), b)
		return c.p.command(msg{op: cmdSend, conn: c.id, idx: uint32(i), n: uint32(len(b))})
	})
}

// buffer: a free RDMA buffer; it goes back with release. Only use mem inside of use.
func (c *Conn) buffer() (i int, mem []byte, err error) {
	select {
	case i = <-c.data:
	case <-c.done:
		return 0, nil, c.err
	}
	return i, bytesAt(c.view+uintptr(dataOff(c.p.l.recv, c.p.l.packet)+i*dataSize), dataSize), nil
}

// release: buffer i is free again when its k outstanding transfers have ended. Without this a later transfer
// would take their completions for its own.
func (c *Conn) release(i, k int) {
	for ; k > 0; k-- {
		select {
		case <-c.res[i]:
		case <-c.done:
			return
		}
	}
	c.data <- i
}

// ReadRemote: read n bytes, described by up to 16 pieces of client memory, into one buffer; use gets all of it at once
func (c *Conn) ReadRemote(n int, addr []uint64, rkey []uint32, size []int, use func(b []byte) error) error {
	if n <= 0 || n > dataSize {
		return errors.New("rdma: bad transfer size")
	}
	if len(size) > slots {
		return errors.New("rdma: too many buffer descriptors")
	}
	i, mem, err := c.buffer()
	if err != nil {
		return err
	}
	var l []msg
	at := 0
	for j, s := range size { // a piece is never larger than chunk
		if s <= 0 || s > chunk || at+s > n {
			c.data <- i
			return errors.New("rdma: bad buffer descriptor")
		}
		l = append(l, msg{op: cmdRDMA, conn: c.id, idx: uint32(i*slots + j), off: uint32(at), n: uint32(s), addr: addr[j], key: rkey[j]})
		at += s
	}
	if err := c.p.command(l...); err != nil {
		c.fail(err) // unknown how much the helper got: the buffer cannot be used again
		return err
	}
	for range l {
		select {
		case <-c.res[i]:
		case <-c.done:
			return c.err
		}
	}
	err = c.use(func() error { return use(mem[:n]) })
	c.data <- i
	return err
}

// WriteRemote: as WriteGather with one piece of client memory
func (c *Conn) WriteRemote(n int, addr uint64, rkey uint32, fill func(off int, b []byte) (int, error)) (int, error) {
	return c.WriteGather(n, []uint64{addr}, []uint32{rkey}, []int{n}, func(b []byte) (int, error) { return fill(0, b) })
}

// WriteGather: fill provides the data and returns how much it put into b (less at the end of the file); it goes to up to
// 16 pieces of client memory. It does not wait for the transfer: the reply is sent afterwards on the same connection and
// cannot overtake it; if the transfer fails, the connection ends and the reply never arrives.
func (c *Conn) WriteGather(n int, addr []uint64, rkey []uint32, size []int, fill func(b []byte) (int, error)) (int, error) {
	if n <= 0 || n > dataSize || len(size) > slots {
		return 0, errors.New("rdma: bad transfer size")
	}
	i, mem, err := c.buffer()
	if err != nil {
		return 0, err
	}
	got := 0
	if err = c.use(func() (e error) { got, e = fill(mem[:n]); return }); err != nil || got <= 0 {
		c.data <- i
		return 0, err
	}
	var l []msg
	at := 0
	for j := 0; j < len(size) && at < got; j++ {
		k := min(size[j], got-at)
		if k <= 0 {
			break
		}
		l = append(l, msg{op: cmdRDMA, flag: 1, conn: c.id, idx: uint32(i*slots + j), off: uint32(at), n: uint32(k), addr: addr[j], key: rkey[j]})
		at += k
	}
	if at < got {
		c.data <- i
		return 0, errors.New("rdma: bad buffer descriptor")
	}
	if err := c.p.command(l...); err != nil {
		c.fail(err)
		return 0, err
	}
	go c.release(i, len(l))
	return got, nil
}

func (c *Conn) RemoteAddr() net.Addr { return c.remote }
func (c *Conn) LocalAddr() net.Addr  { return c.local }
func (c *Conn) Close() error         { c.fail(net.ErrClosed); return nil }

// addresses: asked from a short-lived helper, kept for a minute
var addrCache struct {
	sync.Mutex
	at time.Time
	l  []address
}

func addresses() []address {
	addrCache.Lock()
	defer addrCache.Unlock()
	if !addrCache.at.IsZero() && time.Since(addrCache.at) < time.Minute {
		return addrCache.l
	}
	addrCache.l, addrCache.at = nil, time.Now()
	cmd, err := helperCmd("query")
	if err != nil {
		return nil
	}
	t := time.AfterFunc(10*time.Second, func() {
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
	})
	defer t.Stop()
	b, err := cmd.Output()
	if err != nil {
		log.Printf("rdma: query: %v", err)
		return nil
	}
	json.Unmarshal(b, &addrCache.l)
	return addrCache.l
}

// Device: a local address with NetworkDirect
type Device struct {
	Name string // address
	Kind string // NetworkDirect, with RoCE if the driver is known for it
	Soft bool
}

// Libraries: a NetworkDirect version 1 provider is installed
func Libraries() bool {
	for _, a := range addresses() {
		if a.Provider != "" {
			return true
		}
	}
	return false
}

func Devices() (l []Device) {
	for _, a := range addresses() {
		ip := net.ParseIP(a.IP)
		if ip == nil || ip.To4() == nil || ip.IsLinkLocalUnicast() || ip.IsLoopback() {
			continue
		}
		k := "NetworkDirect"
		if strings.Contains(strings.ToLower(a.Provider), "mlx") {
			k += " RoCE"
		}
		l = append(l, Device{Name: a.IP, Kind: k})
	}
	return l
}
