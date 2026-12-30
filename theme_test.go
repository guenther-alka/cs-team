package main

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestThemeJS(t *testing.T) {
	for in, want := range map[string]string{"": "light", "light": "light", "dark": "dark", "auto": "auto", `x";alert(1)//`: "light"} {
		w := httptest.NewRecorder()
		themeJS(w, in)
		if b := w.Body.String(); !strings.Contains(b, `var m="`+want+`"`) {
			t.Errorf("%q: %s", in, b)
		}
	}
	html := webFile(t, "web/index.html")
	if !strings.Contains(html, `<script src="theme.js"></script>`) || strings.Index(html, "theme.js") > strings.Index(html, "<style>") {
		t.Error("theme.js must be loaded before the css")
	}
	have := map[string]bool{}
	for _, m := range regexp.MustCompile(`--([a-z0-9]+):`).FindAllStringSubmatch(html, -1) {
		have[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`var\(--([a-z0-9]+)\)`).FindAllStringSubmatch(html+webFile(t, "web/app.js"), -1) {
		if !have[m[1]] {
			t.Errorf("css variable --%s is not defined", m[1])
		}
	}
}
