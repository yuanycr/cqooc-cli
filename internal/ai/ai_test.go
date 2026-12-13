package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// ---- 响应解析 ----

func TestParseChoicesString(t *testing.T) {
	got, err := parseResponse([]byte(`{"choices":[{"message":{"content":" 你好 "}}]}`))
	if err != nil || got != "你好" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestParseChoicesBlocks(t *testing.T) {
	payload := `{"choices":[{"message":{"content":[{"type":"text","text":"第一段"},{"text":"第二段"}]}}]}`
	got, err := parseResponse([]byte(payload))
	if err != nil || got != "第一段第二段" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestParseMetaAIAnswer(t *testing.T) {
	got, err := parseResponse([]byte(`{"answer":"秘塔的回答"}`))
	if err != nil || got != "秘塔的回答" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestParseResponsesOutput(t *testing.T) {
	payload := `{"output":[{"type":"reasoning","content":[{"text":"思考"}]},{"type":"message","content":[{"text":"最终答案"}]}]}`
	got, err := parseResponse([]byte(payload))
	if err != nil || got != "最终答案" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestParseTruncated(t *testing.T) {
	payload := `{"choices":[{"message":{"content":""},"finish_reason":"length"}]}`
	if _, err := parseResponse([]byte(payload)); err == nil {
		t.Fatal("截断应当报错")
	}
}

func TestParseEmpty(t *testing.T) {
	if _, err := parseResponse([]byte(`{"choices":[]}`)); err == nil {
		t.Fatal("空响应应当报错")
	}
}

// ---- 内容清洗 ----

func TestSanitizeFenceAndQuote(t *testing.T) {
	in := "```json\n\"回复：今天练揉法的时候总打滑。\"\n```"
	got := sanitize(in)
	want := "今天练揉法的时候总打滑。"
	if got != want {
		t.Fatalf("got=%q want=%q", got, want)
	}
}

func TestSanitizeThinkBlock(t *testing.T) {
	in := "<think data-x=\"1\">先想一想</think>真正的回复内容在这里。"
	got := sanitize(in)
	if !strings.HasPrefix(got, "真正的回复") {
		t.Fatalf("got=%q", got)
	}
}

func TestSanitizePlain(t *testing.T) {
	in := "  正常内容，不需要处理。  "
	if got := sanitize(in); got != "正常内容，不需要处理。" {
		t.Fatalf("got=%q", got)
	}
}

// ---- 质量校验 ----

func newTestClient() *Client {
	c := New(Config{BaseURL: "http://x/v1", APIKey: "k", MinLen: 10, MaxLen: 60})
	return c
}

func TestQualityTooShort(t *testing.T) {
	c := newTestClient()
	if c.quality("太短", "切脉") == "" {
		t.Fatal("过短应被判不合格")
	}
}

func TestQualityTooLong(t *testing.T) {
	c := newTestClient()
	long := strings.Repeat("长", 80)
	if c.quality(long, "切脉") == "" {
		t.Fatal("过长应被判不合格")
	}
}

func TestQualityCliché(t *testing.T) {
	c := newTestClient()
	for _, bad := range []string{
		"通过这门课的学习，我受益匪浅，感谢老师的耐心讲解。",
		"作为AI，我认为这个问题可以从多个角度来分析。",
	} {
		if c.quality(bad, "切脉") == "" {
			t.Fatalf("套话/AI 腔应被判不合格：%s", bad)
		}
	}
}

func TestQualityRepeatTitle(t *testing.T) {
	c := newTestClient()
	if c.quality("切脉是四诊之一，需要反复练习才能体会。", "切脉") == "" {
		t.Fatal("开头复述标题应被判不合格")
	}
}

func TestQualityOK(t *testing.T) {
	c := newTestClient()
	text := "寸关尺分候脏腑，我练了几天还是分不清滑脉和弦脉。"
	if reason := c.quality(text, "切脉"); reason != "" {
		t.Fatalf("合格内容被误判：%s", reason)
	}
}

// ---- 长文 / 非正文 的限制 ----

func TestQualityRejectsParagraphs(t *testing.T) {
	c := newTestClient()
	text := "第一段内容写得挺长的，已经超过十个字了。\n第二段又来了，还是很长很长。"
	if c.quality(text, "切脉") == "" {
		t.Fatal("多段落应被拒绝")
	}
}

func TestQualityRejectsList(t *testing.T) {
	c := newTestClient()
	for _, text := range []string{
		"1. 先定位寸关尺，2. 再体会浮中沉，练习时间足够长。",
		"- 寸关尺分候脏腑，- 浮中沉取轻重，需要长期练习。",
		"# 切脉要点，寸关尺分候脏腑，需要长期体会才行。",
	} {
		if c.quality(text, "切脉") == "" {
			t.Fatalf("列表/标题格式应被拒绝：%s", text)
		}
	}
}

func TestStripPreamble(t *testing.T) {
	cases := map[string]string{
		"好的，寸关尺分候脏腑，我练了几天还是分不清滑脉，需要多摸。":     "寸关尺分候脏腑，我练了几天还是分不清滑脉，需要多摸。",
		"以下是回复：今天练揉法总打滑，后来发现是着力点没吸住，改了就顺了。": "今天练揉法总打滑，后来发现是着力点没吸住，改了就顺了。",
		// 正常开头不该被误伤
		"这是我第一次练艾灸，发现离太近就会烫，三厘米左右比较合适。": "这是我第一次练艾灸，发现离太近就会烫，三厘米左右比较合适。",
	}
	for in, want := range cases {
		if got := stripPreamble(in); got != want {
			t.Fatalf("in=%q\ngot=%q\nwant=%q", in, got, want)
		}
	}
}

func TestShrink(t *testing.T) {
	long := "第一句写得很长很长很长。第二句也很长很长很长。第三句继续很长很长很长。"
	got := shrink(long, 16)
	if utf8Len(got) > 16 {
		t.Fatalf("截断后仍超长：%q（%d 字）", got, utf8Len(got))
	}
	if !strings.HasSuffix(got, "。") {
		t.Fatalf("应在句子边界截断：%q", got)
	}
}

func utf8Len(s string) int { return len([]rune(s)) }

// max_tokens 要跟着 maxLen 走，别让模型有机会写长文
func TestRequestMaxTokens(t *testing.T) {
	var gotMax float64
	var gotTemp float64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		gotMax, _ = body["max_tokens"].(float64)
		gotTemp, _ = body["temperature"].(float64)
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{"content": "寸关尺分候脏腑，浮中沉取轻重。"},
			}},
		})
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL + "/v1", APIKey: "k",
		MinLen: 5, MaxLen: 100, MaxTokens: 256})
	if _, err := c.Generate(context.Background(), "切脉"); err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if gotMax != 256 {
		t.Fatalf("max_tokens 未生效：%v", gotMax)
	}
	if gotTemp <= 0 {
		t.Fatalf("temperature 未发送：%v", gotTemp)
	}
}

// ---- 重试 ----

func TestRetryOn429(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":{"message":"rate limit"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{"content": "寸关尺分候脏腑，浮中沉取轻重，练多了才有手感。"},
			}},
		})
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL + "/v1", APIKey: "k", Retry: 3,
		MinLen: 10, MaxLen: 120})
	got, err := c.Generate(context.Background(), "切脉")
	if err != nil {
		t.Fatalf("应当重试后成功: %v", err)
	}
	if !strings.Contains(got, "寸关尺") {
		t.Fatalf("内容不对: %q", got)
	}
	if atomic.LoadInt32(&calls) < 2 {
		t.Fatal("没有发生重试")
	}
}

func TestNoRetryOn401(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"invalid api key"}}`)
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL + "/v1", APIKey: "bad", Retry: 3})
	if _, err := c.Generate(context.Background(), "切脉"); err == nil {
		t.Fatal("401 应当失败")
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("401 不应重试，实际调用 %d 次", calls)
	}
}

// 不合格内容回灌重写
func TestRewriteOnLowQuality(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		text := "短"
		if n > 1 {
			text = "寸关尺分候脏腑，我练了几天还是分不清滑脉和弦脉。"
		}
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{"content": text},
			}},
		})
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL + "/v1", APIKey: "k", Retry: 3, MinLen: 10, MaxLen: 80})
	got, err := c.Generate(context.Background(), "切脉")
	if err != nil {
		t.Fatalf("重写后应成功: %v", err)
	}
	if !strings.Contains(got, "寸关尺") {
		t.Fatalf("内容不对: %q", got)
	}
	if atomic.LoadInt32(&calls) < 2 {
		t.Fatal("应当触发一次重写")
	}
}

func TestNotEnabled(t *testing.T) {
	c := New(Config{})
	if c.Enabled() {
		t.Fatal("空配置不应被判定为可用")
	}
	if _, err := c.Generate(context.Background(), "x"); err == nil {
		t.Fatal("未配置时应报错")
	}
}

// 默认值：400 字上限、5 句、max_tokens 自动推算
func TestDefaults(t *testing.T) {
	c := New(Config{BaseURL: "http://x/v1", APIKey: "k"})
	if c.cfg.MaxLen != 400 {
		t.Fatalf("MaxLen 默认应为 400，实际 %d", c.cfg.MaxLen)
	}
	if c.cfg.MaxTokens != 400*3+64 {
		t.Fatalf("MaxTokens 应由 MaxLen 推算，实际 %d", c.cfg.MaxTokens)
	}
}

// AI 腔要被打回
func TestQualityRejectsAITells(t *testing.T) {
	c := New(Config{BaseURL: "http://x/v1", APIKey: "k", MinLen: 1, MaxLen: 400})
	tells := []string{
		"首先，我们要理解阴阳的对立统一，这是中医学的理论基础之一。",
		"综上所述，中医学的整体观念和辨证论治是相互支撑的。",
		"值得注意的是，藏象学说强调五脏之间的功能联系。",
		"这门课对我们今后的临床工作具有重要意义，值得认真体会。",
		"这套理论体系为后续学习赋能，助力我们建立整体思维。",
	}
	for _, s := range tells {
		if c.quality(s, "阴阳学说") == "" {
			t.Fatalf("AI 腔未被拦截：%s", s)
		}
	}
}

// 一条正常的 200 字回帖要通过
func TestQualityNormalParagraph(t *testing.T) {
	c := New(Config{BaseURL: "http://x/v1", APIKey: "k"})
	s := "上周在实训室第一次拔罐，留罐十分钟后罐印紫黑，老师说是寒湿重，我自己感觉肩颈那块松了很多，但起罐之后有点发凉，应该是腠理开了要注意保暖。"
	if reason := c.quality(s, "拔罐的作用"); reason != "" {
		t.Fatalf("正常回帖被误判：%s", reason)
	}
}
