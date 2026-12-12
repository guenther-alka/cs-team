package ha

// 0.84.2: HA setup from the start parameters (CS_HA_GROUP, CS_HA_IP, CS_HA_KEY, CS_HA_SECONDARY).
// With CS_HA_GROUP the group is identical in team.cfg on both members, cs-team replicates itself (sync.go) and it is
// not checked whether the peer is switched on. Without it the HA group of the web settings works as before.

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
)

const (
	SecondarySync     = "sync"     // pure reserve: only a status page, no SMB, no LDAP (default)
	SecondaryReadOnly = "readonly" // web and internal SMB serve the replicated data read only
)

type Config struct {
	Self      string // this member as written in CS_HA_GROUP
	Peer      string // the other member as written in CS_HA_GROUP
	PeerIP    string
	PeerAddr  string // host:port
	VIP       string
	Key       string
	Secondary string
}

// splitMember: "ip" or "ip:port" (port default = own web port).
func splitMember(s, port string) (ip netip.Addr, p string, err error) {
	s = strings.TrimSpace(s)
	p = port
	if h, pp, e := net.SplitHostPort(s); e == nil {
		s, p = h, pp
	}
	ip, err = netip.ParseAddr(strings.Trim(s, "[]"))
	if err != nil {
		return ip, p, fmt.Errorf("CS_HA_GROUP: %q is not an IP address", s)
	}
	return ip.Unmap(), p, nil
}

func localAddrs() map[netip.Addr]bool {
	m := map[netip.Addr]bool{}
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				m[ip.Unmap()] = true
			}
		}
	}
	return m
}

// ParseConfig: group = exactly two members, comma separated; port = own web port.
func ParseConfig(group, vip, key, secondary, port string) (*Config, error) {
	return parseConfig(group, vip, key, secondary, port, localAddrs())
}

func parseConfig(group, vip, key, secondary, port string, local map[netip.Addr]bool) (*Config, error) {
	parts := strings.Split(group, ",")
	if len(parts) != 2 {
		return nil, errors.New("CS_HA_GROUP needs exactly 2 host ip, comma separated")
	}
	type m struct {
		raw, port string
		ip        netip.Addr
	}
	var ms [2]m
	for i, raw := range parts {
		ip, p, err := splitMember(raw, port)
		if err != nil {
			return nil, err
		}
		ms[i] = m{strings.TrimSpace(raw), p, ip}
	}
	if ms[0].ip == ms[1].ip && ms[0].port == ms[1].port {
		return nil, errors.New("CS_HA_GROUP: the two members are identical")
	}
	self := -1
	for i, x := range ms {
		if local[x.ip] && x.port == port {
			self = i
		}
	}
	if self < 0 {
		return nil, fmt.Errorf("CS_HA_GROUP %q: no member is this host with port %s", group, port)
	}
	peer := ms[1-self]
	vip = strings.TrimSpace(vip)
	if vip == "" {
		return nil, errors.New("CS_HA_IP (ha-ip) is required with CS_HA_GROUP")
	}
	if a, _, _ := strings.Cut(vip, "/"); a != "" {
		if ip, err := netip.ParseAddr(a); err == nil && (ip.Unmap() == ms[0].ip || ip.Unmap() == ms[1].ip) {
			return nil, errors.New("CS_HA_IP must be a free address, not the address of a member")
		}
	}
	if len(key) < 16 {
		return nil, errors.New("CS_HA_KEY is required with at least 16 characters, identical on both members")
	}
	switch secondary = strings.ToLower(strings.TrimSpace(secondary)); secondary {
	case "", SecondarySync:
		secondary = SecondarySync
	case SecondaryReadOnly:
	default:
		return nil, fmt.Errorf("CS_HA_SECONDARY=%q: sync or readonly", secondary)
	}
	return &Config{Self: ms[self].raw, Peer: peer.raw, PeerIP: peer.ip.String(), PeerAddr: net.JoinHostPort(peer.ip.String(), peer.port),
		VIP: vip, Key: key, Secondary: secondary}, nil
}

func (c *Config) group(port string) Group {
	addr := func(s string) string {
		ip, p, err := splitMember(s, port)
		if err != nil {
			return s
		}
		return net.JoinHostPort(ip.String(), p)
	}
	return Group{VIP: c.VIP, Members: []Member{{Name: c.Self, Addr: addr(c.Self)}, {Name: c.Peer, Addr: c.PeerAddr}}}
}
