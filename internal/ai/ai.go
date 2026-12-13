// Package ai 提供一个 OpenAI 兼容的最小对话客户端，用于生成讨论回帖内容。
//
// 设计上参考了 yatori 的 que-core/aiq：
//   - 重试 + 退避，区分可重试与不可重试错误
//   - 响应解析兼容 choices/message.content、内容块数组、answer、output 多种结构
//   - 生成结果做后校验，不合格把原文回灌给模型要求重写
//   - 全局并发信号量，避免把接口打满
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Config 是模型服务配置。
type Config struct {
	BaseURL        string  `json:"baseUrl"`     // 例如 https://api.deepseek.com/v1
	APIKey         string  `json:"apiKey"`      //
	Model          string  `json:"model"`       // 例如 deepseek-chat
	Temperature    float64 `json:"temperature"` // 默认 0.9，回帖需要一定发散
	System         string  `json:"system"`      // 可选，覆盖默认人设
	Retry          int     `json:"retry"`       // 重试次数，默认 3
	MinLen         int     `json:"minLen"`      // 生成内容最小字数，默认 40
	MaxLen         int     `json:"maxLen"`      // 生成内容最大字数，默认 160
	MaxTokens      int     `json:"maxTokens"`
	TimeoutSec     int     `json:"timeoutSec"`     // 单次请求超时（秒）
	NoThinking     bool    `json:"noThinking"`     // 关掉推理模型的思考过程   // 单次输出 token 上限，默认 256
	Thinking       bool    `json:"thinking"`       // 显式要求按服务商默认思考
	ThinkingBudget *int    `json:"thinkingBudget"` // 思考强度：0=关闭，>0=token 预算
}

// Client 是一个最小可用的对话客户端。
type Client struct {
	cfg         Config
	http        *http.Client
	thinkBudget atomic.Int32 // -1 不发参数，0 关闭，>0 预算
}

// 全局并发上限，与 yatori 的 AiSem 一致（容量 2）。
var sem = make(chan struct{}, 2)

// debugAI 读环境变量，方便定位慢在哪一步。
func debugAI() bool {
	return os.Getenv("CQOOC_AI_DEBUG") != ""
}

// resolveThinkingBudget 决定本次请求要不要发思考参数，以及预算多少。
//
// 返回 -1 表示不发参数（交给服务商默认），0 表示关闭思考，>0 表示 token 预算。
// 推理模型默认会写几千 token 的思考，对写回帖纯属浪费，
// 因此对已知支持的服务商默认给中等预算。
func resolveThinkingBudget(cfg Config) int32 {
	if cfg.ThinkingBudget != nil {
		return int32(*cfg.ThinkingBudget)
	}
	if cfg.NoThinking {
		return 0
	}
	if cfg.Thinking {
		return -1
	}
	u := strings.ToLower(cfg.BaseURL)
	for _, h := range []string{"siliconflow", "dashscope", "aliyuncs", "bigmodel",
		"volces", "moonshot", "baichuan", "minimax", "11434"} {
		if strings.Contains(u, h) {
			return defaultThinkingBudget
		}
	}
	return -1
}

// errThinkingOnly 表示模型只输出了思考过程，没有正文。
var errThinkingOnly = errors.New("ai: 模型只输出了思考过程")

// errTruncated 表示模型输出撞到 max_tokens 被截断。
var errTruncated = errors.New("ai: 输出被长度限制截断")

const (
	requestTimeout   = 150 * time.Second
	maxResponseBytes = 2 << 20
	defaultMaxTokens = 4096

	// defaultThinkingBudget 是默认思考预算（中等强度）。
	defaultThinkingBudget int32 = 512
)

// New 构造客户端。
func New(cfg Config) *Client {
	if cfg.Temperature <= 0 {
		cfg.Temperature = 0.9
	}
	if cfg.Model == "" {
		cfg.Model = "deepseek-chat"
	}
	if cfg.Retry <= 0 {
		cfg.Retry = 3
	}
	if cfg.MinLen <= 0 {
		cfg.MinLen = 40
	}
	if cfg.MaxLen <= 0 {
		cfg.MaxLen = 400
	}
	if cfg.TimeoutSec <= 0 {
		cfg.TimeoutSec = 180
	}
	if cfg.MaxTokens <= 0 {
		// 中文约 1.5 字/token，按 MaxLen 留 1.5 倍余量即可，防止模型写长文
		cfg.MaxTokens = cfg.MaxLen*3 + 64
		if cfg.MaxTokens < defaultMaxTokens {
			cfg.MaxTokens = defaultMaxTokens
		}
	}
	client := &Client{cfg: cfg,
		http: &http.Client{
			Timeout: time.Duration(cfg.TimeoutSec) * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        16,
				MaxIdleConnsPerHost: 8,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
	client.thinkBudget.Store(resolveThinkingBudget(cfg))
	return client
}

// Enabled 判断配置是否可用。
func (c *Client) Enabled() bool {
	return c != nil && strings.TrimSpace(c.cfg.BaseURL) != "" &&
		strings.TrimSpace(c.cfg.APIKey) != ""
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatReq struct {
	Model          string    `json:"model"`
	Messages       []message `json:"messages"`
	Temperature    float64   `json:"temperature"`
	MaxTokens      int       `json:"max_tokens"`
	Stream         bool      `json:"stream"`
	EnableThinking *bool     `json:"enable_thinking,omitempty"`
	ThinkingBudget *int      `json:"thinking_budget,omitempty"`
}

const defaultSystem = `你是一名正在修读在线开放课程的高职学生，正在参与课程的章节讨论。
请用第一人称写一段讨论回复。

【最重要】直接回答话题要求的东西，不要写成故事：
- 要求举例的，就真的举出具体例子（例如举例常见食物的气味归属，
  就要写出几种食物及它们的气与味，如西瓜寒甘、生姜温辛、苦瓜寒苦）
- 要求比较或分析的，就把对比关系说清楚
- 直接给要点，不要通篇讲自己的经历、不要写故事

【格式】
- 一段话，不超过 400 字，不分点、不加标题、不用换行
- 口语化，像同学之间聊天，但内容要贴题
- 不用“首先/其次/最后”“总的来说”“综上所述”这类结构词
- 不写“学习了”“受益匪浅”“感谢老师”这类套话
- 不复述话题标题，不喊口号，不提自己是 AI
- 只输出回复正文`

// Generate 根据讨论话题标题生成一条回帖内容（不含课程名）。
func (c *Client) Generate(ctx context.Context, topic string) (string, error) {
	return c.GenerateFor(ctx, "", topic)
}

// GenerateFor 带上课程名生成回帖，让模型知道自己在哪门课里讨论。
//
// 生成结果会做长度、格式与措辞校验；不合格时把原文回灌给模型要求重写。
func (c *Client) GenerateFor(ctx context.Context, course, topic string) (string, error) {
	return c.GenerateCtx(ctx, course, topic, "")
}

// GenerateCtx 额外接收话题正文，用于区分同名话题（例如多个「实操」）。
func (c *Client) GenerateCtx(ctx context.Context, course, topic, detail string) (string, error) {
	if !c.Enabled() {
		return "", errors.New("ai: 未配置 baseUrl 或 apiKey")
	}

	prompt := "讨论话题：" + topic
	if strings.TrimSpace(detail) != "" {
		prompt += "\n话题说明：" + detail
	}
	if strings.TrimSpace(course) != "" {
		prompt = "课程：" + course + "\n" + prompt
	}

	msgs := []message{
		{Role: "system", Content: c.system()},
		{Role: "user", Content: prompt},
	}

	var lastErr error
	var lastText string
	maxTok := c.cfg.MaxTokens
	for attempt := 0; attempt <= c.cfg.Retry; attempt++ {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		raw, retryable, err := c.chat(ctx, msgs, maxTok)
		<-sem

		if err != nil {
			lastErr = err
			if errors.Is(err, errThinkingOnly) {
				// 下一次直接关思考重试
				c.thinkBudget.Store(0)
				sleepBackoff(ctx, attempt)
				continue
			}
			if errors.Is(err, errTruncated) {
				// 被截断：让它写短一点重来
				if maxTok < 4096 {
					maxTok *= 2
					if maxTok > 4096 {
						maxTok = 4096
					}
				}
				msgs = append(msgs,
					message{Role: "user", Content: fmt.Sprintf(
						"回复太长被截断了，请控制在 %d 字以内，直接给正文。",
						c.cfg.MaxLen*3/4)},
				)
				sleepBackoff(ctx, attempt)
				continue
			}
			if !retryable {
				return "", err
			}
			sleepBackoff(ctx, attempt)
			continue
		}

		text := cleanOutput(raw)
		lastText = text
		reason := c.quality(text, topic)
		if reason == "" {
			return text, nil
		}
		lastErr = fmt.Errorf("ai: 生成内容不合格（%s）", reason)
		msgs = append(msgs,
			message{Role: "assistant", Content: raw},
			message{Role: "user", Content: "上面这条回复" + reason +
				"，请重写一条，只输出回复正文。"},
		)
		sleepBackoff(ctx, attempt)
	}

	// 兜底：只是写太长就按句子边界截断再试一次
	if fixed := shrink(lastText, c.cfg.MaxLen); fixed != "" && fixed != lastText {
		if c.quality(fixed, topic) == "" {
			return fixed, nil
		}
	}
	return "", lastErr
}

// cleanOutput = sanitize + 去掉开场白
func cleanOutput(s string) string {
	return stripPreamble(sanitize(s))
}

// stripPreamble 去掉「好的，」「以下是回复：」这类开场白。
//
// 只在开场白确实短、且后面还有足够正文时才剥离，避免误伤正常开头。
func stripPreamble(s string) string {
	openers := []string{
		"好的", "当然可以", "当然", "以下是", "下面", "没问题",
	}
	for _, o := range openers {
		if !strings.HasPrefix(s, o) {
			continue
		}
		r := []rune(s)
		idx := -1
		for i := 0; i < len(r) && i <= 15; i++ {
			switch r[i] {
			case '。', '：', '！', ':':
				idx = i
			case '，':
				// 逗号只在前几个字时算开场白分隔，否则可能是正文
				if i <= 6 {
					idx = i
				}
			}
			if idx >= 0 {
				break
			}
		}
		if idx < 0 {
			return s
		}
		rest := strings.TrimSpace(string(r[idx+1:]))
		if utf8.RuneCountInString(rest) >= 20 {
			return rest
		}
		return s
	}
	return s
}

// shrink 把过长文本按句子边界截断到 max 字以内。
//
// 找不到句末标点时退到逗号/分号处并补句号，避免产出半截话。
func shrink(s string, max int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	limit := max
	if limit > len(runes) {
		limit = len(runes)
	}

	// 优先句末标点
	cut := -1
	for i := 0; i < limit; i++ {
		switch runes[i] {
		case '\u3002', '\uff01', '\uff1f', '!', '?':
			cut = i + 1
		}
	}
	if cut > 0 {
		return strings.TrimSpace(string(runes[:cut]))
	}

	// 退而求其次：逗号/分号处断开，补个句号
	cut = -1
	for i := 0; i < limit; i++ {
		switch runes[i] {
		case '\uff0c', '\uff1b', '\uff1a', ',', ';', ':':
			cut = i
		}
	}
	if cut > 20 {
		return strings.TrimSpace(string(runes[:cut])) + "\u3002"
	}

	// 实在没有可断的地方，宁可放弃也不要输出半句话
	return ""
}

func (c *Client) system() string {
	if s := strings.TrimSpace(c.cfg.System); s != "" {
		return s
	}
	return defaultSystem
}

// quality 校验生成内容，返回不合格原因，合格返回空串。
func (c *Client) quality(text, topic string) string {
	n := utf8.RuneCountInString(text)
	if n == 0 {
		return "内容为空"
	}
	if n < c.cfg.MinLen {
		return fmt.Sprintf("太短（%d 字，至少要 %d 字）", n, c.cfg.MinLen)
	}
	if n > c.cfg.MaxLen {
		return fmt.Sprintf("太长（%d 字，最多 %d 字）", n, c.cfg.MaxLen)
	}

	// 多段落 / 列表化 —— 讨论区回帖不该长这样
	if strings.Contains(text, "\n") {
		return "出现了换行或分段"
	}
	for _, bad := range []string{"#", "- ", "* ", "1.", "2.", "3."} {
		if strings.Contains(text, bad) {
			return "出现了列表或标题格式"
		}
	}

	// AI 自我暴露 / 客服腔 / 常见生成式套话
	if bad := firstHit(text, aiTells); bad != "" {
		return "出现了 AI 腔（" + bad + "）"
	}
	if bad := firstHit(text, cliches); bad != "" {
		return "出现了套话（" + bad + "）"
	}
	// 开头直接复述标题
	if topic != "" && strings.HasPrefix(text, topic) {
		return "开头复述了话题标题"
	}
	return ""
}

// aiTells 是典型 AI/官腔式表达，出现就打回重写。
var aiTells = []string{
	"作为AI", "作为 AI", "我是一个AI", "我是一个 AI", "语言模型",
	"作为一个人工智能", "希望这个回答", "希望对你有帮助",
	"以上是", "总结一下", "首先，", "其次，", "最后，",
	"总的来说", "综上所述", "总而言之", "总之，",
	"值得注意的是", "值得一提的是", "在当今", "随着社会", "随着时代",
	"具有重要意义", "至关重要", "不可忽视", "多维度", "深入探讨",
	"赋能", "助力", "形成闭环",
}

// cliches 是课程讨论里的废话套路。
var cliches = []string{
	"学习了", "受益匪浅", "感谢老师", "谢谢老师",
	"深刻认识到", "大开眼界", "收获颇多",
}

func firstHit(text string, words []string) string {
	for _, w := range words {
		if strings.Contains(text, w) {
			return w
		}
	}
	return ""
}

// chat 发一次请求，返回原始文本与是否值得重试。
func (c *Client) chat(ctx context.Context, msgs []message, maxTokens int) (string, bool, error) {
	body := chatReq{
		Model:       c.cfg.Model,
		Messages:    msgs,
		Temperature: c.cfg.Temperature,
		MaxTokens:   maxTokens,
	}
	// 推理模型先写几千 token 思考才输出正文，对回帖纯属浪费，
	// 且会把请求拖到超时。可由配置或自动降级关掉。
	switch b := c.thinkBudget.Load(); {
	case b == 0:
		off := false
		body.EnableThinking = &off
	case b > 0:
		on := true
		budget := int(b)
		body.EnableThinking = &on
		body.ThinkingBudget = &budget
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", false, err
	}

	url := strings.TrimRight(c.cfg.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(raw))
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "cqooc-cli/aiq")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	started := time.Now()
	res, err := c.http.Do(req)
	if err != nil {
		return "", true, fmt.Errorf("ai: %w", err)
	}
	if debugAI() {
		fmt.Fprintf(os.Stderr, "[ai-debug] %s  budget=%d tokens=%d\n",
			time.Since(started).Round(time.Millisecond), c.thinkBudget.Load(), maxTokens)
	}
	defer res.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return "", true, fmt.Errorf("ai: 读响应: %w", err)
	}

	if res.StatusCode >= 400 {
		retryable := res.StatusCode == 408 || res.StatusCode == 409 ||
			res.StatusCode == 429 || res.StatusCode >= 500
		return "", retryable, fmt.Errorf("ai: HTTP %d: %s",
			res.StatusCode, apiError(payload))
	}

	text, err := parseResponse(payload)
	if err != nil {
		return "", isRetryableMsg(err.Error()), err
	}
	return text, false, nil
}

// apiError 从错误响应里提取可读信息，兼容多套错误结构。
func apiError(payload []byte) string {
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return clip(string(payload), 300)
	}
	if e, ok := m["error"].(map[string]any); ok {
		if s, ok := e["message"].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	if s, ok := m["error"].(string); ok && s != "" {
		return s
	}
	if code, ok := m["code"]; ok {
		msg, _ := m["message"].(string)
		return fmt.Sprintf("code=%v, message=%s", code, msg)
	}
	if code, ok := m["errCode"]; ok {
		msg, _ := m["errMsg"].(string)
		return fmt.Sprintf("errCode=%v, errMsg=%s", code, msg)
	}
	if msg, ok := m["message"].(string); ok && strings.TrimSpace(msg) != "" {
		return msg
	}
	return clip(string(payload), 300)
}

// parseResponse 兼容 choices/message.content、内容块数组、choice.text、
// 秘塔 answer、OpenAI Responses output。
func parseResponse(payload []byte) (string, error) {
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return "", fmt.Errorf("ai: 解析响应: %w", err)
	}

	if choices, ok := m["choices"].([]any); ok && len(choices) > 0 {
		if choice, ok := choices[0].(map[string]any); ok {
			if msg, ok := choice["message"].(map[string]any); ok {
				if t := contentText(msg["content"]); t != "" {
					return t, nil
				}
				// 推理模型只产出了 reasoning_content，正文为空
				if r := contentText(msg["reasoning_content"]); r != "" {
					return "", errThinkingOnly
				}
				if finish, _ := choice["finish_reason"].(string); finish == "length" {
					return "", errTruncated
				} else if finish == "content_filter" {
					return "", fmt.Errorf("ai: 输出被内容安全策略拦截")
				}
			}
			if t := contentText(choice["text"]); t != "" {
				return t, nil
			}
		}
	}

	if s, ok := m["answer"].(string); ok && strings.TrimSpace(s) != "" {
		return s, nil
	}

	if s, ok := m["output_text"].(string); ok && strings.TrimSpace(s) != "" {
		return s, nil
	}
	if out, ok := m["output"].([]any); ok {
		var sb strings.Builder
		for _, item := range out {
			im, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if typ, _ := im["type"].(string); typ != "" && typ != "message" {
				continue
			}
			sb.WriteString(contentText(im["content"]))
		}
		if sb.Len() > 0 {
			return sb.String(), nil
		}
	}

	return "", fmt.Errorf("ai: 响应里没有回复内容：%s", clip(string(payload), 300))
}

// contentText 把 content 归一成字符串（兼容字符串与内容块数组）。
func contentText(v any) string {
	switch c := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(c)
	case []any:
		var sb strings.Builder
		for _, part := range c {
			switch p := part.(type) {
			case string:
				sb.WriteString(p)
			case map[string]any:
				if t, ok := p["text"].(string); ok {
					sb.WriteString(t)
					continue
				}
				if t, ok := p["content"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return strings.TrimSpace(sb.String())
	case map[string]any:
		if t, ok := c["text"].(string); ok {
			return strings.TrimSpace(t)
		}
		if t, ok := c["content"].(string); ok {
			return strings.TrimSpace(t)
		}
	}
	return ""
}

// sanitize 去掉模型常见的包装：代码围栏、引号、前缀、思考块。
func sanitize(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(s, "\ufeff"))

	// 思考块：标签在运行时拼接，避免源码里出现尖括号字面量
	openTag := "<" + "think"
	closeTag := "</" + "think" + ">"
	for {
		lower := strings.ToLower(s)
		i := strings.Index(lower, openTag)
		if i == -1 {
			break
		}
		openRel := strings.Index(lower[i:], ">")
		if openRel == -1 {
			s = strings.TrimSpace(s[:i])
			break
		}
		openEnd := i + openRel + 1
		closeRel := strings.Index(lower[openEnd:], closeTag)
		if closeRel == -1 {
			s = strings.TrimSpace(s[:i] + s[openEnd:])
			break
		}
		closeEnd := openEnd + closeRel + len(closeTag)
		s = strings.TrimSpace(s[:i] + " " + s[closeEnd:])
	}

	s = strings.ReplaceAll(s, "```", "")
	s = strings.TrimSpace(s)
	for _, lang := range []string{"json", "JSON", "Json"} {
		s = strings.TrimPrefix(s, lang)
	}
	s = strings.TrimSpace(s)

	// 循环剥离：空白 -> 整体引号 -> 常见前缀，直到稳定
	for k := 0; k < 4; k++ {
		before := s
		s = strings.TrimSpace(s)
		if len(s) >= 2 {
			quoted := (s[0] == '\x22' && s[len(s)-1] == '\x22') ||
				(s[0] == '\x27' && s[len(s)-1] == '\x27') ||
				(strings.HasPrefix(s, "\u201c") && strings.HasSuffix(s, "\u201d"))
			if quoted {
				s = s[1 : len(s)-1]
			}
		}
		s = strings.TrimSpace(s)
		for _, pre := range []string{
			"\u56de\u590d\uff1a", "\u56de\u590d:",
			"\u56de\u7b54\uff1a", "\u56de\u7b54:",
			"\u5185\u5bb9\uff1a", "\u5185\u5bb9:",
		} {
			s = strings.TrimPrefix(s, pre)
		}
		if s == before {
			break
		}
	}
	return strings.TrimSpace(s)
}

func isRetryableMsg(msg string) bool {
	lower := strings.ToLower(msg)
	for _, k := range []string{
		"rate limit", "ratelimit", "too many requests", "overloaded",
		"busy", "temporarily", "timeout", "insufficient_system_resource",
	} {
		if strings.Contains(lower, k) {
			return true
		}
	}
	return false
}

func sleepBackoff(ctx context.Context, attempt int) {
	d := time.Duration(attempt+1) * 400 * time.Millisecond
	if d > 3*time.Second {
		d = 3 * time.Second
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
