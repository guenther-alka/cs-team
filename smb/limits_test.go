package smb

import (
	"testing"
	"time"
)

func TestFailTracker(t *testing.T) {
	now := time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC)
	var f failTracker
	f.now = func() time.Time { return now }
	for i := 1; i < failLimitUser; i++ {
		if f.fail("1.2.3.4|anna", failLimitUser) {
			t.Fatalf("zu frueh gesperrt nach %d", i)
		}
	}
	if f.locked("1.2.3.4|anna") {
		t.Fatal("vor dem Limit gesperrt")
	}
	if !f.fail("1.2.3.4|anna", failLimitUser) || !f.locked("x", "1.2.3.4|anna") {
		t.Fatal("nicht gesperrt")
	}
	if f.locked("5.6.7.8|anna") {
		t.Fatal("andere IP mitgesperrt")
	}
	now = now.Add(failLock + time.Second)
	if f.locked("1.2.3.4|anna") {
		t.Fatal("Sperre laeuft nicht ab")
	}
	f.fail("1.2.3.4|bob", failLimitUser)
	f.ok("1.2.3.4|bob")
	if e := f.m["1.2.3.4|bob"]; e != nil {
		t.Fatal("ok setzt nicht zurueck")
	}
	if hostOf("192.168.2.10:51234") != "192.168.2.10" || hostOf("[fe80::1]:445") != "fe80::1" {
		t.Fatal("hostOf")
	}
}
