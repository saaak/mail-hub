package core

import (
	"encoding/base64"
	"encoding/xml"
	"strings"
	"testing"
)

type parsedToast struct {
	ActivationType string `xml:"activationType,attr"`
	Launch         string `xml:"launch,attr"`
	Visual         struct {
		Binding struct {
			Template string `xml:"template,attr"`
			Image    struct {
				Placement string `xml:"placement,attr"`
				Src       string `xml:"src,attr"`
			} `xml:"image"`
			Texts []string `xml:"text"`
		} `xml:"binding"`
	} `xml:"visual"`
	Actions []struct {
		Content        string `xml:"content,attr"`
		Arguments      string `xml:"arguments,attr"`
		ActivationType string `xml:"activationType,attr"`
	} `xml:"actions>action"`
	Audio struct {
		Src string `xml:"src,attr"`
	} `xml:"audio"`
}

func TestBuildToastXMLWithCode(t *testing.T) {
	req := ToastRequest{
		Title: "123456 · 登录",
		Body:  "用途: 登录\n主题: <验证码> & \"登录\"",
		Code:  "123456",
	}
	iconURI := "file:///C:/Users/a%20b/icon.png"
	actionURI := "mailhubnotify://copy?code=123456&k=abc"
	xmlText := BuildToastXML(req, iconURI, actionURI)

	var got parsedToast
	if err := xml.Unmarshal([]byte(xmlText), &got); err != nil {
		t.Fatalf("invalid XML: %v\n%s", err, xmlText)
	}
	if got.ActivationType != "protocol" || got.Launch != actionURI {
		t.Fatalf("unexpected toast activation: %+v", got)
	}
	if got.Visual.Binding.Template != "ToastGeneric" {
		t.Fatalf("template = %q", got.Visual.Binding.Template)
	}
	if got.Visual.Binding.Image.Placement != "appLogoOverride" || got.Visual.Binding.Image.Src != iconURI {
		t.Fatalf("unexpected image: %+v", got.Visual.Binding.Image)
	}
	if len(got.Visual.Binding.Texts) != 2 || got.Visual.Binding.Texts[0] != req.Title || got.Visual.Binding.Texts[1] != req.Body {
		t.Fatalf("unexpected text nodes: %#v", got.Visual.Binding.Texts)
	}
	if len(got.Actions) != 1 {
		t.Fatalf("actions = %d, want 1", len(got.Actions))
	}
	action := got.Actions[0]
	if action.Content != "复制验证码" || action.Arguments != actionURI || action.ActivationType != "protocol" {
		t.Fatalf("unexpected action: %+v", action)
	}
	if got.Audio.Src != "ms-winsoundevent:Notification.Default" {
		t.Fatalf("audio = %q", got.Audio.Src)
	}
}

func TestBuildToastXMLWithoutCode(t *testing.T) {
	xmlText := BuildToastXML(ToastRequest{Title: "配置错误", Body: "topic 还没填写"}, "", "")
	var got parsedToast
	if err := xml.Unmarshal([]byte(xmlText), &got); err != nil {
		t.Fatalf("invalid XML: %v", err)
	}
	if got.ActivationType != "" || got.Launch != "" || len(got.Actions) != 0 {
		t.Fatalf("notification without a code should have no action: %+v", got)
	}
}

func TestBuildToastXMLStripsInvalidXMLChars(t *testing.T) {
	xmlText := BuildToastXML(ToastRequest{Title: "a\x00b", Body: "c\x01d"}, "", "")
	if strings.ContainsAny(xmlText, "\x00\x01") {
		t.Fatalf("invalid XML control characters were not stripped: %q", xmlText)
	}
	var v any
	if err := xml.Unmarshal([]byte(xmlText), &v); err != nil {
		t.Fatalf("invalid XML: %v", err)
	}
}

func TestBuildToastScriptDecodesXML(t *testing.T) {
	xmlText := `<toast><visual><binding template="ToastGeneric"><text>测试 &amp; 123456</text></binding></visual></toast>`
	script := BuildToastScript(xmlText, true)
	const marker = "FromBase64String('"
	start := strings.Index(script, marker)
	if start < 0 {
		t.Fatalf("script does not embed base64 XML: %s", script)
	}
	rest := script[start+len(marker):]
	end := strings.Index(rest, "'")
	if end < 0 {
		t.Fatal("unterminated base64 string")
	}
	decoded, err := base64.StdEncoding.DecodeString(rest[:end])
	if err != nil {
		t.Fatalf("invalid base64: %v", err)
	}
	if string(decoded) != xmlText {
		t.Fatalf("decoded XML = %q, want %q", decoded, xmlText)
	}
	if !strings.Contains(script, "$toast.Tag = 'mailhub-code'") {
		t.Fatalf("missing toast tag: %s", script)
	}
	if !strings.Contains(script, "CreateToastNotifier('mail-hub notify').Show($toast)") {
		t.Fatalf("missing CreateToastNotifier: %s", script)
	}
}

func TestBuildToastScriptWithoutGroup(t *testing.T) {
	script := BuildToastScript("<toast/>", false)
	if strings.Contains(script, "$toast.Tag") {
		t.Fatalf("group should not be replaced for non-code notifications")
	}
}

func TestPowerShellEncodedCommandRoundTrip(t *testing.T) {
	const script = "Write-Output '你好'\r\n"
	raw, err := base64.StdEncoding.DecodeString(PowerShellEncodedCommand(script))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw)%2 != 0 {
		t.Fatalf("UTF-16LE output has odd length")
	}
	var b strings.Builder
	for i := 0; i < len(raw); i += 2 {
		b.WriteRune(rune(uint16(raw[i]) | uint16(raw[i+1])<<8))
	}
	if b.String() != script {
		t.Fatalf("decoded script = %q, want %q", b.String(), script)
	}
}
