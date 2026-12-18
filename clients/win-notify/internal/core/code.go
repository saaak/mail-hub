package core

import (
	"regexp"
	"strings"
)

// mail-hub's extractor emits 4-8 alphanumeric characters, optionally followed
// by dash-separated groups. Keep the client a little more permissive so an AI
// extracted code is still copyable, but do not turn arbitrary words into code.
var codeRe = regexp.MustCompile(`^[A-Za-z0-9]{3,16}(?:-[A-Za-z0-9]{1,16}){0,3}$`)

// IsCode reports whether s looks like a verification code the client copies.
func IsCode(s string) bool {
	return codeRe.MatchString(s)
}

// CodeFromMessage finds the verification code in a mail-hub notification.
// mail-hub puts the code in its own field; this fallback also checks the first
// line of the body and the title ("123456 · 登录" or "验证码 123456").
func CodeFromMessage(title, message string) string {
	message = strings.ReplaceAll(message, "\r\n", "\n")
	message = strings.ReplaceAll(message, "\r", "\n")
	for _, line := range strings.Split(message, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if codeRe.MatchString(line) {
			return line
		}
		break // only the first non-empty line can be the code
	}

	title = strings.TrimSpace(title)
	if i := strings.Index(title, " · "); i > 0 {
		title = strings.TrimSpace(title[:i])
	}
	if codeRe.MatchString(title) {
		return title
	}
	for _, prefix := range []string{
		"验证码 ", "驗證碼 ", "校验码 ", "校验碼 ",
		"verification code ", "verify code ", "code ",
	} {
		if strings.HasPrefix(strings.ToLower(title), prefix) {
			rest := strings.TrimSpace(title[len(prefix):])
			if i := strings.IndexAny(rest, " \t：:"); i >= 0 {
				rest = rest[:i]
			}
			if codeRe.MatchString(rest) {
				return rest
			}
		}
	}
	return ""
}

// ContextFromMessage returns the human-readable lines below the code.
func ContextFromMessage(message string) string {
	message = strings.ReplaceAll(message, "\r\n", "\n")
	message = strings.ReplaceAll(message, "\r", "\n")
	lines := strings.Split(message, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if codeRe.MatchString(strings.TrimSpace(line)) {
			return strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
		}
		break
	}
	return strings.TrimSpace(message)
}
