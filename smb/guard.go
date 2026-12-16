package smb

import (
	"log"
	"runtime/debug"
)

// recoverGoroutine: only via defer at the top of a goroutine. A panic is logged with its stack, the process goes on.
func recoverGoroutine(name string) {
	if r := recover(); r != nil {
		log.Printf("%s: panic: %v\n%s", name, r, debug.Stack())
	}
}
