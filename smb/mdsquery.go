package smb

// mdsquery.go (0.81.0): Spotlight-Suchausdruecke ("kMDItemFSName == \"foo*\"cdw && ...") lesen und auf Dateinamen
// anwenden. Es gibt keinen Inhaltsindex: Namensattribute, der Platzhalter "**" und der Textinhalt
// (kMDItemTextContent) werden gegen den Dateinamen geprueft, Typangaben (Ordner) gegen die Dateiart, Groessen gegen die Groesse.
// Nicht auswertbare Bedingungen (Datum, Art ...) gelten als erfuellt, damit sie eine Namenssuche nicht leeren.

import (
	"errors"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

type mdsNode struct {
	op        string // "and", "or", "not", "leaf"
	kids      []*mdsNode
	attr, cmp string
	val, mods string
}

// mdsItem: das zu pruefende Objekt
type mdsItem struct {
	name  string // NFC
	isDir bool
	size  int64
}

type mdsParser struct {
	s     string
	pos   int
	depth int // Rekursionstiefe (unary: "!" und "("), begrenzt auf mdsMaxDepth (SMB-DOS-03)
}

const mdsMaxDepth = 64

func parseMdsQuery(s string) (*mdsNode, error) {
	p := &mdsParser{s: norm.NFC.String(s)}
	n, err := p.or()
	if err != nil {
		return nil, err
	}
	p.ws()
	if p.pos < len(p.s) {
		return nil, errors.New("unexpected text in query")
	}
	return n, nil
}

func (p *mdsParser) ws() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t' || p.s[p.pos] == '\n') {
		p.pos++
	}
}

func (p *mdsParser) peek(t string) bool {
	p.ws()
	return strings.HasPrefix(p.s[p.pos:], t)
}

func (p *mdsParser) or() (*mdsNode, error) {
	n, err := p.and()
	if err != nil {
		return nil, err
	}
	for p.peek("||") {
		p.pos += 2
		r, err := p.and()
		if err != nil {
			return nil, err
		}
		n = &mdsNode{op: "or", kids: []*mdsNode{n, r}}
	}
	return n, nil
}

func (p *mdsParser) and() (*mdsNode, error) {
	n, err := p.unary()
	if err != nil {
		return nil, err
	}
	for p.peek("&&") {
		p.pos += 2
		r, err := p.unary()
		if err != nil {
			return nil, err
		}
		n = &mdsNode{op: "and", kids: []*mdsNode{n, r}}
	}
	return n, nil
}

func (p *mdsParser) unary() (*mdsNode, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > mdsMaxDepth {
		return nil, errors.New("query nested too deep")
	}
	p.ws()
	if p.pos >= len(p.s) {
		return nil, errors.New("query ends early")
	}
	if p.s[p.pos] == '!' && !strings.HasPrefix(p.s[p.pos:], "!=") {
		p.pos++
		k, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &mdsNode{op: "not", kids: []*mdsNode{k}}, nil
	}
	if p.s[p.pos] == '(' {
		p.pos++
		n, err := p.or()
		if err != nil {
			return nil, err
		}
		if !p.peek(")") {
			return nil, errors.New("missing )")
		}
		p.pos++
		return n, nil
	}
	return p.leaf()
}

// skipBalanced: von "(" bis zur passenden ")" (Anfuehrungszeichen beachten)
func (p *mdsParser) skipBalanced() error {
	depth := 0
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		p.pos++
		switch c {
		case '"':
			for p.pos < len(p.s) && p.s[p.pos] != '"' {
				if p.s[p.pos] == '\\' {
					p.pos++
				}
				p.pos++
			}
			p.pos++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return nil
			}
		}
	}
	return errors.New("unbalanced parentheses")
}

func isMdsIdent(c byte) bool {
	return c == '*' || c == '_' || c == '$' || c == '.' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func (p *mdsParser) leaf() (*mdsNode, error) {
	p.ws()
	start := p.pos
	for p.pos < len(p.s) && isMdsIdent(p.s[p.pos]) {
		p.pos++
	}
	attr := p.s[start:p.pos]
	if attr == "" {
		return nil, errors.New("attribute expected")
	}
	if p.peek("(") { // Funktion, z.B. InRange(...): nicht auswertbar
		if err := p.skipBalanced(); err != nil {
			return nil, err
		}
		return &mdsNode{op: "leaf", attr: "?"}, nil
	}
	p.ws()
	cmp := ""
	for _, c := range []string{"==", "!=", "<=", ">=", "=", "<", ">"} {
		if strings.HasPrefix(p.s[p.pos:], c) {
			cmp = c
			break
		}
	}
	if cmp == "" {
		return nil, errors.New("operator expected")
	}
	p.pos += len(cmp)
	p.ws()
	if p.pos >= len(p.s) {
		return nil, errors.New("value expected")
	}
	var val string
	if p.s[p.pos] == '"' {
		p.pos++
		var sb strings.Builder
		for p.pos < len(p.s) && p.s[p.pos] != '"' {
			if p.s[p.pos] == '\\' && p.pos+1 < len(p.s) {
				p.pos++
			}
			sb.WriteByte(p.s[p.pos])
			p.pos++
		}
		if p.pos >= len(p.s) {
			return nil, errors.New("unterminated string")
		}
		p.pos++
		val = sb.String()
	} else {
		s0 := p.pos
		for p.pos < len(p.s) && !strings.ContainsRune(" \t\n)&|", rune(p.s[p.pos])) {
			if p.s[p.pos] == '(' { // $time.iso(...)
				if err := p.skipBalanced(); err != nil {
					return nil, err
				}
				continue
			}
			p.pos++
		}
		val = p.s[s0:p.pos]
	}
	m0 := p.pos
	for p.pos < len(p.s) && strings.IndexByte("cdwtCDWT", p.s[p.pos]) >= 0 {
		p.pos++
	}
	return &mdsNode{op: "leaf", attr: attr, cmp: cmp, val: val, mods: strings.ToLower(p.s[m0:p.pos])}, nil
}

// mdsNameAttr: Attribute, die gegen den Dateinamen geprueft werden
func mdsNameAttr(a string) bool {
	switch a {
	case "**", "*", "kMDItemFSName", "kMDItemDisplayName", "_kMDItemFileName", "kMDItemFilename", "kMDItemTextContent",
		"kMDItemTitle", "kMDItemAuthors", "kMDItemKeywords", "kMDItemAlternateNames":
		return true
	}
	return false
}

func (n *mdsNode) eval(it mdsItem) bool {
	switch n.op {
	case "and":
		return n.kids[0].eval(it) && n.kids[1].eval(it)
	case "or":
		return n.kids[0].eval(it) || n.kids[1].eval(it)
	case "not":
		return !n.kids[0].eval(it)
	}
	switch {
	case mdsNameAttr(n.attr):
		m := mdsMatch(n.val, n.mods, it.name)
		if n.cmp == "!=" {
			return !m
		}
		return m
	case n.attr == "kMDItemContentType" || n.attr == "kMDItemContentTypeTree":
		var m bool
		switch n.val {
		case "public.folder", "public.directory":
			m = it.isDir
		case "public.item", "public.content", "public.data":
			m = true
		default:
			m = false
		}
		if n.cmp == "!=" {
			return !m
		}
		return m
	case n.attr == "kMDItemFSSize" || n.attr == "kMDItemLogicalSize":
		v, err := strconv.ParseInt(n.val, 10, 64)
		if err != nil {
			return true
		}
		switch n.cmp {
		case "==", "=":
			return it.size == v
		case "!=":
			return it.size != v
		case "<":
			return it.size < v
		case "<=":
			return it.size <= v
		case ">":
			return it.size > v
		case ">=":
			return it.size >= v
		}
	}
	return true
}

// mdsFold: fuer den Vergleich vorbereiten (Gross-/Kleinschreibung und Akzente je nach Modifikator c/d)
func mdsFold(s, mods string) []rune {
	s = norm.NFC.String(s)
	if strings.Contains(mods, "d") {
		var sb strings.Builder
		for _, r := range norm.NFD.String(s) {
			if !unicode.Is(unicode.Mn, r) {
				sb.WriteRune(r)
			}
		}
		s = sb.String()
	}
	if strings.Contains(mods, "c") {
		s = strings.ToLower(s)
	}
	return []rune(s)
}

func mdsMatch(pattern, mods, name string) bool {
	pat, nm := mdsFold(pattern, mods), mdsFold(name, mods)
	if !strings.Contains(mods, "w") {
		return mdsGlob(pat, nm)
	}
	// Wortmodus: das Muster muss an einem Wortanfang beginnen und an einem Wortende enden
	isW := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for i := 0; i < len(nm); i++ {
		if !isW(nm[i]) || i > 0 && isW(nm[i-1]) {
			continue
		}
		for j := i + 1; j <= len(nm); j++ {
			if (j == len(nm) || !isW(nm[j])) && mdsGlob(pat, nm[i:j]) {
				return true
			}
		}
	}
	return mdsGlob(pat, nm) // Muster mit Leerzeichen/Punkt ueber Wortgrenzen hinweg
}

// mdsGlob: * = beliebig viele Zeichen, ? = ein Zeichen
func mdsGlob(p, s []rune) bool {
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && (p[pi] == '?' || p[pi] == s[si] && p[pi] != '*'):
			pi++
			si++
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}
