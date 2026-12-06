package main

import (
	"strings"
	"testing"
)

func TestGroupRulesSafe(t *testing.T) {
	c := defaultConfig()
	c.Groups = "lehrer=Administrators;klasse5a=Remote Desktop Users"
	if r, err := c.GroupRules(); err != nil || len(r) != 2 || r[1].Local != "Remote Desktop Users" {
		t.Fatalf("%v %v", r, err)
	}
	for _, g := range []string{"x ALL=(ALL) NOPASSWD: ALL\n%y=sudo", "a b=sudo", "a,b=sudo"} {
		c.Groups = g
		if _, err := c.GroupRules(); err == nil {
			t.Errorf("%q angenommen", g)
		}
	}
	c = parseConfig("download_sha256 = AB:cd\n")
	if c.DownloadSHA256 != "abcd" || !strings.Contains(c.String(), "download_sha256 = abcd") {
		t.Fatal("download_sha256")
	}
}
