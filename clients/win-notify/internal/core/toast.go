package core

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// ToastRequest is the content of one native Windows notification.
type ToastRequest struct {
	Title string
	Body  string
	Code  string
}

// BuildToastXML creates a ToastGeneric payload. When Code is non-empty the
// whole toast and its "复制验证码" button use protocol activation with
// actionURI, so no COM activation server or packaged app identity is needed.
func BuildToastXML(req ToastRequest, iconURI, actionURI string) string {
	var b strings.Builder
	if req.Code != "" && actionURI != "" {
		b.WriteString(`<toast activationType="protocol" launch="`)
		b.WriteString(XMLEscape(actionURI))
		b.WriteString(`" duration="long">`)
	} else {
		b.WriteString(`<toast duration="long">`)
	}
	b.WriteString(`<visual><binding template="ToastGeneric">`)
	if iconURI != "" {
		b.WriteString(`<image placement="appLogoOverride" hint-crop="circle" src="`)
		b.WriteString(XMLEscape(iconURI))
		b.WriteString(`"/>`)
	}
	title := req.Title
	if strings.TrimSpace(title) == "" {
		title = "mail-hub"
	}
	b.WriteString(`<text>`)
	b.WriteString(XMLEscape(TruncateRunes(title, 120)))
	b.WriteString(`</text>`)
	body := strings.TrimSpace(req.Body)
	if body == "" && req.Code != "" {
		body = "点击通知或“复制验证码”写入剪贴板。"
	}
	if body != "" {
		b.WriteString(`<text>`)
		b.WriteString(XMLEscape(TruncateRunes(body, 400)))
		b.WriteString(`</text>`)
	}
	b.WriteString(`</binding></visual>`)
	if req.Code != "" && actionURI != "" {
		b.WriteString(`<actions><action content="复制验证码" arguments="`)
		b.WriteString(XMLEscape(actionURI))
		b.WriteString(`" activationType="protocol"/></actions>`)
	}
	b.WriteString(`<audio src="ms-winsoundevent:Notification.Default"/></toast>`)
	return b.String()
}

// BuildToastScript renders a Windows PowerShell script that displays the XML
// with the Windows Runtime toast API.
func BuildToastScript(xmlText string, replaceGroup bool) string {
	xmlB64 := base64.StdEncoding.EncodeToString([]byte(xmlText))
	script := `$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.UI.Notifications.ToastNotification, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml([System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('` + xmlB64 + `')))
$toast = New-Object Windows.UI.Notifications.ToastNotification $xml
`
	if replaceGroup {
		// Keep only the newest code in Action Center instead of piling up
		// stale verification codes.
		script += "$toast.Tag = 'mailhub-code'\n$toast.Group = 'mailhub'\n"
	}
	script += "[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('mail-hub notify').Show($toast)\n"
	return script
}

// PowerShellEncodedCommand encodes a script for powershell.exe -EncodedCommand
// (UTF-16LE, then base64).
func PowerShellEncodedCommand(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(buf[i*2:], u)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// XMLEscape escapes text for XML attributes and element content and strips
// characters that XML 1.0 does not allow.
func XMLEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(r)
		case r < 0x20 || r == 0xfffe || r == 0xffff:
			// XML 1.0 forbids these control characters.
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\'':
			b.WriteString("&apos;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SingleLine collapses all whitespace for menu and tooltip labels.
func SingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// TruncateRunes shortens a string to max runes, appending an ellipsis.
func TruncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
