package safe

import "testing"

func TestGoRecovers(t *testing.T) {
	done := make(chan struct{})
	Go("test", func() {
		defer close(done)
		panic("boom")
	})
	<-done // erreicht ohne Prozessabbruch
	func() {
		defer Recover("inline")
		var m map[string]int
		m["x"] = 1 // nil-Map: Panic
	}()
}
