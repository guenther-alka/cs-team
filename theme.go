package main

import (
	"io"
	"net/http"
)

// themeJS: GET /theme.js, loaded in the head of the page before anything is drawn (no flash of the other colors). Sets
// <html data-theme="light|dark">; "auto" follows the operating system, also while the page is open. No data, therefore
// without sign-in. csTheme(mode) switches at once after saving the setting. A file of its own because of the CSP (script-src 'self').
func themeJS(w http.ResponseWriter, mode string) {
	if mode != "dark" && mode != "auto" {
		mode = "light"
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	io.WriteString(w, `(function(){var m="`+mode+`",d=document.documentElement,q=matchMedia("(prefers-color-scheme:dark)");`+
		`function s(){d.dataset.theme=m=="auto"?(q.matches?"dark":"light"):m;}`+
		`window.csTheme=function(x){m=x;s();};q.addEventListener("change",s);s();})();`+"\n")
}
