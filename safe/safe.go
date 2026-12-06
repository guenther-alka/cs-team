// Package safe: Panic-Schutz fuer Hintergrund-Goroutinen (Analyse P0). net/http faengt Panics in
// Handlern selbst ab, eine eigene Goroutine dagegen beendet bei einem Panic den ganzen Prozess mit
// allen Diensten. Recover als erste Anweisung jeder Goroutine (defer safe.Recover("name")) macht
// daraus einen Logeintrag mit Stack; die betroffene Goroutine endet, der Rest laeuft weiter.
package safe

import (
	"log"
	"runtime/debug"
)

// Recover: nur per defer aufrufen.
func Recover(name string) {
	if r := recover(); r != nil {
		log.Printf("panic in %s: %v\n%s", name, r, debug.Stack())
	}
}

// Go: f in einer eigenen, abgesicherten Goroutine.
func Go(name string, f func()) {
	go func() {
		defer Recover(name)
		f()
	}()
}
