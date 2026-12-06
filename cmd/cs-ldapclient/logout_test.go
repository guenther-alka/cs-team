//go:build linux || freebsd

package main

import (
	"strings"
	"testing"
)

func TestLogoutScriptGuard(t *testing.T) {
	if strings.Contains(logoutSh, "/home/?*") || !strings.Contains(logoutSh, `[ "$H" = "/home/$U" ]`) {
		t.Fatal("logout guard")
	}
}
