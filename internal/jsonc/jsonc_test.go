package jsonc

import (
	"encoding/json"
	"testing"
)

func parse(t *testing.T, src string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(Strip([]byte(src)), &v); err != nil {
		t.Fatalf("解析失败: %v\n清洗后: %s", err, Strip([]byte(src)))
	}
	return v
}

func TestLineComment(t *testing.T) {
	v := parse(t, `{
		"a": 1, // 行尾注释
		// 整行注释
		"b": "x"
	}`)
	if v["a"].(float64) != 1 || v["b"] != "x" {
		t.Fatalf("值不对: %v", v)
	}
}

func TestBlockComment(t *testing.T) {
	v := parse(t, `{
		"a": /* 中间 */ 2,
		/* 多行
		   注释 */
		"b": "y"
	}`)
	if v["a"].(float64) != 2 || v["b"] != "y" {
		t.Fatalf("值不对: %v", v)
	}
}

func TestHashComment(t *testing.T) {
	v := parse(t, `{
		# 井号注释
		"a": 3
	}`)
	if v["a"].(float64) != 3 {
		t.Fatalf("值不对: %v", v)
	}
}

func TestTrailingComma(t *testing.T) {
	v := parse(t, `{
		"a": 1,
		"b": [1, 2, 3,],
	}`)
	if v["a"].(float64) != 1 {
		t.Fatalf("值不对: %v", v)
	}
	if len(v["b"].([]any)) != 3 {
		t.Fatalf("数组长度不对: %v", v["b"])
	}
}

// 字符串里的 // 和 # 不能被当成注释
func TestStringSafety(t *testing.T) {
	v := parse(t, `{
		"url": "https://api.deepseek.com/v1",
		"tag": "a#b",
		"note": "路径 // 不是注释"
	}`)
	if v["url"] != "https://api.deepseek.com/v1" {
		t.Fatalf("url 被破坏: %v", v["url"])
	}
	if v["tag"] != "a#b" {
		t.Fatalf("tag 被破坏: %v", v["tag"])
	}
	if v["note"] != "路径 // 不是注释" {
		t.Fatalf("note 被破坏: %v", v["note"])
	}
}

// 转义引号不应提前结束字符串
func TestEscapedQuote(t *testing.T) {
	v := parse(t, `{"s": "he said \"hi\" // not comment"}`)
	if v["s"] != `he said "hi" // not comment` {
		t.Fatalf("转义处理错误: %v", v["s"])
	}
}

// Windows 记事本保存会带 UTF-8 BOM，必须能解析
func TestBOM(t *testing.T) {
	src := append([]byte{0xEF, 0xBB, 0xBF},
		[]byte("{\n  // 注释\n  \"a\": 1\n}")...)
	var v map[string]any
	if err := json.Unmarshal(Strip(src), &v); err != nil {
		t.Fatalf("带 BOM 的配置解析失败: %v", err)
	}
	if v["a"].(float64) != 1 {
		t.Fatalf("值不对: %v", v)
	}
}
