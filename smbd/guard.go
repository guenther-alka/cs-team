package smbd

import (
	"fmt"
	"log"
	"runtime/debug"
)

// guard: only via defer in a goroutine of a connection, see rdma/guard.go.
func (c *Conn) guard(name string) {
	if r := recover(); r != nil {
		log.Printf("%s: panic: %v\n%s", name, r, debug.Stack())
		c.fail(fmt.Errorf("%s: panic: %v", name, r))
	}
}
