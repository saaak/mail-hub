package web

import (
	"html"
	"strings"

	xhtml "golang.org/x/net/html"
)

// blockedTags are removed entirely (with their content) before an email HTML
// body is shown. The iframe in the UI is sandboxed too, and the response
// carries a CSP that blocks remote loads; this is defence in depth.
var blockedTags = map[string]bool{
	"script": true, "iframe": true, "frame": true, "frameset": true,
	"object": true, "embed": true, "applet": true, "form": true,
	"input": true, "button": true, "select": true, "textarea": true,
	"link": true, "meta": true, "base": true, "title": true, "noscript": true,
	"audio": true, "video": true, "source": true, "track": true,
}

func sanitizeHTML(in string) string {
	doc, err := xhtml.Parse(strings.NewReader(in))
	if err != nil {
		return html.EscapeString(in)
	}
	var clean func(n *xhtml.Node)
	clean = func(n *xhtml.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == xhtml.ElementNode {
				if blockedTags[strings.ToLower(c.Data)] {
					n.RemoveChild(c)
					c = next
					continue
				}
				attrs := c.Attr[:0]
				for _, a := range c.Attr {
					key := strings.ToLower(a.Key)
					if strings.HasPrefix(key, "on") {
						continue
					}
					switch key {
					case "href", "src", "action", "formaction", "xlink:href", "poster", "background":
						if dangerousURL(a.Val) {
							continue
						}
					case "style":
						if strings.Contains(strings.ToLower(a.Val), "url(") {
							continue
						}
					}
					attrs = append(attrs, a)
				}
				c.Attr = attrs
			}
			clean(c)
			c = next
		}
	}
	clean(doc)
	var b strings.Builder
	if err := xhtml.Render(&b, doc); err != nil {
		return html.EscapeString(in)
	}
	return b.String()
}

func dangerousURL(v string) bool {
	l := strings.ToLower(strings.TrimSpace(v))
	// Strip control characters used to smuggle javascript: past naive checks.
	l = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, l)
	return strings.HasPrefix(l, "javascript:") ||
		strings.HasPrefix(l, "vbscript:") ||
		strings.HasPrefix(l, "data:text/html")
}
