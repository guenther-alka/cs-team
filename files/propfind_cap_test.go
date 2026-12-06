package files

import (
	"bytes"
	"testing"
)

func TestCaptureCap(t *testing.T) {
	c := &capture{}
	chunk := bytes.Repeat([]byte("x"), 1<<20)
	var err error
	for i := 0; i < 70 && err == nil; i++ {
		_, err = c.Write(chunk)
	}
	if err == nil || !c.over || c.b.Len() > maxPropfind {
		t.Fatalf("cap fehlt: err=%v over=%v len=%d", err, c.over, c.b.Len())
	}
}
