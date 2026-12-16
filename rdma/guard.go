//go:build linux && cgo

package rdma

import (
	"fmt"
	"log"
	"runtime/debug"
)

// guard: only via defer in a goroutine of a connection. A panic (bug) ends this connection with a log entry
// and a stack instead of the whole process, so the normal SMB server keeps running.
func (c *Conn) guard(name string) {
	if r := recover(); r != nil {
		log.Printf("%s: panic: %v\n%s", name, r, debug.Stack())
		c.fail(fmt.Errorf("%s: panic: %v", name, r))
	}
}
