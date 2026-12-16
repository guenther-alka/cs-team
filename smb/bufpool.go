package smb

// bufpool.go (0.85.2): grosse Puffer fuer Anfragen und Antworten (Read/Write) werden wiederverwendet,
// statt je Anfrage neu angelegt und genullt zu werden. Kleine Puffer bleiben normale Allokationen.
// Regel: putBuf nur, wenn niemand mehr auf den Puffer zeigt. Der Inhalt von getBuf ist beliebig.

import "sync"

const poolMin = 64 << 10

var bufPool sync.Pool

func getBuf(n int) []byte {
	if n < poolMin {
		return make([]byte, n)
	}
	if p, _ := bufPool.Get().(*[]byte); p != nil && cap(*p) >= n {
		return (*p)[:n]
	}
	return make([]byte, n, n+4096)
}

func putBuf(b []byte) {
	if cap(b) >= poolMin {
		b = b[:0]
		bufPool.Put(&b)
	}
}
