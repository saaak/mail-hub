// Package mailparse turns a raw RFC 5322 message into decoded headers and
// readable text / HTML bodies. It only uses the standard library plus
// x/net/html for charset handling and HTML-to-text.
package mailparse

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"

	"golang.org/x/net/html"
	htmlcharset "golang.org/x/net/html/charset"
)

// Parsed holds the parts of a message that mail-hub cares about.
type Parsed struct {
	Subject   string
	From      string
	To        string
	MessageID string
	Date      time.Time
	Text      string
	HTML      string
}

const (
	maxTextBytes = 512 << 10
	maxHTMLBytes = 1 << 20
)

// Parse decodes a raw message. It never returns an error: malformed input
// yields whatever could be decoded plus the original body as plain text.
func Parse(raw []byte) Parsed {
	var out Parsed
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		out.Text = string(raw)
		return out
	}

	dec := &mime.WordDecoder{CharsetReader: htmlcharset.NewReaderLabel}
	parser := &mail.AddressParser{WordDecoder: dec}

	out.Subject = decodeHeader(dec, msg.Header.Get("Subject"))
	out.From = formatAddresses(parser, msg.Header.Get("From"))
	out.To = formatAddresses(parser, msg.Header.Get("To"))
	out.MessageID = strings.TrimSpace(strings.Trim(msg.Header.Get("Message-Id"), "<>"))
	if d, err := mail.ParseDate(msg.Header.Get("Date")); err == nil {
		out.Date = d
	}

	ct := msg.Header.Get("Content-Type")
	if ct == "" {
		ct = "text/plain; charset=utf-8"
	}
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil {
		mediaType, params = "text/plain", map[string]string{}
	}
	var bodies bodySet
	walk(mediaType, params, msg.Header.Get("Content-Transfer-Encoding"), msg.Body, &bodies)

	out.HTML = bodies.html.String()
	out.Text = strings.TrimSpace(bodies.text.String())
	if out.Text == "" {
		out.Text = TextFromHTML(out.HTML)
	}
	return out
}

type bodySet struct {
	text strings.Builder
	html strings.Builder
}

func walk(mediaType string, params map[string]string, encoding string, r io.Reader, out *bodySet) {
	mediaType = strings.ToLower(mediaType)
	r = decodeTransfer(r, encoding)

	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return
		}
		mr := multipart.NewReader(r, boundary)
		for {
			part, err := mr.NextPart()
			if err != nil {
				return
			}
			pType, pParams, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
			if err != nil {
				continue
			}
			walk(pType, pParams, part.Header.Get("Content-Transfer-Encoding"), part, out)
		}
	}

	limit := int64(maxTextBytes)
	switch mediaType {
	case "text/html":
		limit = maxHTMLBytes
	case "text/plain":
	default:
		return
	}

	converted, err := charsetReader(r, mediaType, params)
	if err != nil {
		return
	}
	data, err := io.ReadAll(io.LimitReader(converted, limit))
	if err != nil {
		return
	}
	if mediaType == "text/html" {
		out.html.Write(data)
	} else {
		out.text.Write(data)
	}
}

func decodeTransfer(r io.Reader, encoding string) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	default:
		return r
	}
}

func charsetReader(r io.Reader, mediaType string, params map[string]string) (io.Reader, error) {
	ct := mediaType
	if cs := params["charset"]; cs != "" {
		ct += "; charset=" + cs
	}
	return htmlcharset.NewReader(r, ct)
}

func decodeHeader(dec *mime.WordDecoder, v string) string {
	if v == "" {
		return ""
	}
	out, err := dec.DecodeHeader(v)
	if err != nil {
		return v
	}
	return out
}

func formatAddresses(p *mail.AddressParser, v string) string {
	if strings.TrimSpace(v) == "" {
		return ""
	}
	addrs, err := p.ParseList(v)
	if err != nil || len(addrs) == 0 {
		dec := &mime.WordDecoder{CharsetReader: htmlcharset.NewReaderLabel}
		return decodeHeader(dec, v)
	}
	parts := make([]string, 0, len(addrs))
	for _, a := range addrs {
		if a.Name != "" {
			parts = append(parts, a.Name+" <"+a.Address+">")
		} else {
			parts = append(parts, a.Address)
		}
	}
	return strings.Join(parts, ", ")
}

// TextFromHTML converts an HTML body to readable plain text. Script and style
// contents are dropped; block elements become line breaks.
func TextFromHTML(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	skip := 0
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return collapseSpace(b.String())
		case html.TextToken:
			if skip == 0 {
				b.Write(z.Text())
				b.WriteByte(' ')
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch strings.ToLower(string(name)) {
			case "script", "style", "head", "title":
				if tt == html.StartTagToken {
					skip++
				}
			case "p", "div", "br", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "table", "section", "article":
				b.WriteByte('\n')
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch strings.ToLower(string(name)) {
			case "script", "style", "head", "title":
				if skip > 0 {
					skip--
				}
			case "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "table", "section", "article":
				b.WriteByte('\n')
			}
		}
	}
}

func collapseSpace(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
