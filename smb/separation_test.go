package smb

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoDirectDependency: the normal SMB server (TCP) must not depend on SMB Direct, so that a bug there
// cannot touch it. smb talks to SMB Direct only through the interface rdmaConn (direct.go) and finds out
// by a type assertion on the connection; rdma, smbd and cgo are not imported here.
func TestNoDirectDependency(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range af.Imports {
			p := strings.Trim(im.Path.Value, `"`)
			if p == "C" || strings.HasSuffix(p, "/rdma") || strings.HasSuffix(p, "/smbd") {
				t.Errorf("%s imports %s: SMB Direct code must stay out of package smb", f, p)
			}
		}
	}
}