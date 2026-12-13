package main

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestNotReplicated(t *testing.T) {
	base := t.TempDir()
	repl := filepath.Join(base, "teamdata")
	out := filepath.Join(base, "other")
	sl := []map[string]any{
		{"path": repl},
		{"path": filepath.Join(repl, "projects")},
		{"path": out},
		{"path": filepath.Join(base, "teamdata2"), "host": true},
		{"path": ""},
	}
	if got := notReplicated(sl, repl); !reflect.DeepEqual(got, []string{out}) {
		t.Fatalf("got %v", got)
	}
}
