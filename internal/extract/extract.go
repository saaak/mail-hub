// Package extract finds verification codes in an email. A cheap rule pass
// runs first; when it cannot decide and an AI client is configured, the
// message text is sent to an OpenAI-compatible chat completions endpoint.
package extract

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
)

// Result is the outcome of one extraction attempt.
type Result struct {
	IsCode     bool    `json:"is_code"`
	Code       string  `json:"code"`
	Purpose    string  `json:"purpose"`
	Confidence float64 `json:"confidence"`
	Method     string  `json:"method"` // rule | ai
}

// Extractor combines the rule pass with an optional AI fallback.
type Extractor struct {
	ai     *AIClient
	logger *slog.Logger
}

func New(ai *AIClient, logger *slog.Logger) *Extractor {
	return &Extractor{ai: ai, logger: logger}
}

// Extract returns a code when one can be identified with reasonable
// confidence. A rule hit skips the model entirely.
func (e *Extractor) Extract(ctx context.Context, subject, from, text string) Result {
	if code, ok := RuleExtract(subject, text); ok {
		return Result{IsCode: true, Code: code, Method: "rule", Confidence: 0.9}
	}
	if e == nil || e.ai == nil || !e.ai.Enabled() {
		return Result{}
	}
	res, err := e.ai.Extract(ctx, subject, from, text)
	if err != nil {
		if e.logger != nil {
			e.logger.Warn("ai extraction failed", "error", err)
		}
		return Result{}
	}
	return res
}

var (
	keywordRe = regexp.MustCompile(`(?i)(验证码|驗證碼|校验码|校验碼|动态码|動態碼|确认码|確認碼|安全码|登录码|登錄碼|注册码|註冊碼|激活码|激活碼|绑定码|绑定碼|verification code|verify code|confirmation code|security code|login code|passcode|one[- ]?time (?:code|password)|\botp\b)`)
	tokenRe   = regexp.MustCompile(`[A-Za-z0-9]{4,8}(?:-[A-Za-z0-9]{2,8})?`)
	urlRe     = regexp.MustCompile(`(?i)https?://\S+`)
	emailRe   = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
)

// RuleExtract looks for a keyword (验证码 / verification code / OTP ...) and a
// code-shaped token near it. URLs and email addresses are masked first so
// links in the message are not mistaken for codes.
func RuleExtract(subject, text string) (string, bool) {
	haystack := subject + "\n" + truncateText(text, 20000)
	haystack = urlRe.ReplaceAllString(haystack, " ")
	haystack = emailRe.ReplaceAllString(haystack, " ")

	kw := keywordRe.FindAllStringIndex(haystack, -1)
	if len(kw) == 0 {
		return "", false
	}

	type candidate struct {
		token string
		score int
	}
	var cands []candidate
	seen := map[string]bool{}
	for _, m := range tokenRe.FindAllStringIndex(haystack, -1) {
		tok := haystack[m[0]:m[1]]
		if !hasDigit(tok) || seen[tok] {
			continue
		}
		// The token must end on a word boundary; "12345678" is 8 digits and is
		// a valid 8-digit code, so the regex already bounds the length.
		best := -1
		for _, k := range kw {
			var d int
			if m[0] >= k[1] {
				d = m[0] - k[1]
			} else if k[0] >= m[1] {
				d = k[0] - m[1]
			} else {
				d = 0
			}
			if best == -1 || d < best {
				best = d
			}
		}
		if best > 60 {
			continue
		}
		score := best
		if isAllDigits(tok) && len(tok) == 6 {
			score -= 16
		} else if len(tok) == 6 {
			score -= 8
		}
		seen[tok] = true
		cands = append(cands, candidate{token: tok, score: score})
	}
	if len(cands) == 0 {
		return "", false
	}
	best := cands[0]
	second := 1 << 30
	for _, c := range cands[1:] {
		if c.score < best.score {
			second = best.score
			best = c
		} else if c.score < second {
			second = c.score
		}
	}
	// Too close to call: let the model (if any) look at it.
	if second-best.score <= 4 {
		return "", false
	}
	return best.token, true
}

func hasDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

func truncateText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// normalizeForMatch lowercases and drops everything but letters and digits,
// so "AB-1234" matches "ab 1234" in the body.
func normalizeForMatch(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}
