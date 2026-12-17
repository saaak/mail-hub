package web

import (
	"strings"
	"testing"
)

func TestSanitizeHTMLBlocksActiveContent(t *testing.T) {
	in := `<html><head><title>x</title></head><body>
		<p onclick="alert(1)">hello</p>
		<script>alert('x')</script>
		<a href="javascript:alert(2)">bad</a>
		<a href="https://example.com/ok">ok</a>
		<img src="https://example.com/pixel.png" onerror="alert(3)">
		<iframe src="https://evil.example"></iframe>
		<div style="background:url(https://evil.example/bg.png)">styled</div>
	</body></html>`
	out := sanitizeHTML(in)
	for _, bad := range []string{"<script", "onclick", "javascript:", "<iframe", "onerror", "url("} {
		if strings.Contains(strings.ToLower(out), bad) {
			t.Errorf("sanitized output still contains %q:\n%s", bad, out)
		}
	}
	for _, keep := range []string{"hello", "https://example.com/ok", ">ok<", "styled"} {
		if !strings.Contains(out, keep) {
			t.Errorf("sanitized output lost %q:\n%s", keep, out)
		}
	}
}
