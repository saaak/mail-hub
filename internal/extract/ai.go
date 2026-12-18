package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mailhub/internal/netproxy"
)

// AIClient calls an OpenAI-compatible /chat/completions endpoint. Its
// configuration can be changed at runtime from the settings page.
type AIClient struct {
	mu        sync.RWMutex
	enabled   bool
	baseURL   string
	apiKey    string
	model     string
	maxChars  int
	client    *http.Client
	transport http.RoundTripper
}

func NewAIClient(baseURL, apiKey, model string, timeout time.Duration, maxChars int, proxyProviders ...func() string) *AIClient {
	var proxyProvider func() string
	if len(proxyProviders) > 0 {
		proxyProvider = proxyProviders[0]
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		if proxyProvider == nil {
			return nil, nil
		}
		return netproxy.Parse(proxyProvider())
	}
	c := &AIClient{transport: transport}
	c.Configure(true, baseURL, apiKey, model, timeout, maxChars)
	return c
}

// Configure replaces the endpoint settings. It is safe to call while other
// goroutines are extracting; in-flight calls keep their own snapshot.
func (c *AIClient) Configure(enabled bool, baseURL, apiKey, model string, timeout time.Duration, maxChars int) {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	if maxChars <= 0 {
		maxChars = 6000
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.enabled = enabled
	c.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	c.apiKey = strings.TrimSpace(apiKey)
	c.model = strings.TrimSpace(model)
	c.maxChars = maxChars
	c.client = &http.Client{Timeout: timeout, Transport: c.transport}
}

// Enabled reports whether AI fallback extraction is currently active.
func (c *AIClient) Enabled() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.enabled
}

const aiSystemPrompt = `你是邮件验证码抽取器。判断这封邮件是否包含账号验证所需的一次性验证码（登录/注册/绑定/改密/支付确认等），只输出一个 JSON 对象，不要输出解释或 Markdown。
字段：is_code (布尔)、code (原样抽取的验证码字符串)、purpose (简短中文用途，如 登录/注册/绑定/改密，无法判断则空字符串)、confidence (0 到 1 的小数)。
规则：不要把手机号、订单号、金额、日期、营销优惠码、URL 里的 token 当作验证码。找不到就返回 {"is_code":false,"code":"","purpose":"","confidence":0}。`

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// Extract asks the model about a message. The returned code is verified to
// actually appear in the message, which guards against hallucinated codes.
func (c *AIClient) Extract(ctx context.Context, subject, from, text string) (Result, error) {
	c.mu.RLock()
	enabled, baseURL, apiKey, model, maxChars, client := c.enabled, c.baseURL, c.apiKey, c.model, c.maxChars, c.client
	c.mu.RUnlock()
	if !enabled {
		return Result{}, nil
	}
	if baseURL == "" || model == "" {
		return Result{}, fmt.Errorf("ai extraction is enabled but base_url/model is empty")
	}
	text = truncateRunes(strings.TrimSpace(text), maxChars)
	if text == "" && strings.TrimSpace(subject) == "" {
		return Result{}, nil
	}
	userPrompt := fmt.Sprintf("发件人: %s\n主题: %s\n正文:\n%s", from, subject, text)
	body, err := json.Marshal(chatRequest{
		Model: model,
		Messages: []chatMessage{
			{Role: "system", Content: aiSystemPrompt},
			{Role: "user", Content: userPrompt},
		},
		Temperature: 0,
	})
	if err != nil {
		return Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{}, err
	}
	if resp.StatusCode/100 != 2 {
		return Result{}, fmt.Errorf("ai endpoint returned %d: %s", resp.StatusCode, truncateText(string(payload), 300))
	}
	var parsed chatResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return Result{}, fmt.Errorf("decode ai response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return Result{}, nil
	}
	content := stripFence(parsed.Choices[0].Message.Content)
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return Result{}, nil
	}
	var out struct {
		IsCode     bool    `json:"is_code"`
		Code       string  `json:"code"`
		Purpose    string  `json:"purpose"`
		Confidence float64 `json:"confidence"`
	}
	if err := json.Unmarshal([]byte(content[start:end+1]), &out); err != nil {
		return Result{}, fmt.Errorf("decode ai json: %w", err)
	}
	code := strings.TrimSpace(out.Code)
	if !out.IsCode || code == "" {
		return Result{IsCode: false, Method: "ai"}, nil
	}
	if len(code) < 4 || len(code) > 16 {
		return Result{IsCode: false, Method: "ai"}, nil
	}
	haystack := subject + "\n" + text
	if !strings.Contains(normalizeForMatch(haystack), normalizeForMatch(code)) {
		return Result{}, fmt.Errorf("ai returned code %q that is not present in the message", code)
	}
	conf := out.Confidence
	if conf < 0 {
		conf = 0
	}
	if conf > 1 {
		conf = 1
	}
	purpose := strings.TrimSpace(out.Purpose)
	purpose = truncateRunes(purpose, 40)
	return Result{IsCode: true, Code: code, Purpose: purpose, Confidence: conf, Method: "ai"}, nil
}

func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.Index(s, "\n"); i >= 0 {
			s = s[i+1:]
		}
		if strings.HasSuffix(s, "```") {
			s = strings.TrimSuffix(s, "```")
		}
	}
	return strings.TrimSpace(s)
}
