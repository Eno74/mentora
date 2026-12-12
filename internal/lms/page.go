package lms

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Helpers for reading HTML pages.

func parseHTML(body []byte) (*html.Node, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w: not HTML", ErrBroken)
	}
	return doc, nil
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func hasClass(n *html.Node, class string) bool {
	if n.Type != html.ElementNode {
		return false
	}
	for _, c := range strings.Fields(attr(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}

// walk calls f on n and every node below it, in document order.
func walk(n *html.Node, f func(*html.Node)) {
	f(n)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c, f)
	}
}

// findAll returns the elements under n (n included) for which match is true.
func findAll(n *html.Node, match func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	walk(n, func(m *html.Node) {
		if m.Type == html.ElementNode && match(m) {
			out = append(out, m)
		}
	})
	return out
}

// findFirst returns the first element under n (n excluded) for which match is true.
func findFirst(n *html.Node, match func(*html.Node) bool) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && match(c) {
			return c
		}
		if m := findFirst(c, match); m != nil {
			return m
		}
	}
	return nil
}

func byClass(class string) func(*html.Node) bool {
	return func(n *html.Node) bool { return hasClass(n, class) }
}

// textOf is the text under n with white space collapsed; scripts and styles
// are left out.
func textOf(n *html.Node) string {
	var b strings.Builder
	var add func(*html.Node)
	add = func(m *html.Node) {
		switch {
		case m.Type == html.TextNode:
			b.WriteString(m.Data)
			b.WriteByte(' ')
		case m.Type == html.ElementNode && (m.DataAtom == atom.Script || m.DataAtom == atom.Style):
			return
		}
		for c := m.FirstChild; c != nil; c = c.NextSibling {
			add(c)
		}
	}
	add(n)
	return cleanText(b.String())
}

// linesOf is the text under n split at block elements and line breaks, each
// line collapsed, empty lines dropped.
func linesOf(n *html.Node) []string {
	var b strings.Builder
	var add func(*html.Node)
	add = func(m *html.Node) {
		switch {
		case m.Type == html.TextNode:
			b.WriteString(m.Data)
		case m.Type == html.ElementNode && (m.DataAtom == atom.Script || m.DataAtom == atom.Style):
			return
		case m.Type == html.ElementNode && (m.DataAtom == atom.Br || isBlock(m.DataAtom)):
			b.WriteByte('\n')
		}
		for c := m.FirstChild; c != nil; c = c.NextSibling {
			add(c)
		}
		if m.Type == html.ElementNode && isBlock(m.DataAtom) {
			b.WriteByte('\n')
		}
	}
	add(n)
	var out []string
	for _, line := range strings.Split(b.String(), "\n") {
		if line = cleanText(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func isBlock(a atom.Atom) bool {
	switch a {
	case atom.Div, atom.P, atom.Li, atom.Tr, atom.Td, atom.Th, atom.Ul, atom.Ol, atom.Table, atom.H1, atom.H2, atom.H3,
		atom.H4, atom.H5, atom.H6, atom.Section, atom.Article, atom.Header, atom.Footer, atom.Dt, atom.Dd:
		return true
	}
	return false
}

// childText is the text of the first element under n with the class.
func childText(n *html.Node, class string) string {
	if m := findFirst(n, byClass(class)); m != nil {
		return textOf(m)
	}
	return ""
}

// SignedOut says whether a page is a sign-in page: it went to an address of a
// sign-in, or it asks for a password.
func SignedOut(p *Page) bool {
	lower := strings.ToLower(p.URL.Path)
	for _, w := range []string{"login", "signin", "sign_in", "/sso", "/auth", "/cas/"} {
		if strings.Contains(lower, w) {
			return true
		}
	}
	if p.Type != "" && !strings.Contains(p.Type, "html") {
		return false
	}
	body := bytes.ToLower(p.Body)
	return bytes.Contains(body, []byte(`type="password"`)) || bytes.Contains(body, []byte(`type='password'`)) ||
		bytes.Contains(body, []byte(`type=password`))
}

// Outline is a compact view of a page for a model that writes a recipe: for
// HTML the elements that carry links, handlers, ids or data, with their
// classes and short text, indented by depth; script lines that name
// addresses; for JSON the document, shortened. At most limit bytes.
func Outline(p *Page, limit int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "address: %s\ntype: %s\n", p.URL.String(), p.Type)
	if strings.Contains(p.Type, "json") || json.Valid(trimJSONPrefix(p.Body)) && len(bytes.TrimSpace(p.Body)) > 0 && (bytes.TrimSpace(p.Body)[0] == '{' || bytes.TrimSpace(p.Body)[0] == '[') {
		var v any
		if err := json.Unmarshal(trimJSONPrefix(p.Body), &v); err == nil {
			out, _ := json.MarshalIndent(shorten(v, 0), "", " ")
			b.Write(out)
			return clip(b.String(), limit)
		}
	}
	doc, err := parseHTML(p.Body)
	if err != nil {
		b.WriteString(clip(string(p.Body), 2000))
		return clip(b.String(), limit)
	}
	if t := findFirst(doc, func(n *html.Node) bool { return n.DataAtom == atom.Title }); t != nil {
		fmt.Fprintf(&b, "title: %s\n", textOf(t))
	}
	var scripts []string
	var visit func(n *html.Node, depth int)
	visit = func(n *html.Node, depth int) {
		if b.Len() > limit {
			return
		}
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Script:
				if n.FirstChild != nil {
					for _, line := range strings.Split(n.FirstChild.Data, "\n") {
						line = strings.TrimSpace(line)
						if strings.Contains(line, "url") || strings.Contains(line, ".acl") || strings.Contains(line, "location") || strings.Contains(line, "/api/") {
							scripts = append(scripts, clip(line, 200))
						}
					}
				}
				return
			case atom.Style, atom.Svg, atom.Noscript, atom.Head:
				return
			}
			if line := elementLine(n); line != "" {
				b.WriteString(strings.Repeat(" ", min(depth, 20)))
				b.WriteString(line)
				b.WriteByte('\n')
				depth++
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c, depth)
		}
	}
	visit(doc, 0)
	if len(scripts) > 0 {
		b.WriteString("script lines:\n")
		for i, s := range scripts {
			if i == 40 {
				break
			}
			b.WriteString("  " + s + "\n")
		}
	}
	return clip(b.String(), limit)
}

// elementLine describes an element of interest, or "" for one that only
// holds others.
func elementLine(n *html.Node) string {
	interesting := false
	var parts []string
	parts = append(parts, n.Data)
	for _, a := range n.Attr {
		switch {
		case a.Key == "class" || a.Key == "id" || a.Key == "name" || a.Key == "title" || a.Key == "type" || a.Key == "value" && n.DataAtom == atom.Input:
			if a.Val != "" {
				parts = append(parts, fmt.Sprintf("%s=%q", a.Key, clip(a.Val, 80)))
			}
			if a.Key == "id" || a.Key == "class" {
				interesting = interesting || n.DataAtom != atom.Div && n.DataAtom != atom.Span
			}
		case a.Key == "href" || a.Key == "src" || a.Key == "action" || a.Key == "method" || a.Key == "onclick" || strings.HasPrefix(a.Key, "data-") || a.Key == "kj":
			parts = append(parts, fmt.Sprintf("%s=%q", a.Key, clip(a.Val, 160)))
			interesting = true
		}
	}
	switch n.DataAtom {
	case atom.Table, atom.Tr, atom.Li, atom.Form, atom.Input, atom.Select, atom.Button, atom.A, atom.Td, atom.Th, atom.H1, atom.H2, atom.H3, atom.H4, atom.Track, atom.Video, atom.Source:
		interesting = true
	}
	if !interesting && attr(n, "class") == "" {
		return ""
	}
	own := directText(n)
	if own != "" {
		parts = append(parts, fmt.Sprintf("text=%q", clip(own, 80)))
	}
	if !interesting && own == "" {
		return ""
	}
	return "<" + strings.Join(parts, " ") + ">"
}

// directText is the text of n's own text children.
func directText(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
			b.WriteByte(' ')
		}
	}
	return cleanText(b.String())
}

// trimJSONPrefix drops the "while(1);" Canvas puts before JSON answered to
// a session.
func trimJSONPrefix(b []byte) []byte {
	b = bytes.TrimSpace(b)
	return bytes.TrimPrefix(b, []byte("while(1);"))
}

// shorten keeps the first items of arrays and the first characters of
// strings, so an outline shows the shape of an API answer.
func shorten(v any, depth int) any {
	switch t := v.(type) {
	case []any:
		n := min(len(t), 5)
		out := make([]any, 0, n+1)
		for _, item := range t[:n] {
			out = append(out, shorten(item, depth+1))
		}
		if len(t) > n {
			out = append(out, fmt.Sprintf("... %d more", len(t)-n))
		}
		return out
	case map[string]any:
		if depth > 6 {
			return "{...}"
		}
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = shorten(item, depth+1)
		}
		return out
	case string:
		return clip(t, 120)
	}
	return v
}

// absolute resolves ref against the page's address; "" for an empty ref or
// a script link.
func absolute(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || ref == "#" || strings.HasPrefix(strings.ToLower(ref), "javascript:") {
		return ""
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	return base.ResolveReference(r).String()
}
