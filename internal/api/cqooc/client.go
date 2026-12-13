// Package cqooc implements the wire protocol of 重庆智慧教育平台 (cqooc).
//
// 平台前端为 Vue + Ant Design Pro，所有业务请求走 /api 前缀，并带两段式鉴权：
//
//	请求头 SQLP  —— 登录后拿到的会话 token
//	请求头 ts    —— 毫秒时间戳
//	请求头 sg    —— MD5 签名：
//	                 /pub/*  → MD5("/api" + path + "**2ooc&#(?^&(" + ts)
//	                 已登录  → MD5(token + "_2Cqooc&#(*@&(" + ts)
//	                 未登录  → MD5("")
//
// 响应体可能被 AES-256-CBC / PKCS7 加密，key/iv 硬编码在前端 bundle 里，
// 且登录接口与业务接口用的不是同一对。
package cqooc

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultHost = "https://www.cqooc.com"
	apiPrefix   = "/api"
	// 单个响应体上限，避免异常响应吃满内存
	maxBodyBytes = 8 << 20
)

// 前端 bundle 中硬编码的两对密钥。
var (
	loginKey = []byte("6$0H_3p4$51589O%0KdO?1236.*?89$@")
	loginIV  = []byte("6012785901066678")
	dataKey  = []byte("0$0H_3p4$567890F0Kd0?123456789$@")
	dataIV   = []byte("0012345900000678")
)

// ErrEmptyBody 表示服务端返回 200 但 body 为空（写操作的正常形态）。
var ErrEmptyBody = errors.New("cqooc: empty response body")

// Response 是平台统一的响应信封。
type Response struct {
	Code       int             `json:"code"`
	Message    string          `json:"message"`
	Result     json.RawMessage `json:"result"`
	Encryption bool            `json:"encryption"`
}

// Client 持有一次会话。它不是并发安全的，一个账号一个 Client。
type Client struct {
	Host     string
	HTTP     *http.Client
	Token    string
	UserID   string // 学号（YHH），论坛帖子里的 YHID
	UserName string // 站内账号（YHZH），用于日志前缀
	UA       string
}

// NewClient 创建一个指向 host 的客户端；host 为空时用 DefaultHost。
func NewClient(host string, hc *http.Client) *Client {
	if strings.TrimSpace(host) == "" {
		host = DefaultHost
	}
	host = strings.TrimRight(host, "/")
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		Host: host,
		HTTP: hc,
		UA: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
			"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	}
}

// sign 计算 sg 头。逻辑与前端 axios 拦截器逐字节对齐。
func (c *Client) sign(path string) (ts string, sg string) {
	ts = strconv.FormatInt(time.Now().UnixMilli(), 10)
	var src string
	switch {
	case strings.HasPrefix(path, "/pub/"):
		src = apiPrefix + path + "**2ooc&#(?^&(" + ts
	case c.Token != "":
		src = c.Token + "_2Cqooc&#(*@&(" + ts
	default:
		src = ""
	}
	sum := md5.Sum([]byte(src))
	return ts, hex.EncodeToString(sum[:])
}

// do 发送一个请求并返回解包后的 Result。
//
// 返回值为 json.RawMessage：调用方自行 Unmarshal 到结构体。
// 空 body 时返回 ErrEmptyBody。
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, login bool) (json.RawMessage, error) {
	target := c.Host + apiPrefix + path
	if len(query) > 0 {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + query.Encode()
	}

	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, err
	}

	ts, sg := c.sign(path)
	req.Header.Set("ts", ts)
	req.Header.Set("sg", sg)
	req.Header.Set("User-Agent", c.UA)
	req.Header.Set("Origin", c.Host)
	req.Header.Set("Referer", c.Host+"/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if c.Token != "" {
		req.Header.Set("SQLP", c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	}

	res, err := c.HTTP.Do(req)
	if err != nil && method == "GET" {
		// 网络抖动对读接口影响不大，稍等重试一次
		time.Sleep(400 * time.Millisecond)
		res, err = c.HTTP.Do(req.Clone(ctx))
	}
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBodyBytes))
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			return nil, ErrEmptyBody
		}
		return nil, fmt.Errorf("cqooc: http %d (empty body)", res.StatusCode)
	}

	var envelope Response
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("cqooc: decode envelope: %w (body=%s)", err, truncate(raw, 200))
	}
	if envelope.Code != 200 && envelope.Code != 2000 {
		return nil, &APIError{Code: envelope.Code, Message: envelope.Message}
	}

	result := envelope.Result
	if envelope.Encryption {
		plain, err := decryptResult(result, login)
		if err != nil {
			return nil, fmt.Errorf("cqooc: decrypt result: %w", err)
		}
		result = plain
	}
	return result, nil
}

// APIError 表示服务端在信封里返回了非 200 的业务码。
type APIError struct {
	Code    int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("cqooc: code %d: %s", e.Code, e.Message)
}

// decryptResult 解开加密的 result。result 是 base64 字符串。
func decryptResult(result json.RawMessage, login bool) (json.RawMessage, error) {
	var encoded string
	if err := json.Unmarshal(result, &encoded); err != nil {
		// 已经是明文对象，原样返回。
		return result, nil
	}
	key, iv := dataKey, dataIV
	if login {
		key, iv = loginKey, loginIV
	}
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("base64: %w", err)
	}
	plain, err := decryptCBC(key, iv, ciphertext)
	if err != nil {
		return nil, err
	}
	if !json.Valid(plain) {
		return nil, fmt.Errorf("decrypted payload is not JSON")
	}
	return json.RawMessage(plain), nil
}

func decryptCBC(key, iv, ciphertext []byte) ([]byte, error) {
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("bad ciphertext length %d", len(ciphertext))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, ciphertext)

	pad := int(out[len(out)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(out) {
		return nil, fmt.Errorf("bad pkcs7 padding %d", pad)
	}
	for _, b := range out[len(out)-pad:] {
		if int(b) != pad {
			return nil, fmt.Errorf("bad pkcs7 padding bytes")
		}
	}
	return out[:len(out)-pad], nil
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "..."
}
