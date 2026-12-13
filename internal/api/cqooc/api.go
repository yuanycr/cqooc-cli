package cqooc

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func timeNowMillis() int64 { return time.Now().UnixMilli() }

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ---- 数据模型 ----

// LoginResult 是登录成功后解出的身份信息。
type LoginResult struct {
	SQLP  string `json:"SQLP"`
	YHH   string `json:"YHH"`
	YHZH  string `json:"YHZH"`
	CJSJ  string `json:"CJSJ"`
	SXLP  string `json:"SXLP"`
	Extra map[string]any
}

// Course 对应 /student/my/course/self/list 的一项。
type Course struct {
	ID      string `json:"ID"`   // 课程 ID，即所有接口的 KCID 参数
	KCID    string `json:"KCID"` // 另一套内部 ID，接口不用它
	Name    string `json:"MC"`   // 课程名称
	Teacher string `json:"ZJJS"` // 主讲教师
	Cover   string `json:"FMT"`  // 封面
	School  string `json:"XXMC"` // 学校
	Status  string `json:"ZT"`   // 1=进行中 2=已结束
	Start   string `json:"KCSJ"` // 开课时间（毫秒时间戳字符串）
	End     string `json:"JKSJ"` // 结课时间
}

// Lesson 是一个课件节点（视频/文档/作业/讨论/巩固训练）。
type Lesson struct {
	KJID      string `json:"ID"`   // 课件 ID，start/record/finish 用 KJID
	LX        string `json:"LX"`   // 1=内容 2=作业 3=讨论 5=巩固训练
	MediaType string `json:"MTLX"` // video / doc / audio
	Name      string `json:"MC"`
	ZYID      string `json:"ZYID"`   // 资源 ID
	ChapterID string `json:"ZID"`    // 章 ID
	SectionID string `json:"JID"`    // 节 ID
	VideoSec  Num    `json:"SPSC"`   // 视频时长（秒）
	DocSec    Num    `json:"LLTXSJ"` // 文档浏览时长（秒）
	WorkID    string `json:"CSID"`   // 作业 ID（LX=2）
	TopicID   string `json:"TLID"`   // 讨论 ID（LX=3）

	// 下面两个不在原始 JSON 里，拉章节树时回填，供日志展示
	ChapterName string `json:"-"`
	SectionName string `json:"-"`
}

// Duration 返回该节点的目标时长（秒）。
func (l Lesson) Duration() int {
	if l.VideoSec > 0 {
		return int(l.VideoSec)
	}
	return int(l.DocSec)
}

// StartResult 是 lesson/start 的返回。
type StartResult struct {
	BC   int   `json:"BC"`   // 本次会话起点（秒）
	YBSC int   `json:"YBSC"` // 已播时长（秒）
	ZSC  Num   `json:"ZSC"`  // 总时长（秒），服务端权威
	WTJH []any `json:"WTJH"` // 弹题点
}

// Num 兼容服务端把数字写成字符串或数字两种形态。
type Num int

func (n *Num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*n = Num(int(v))
	return nil
}

// Progress 是 lesson/progress 的一项，JD 为百分比。
type Progress struct {
	KJID string `json:"KJID"`
	JD   Num    `json:"JD"`
}

// OnlineStat 是在线心跳参数（前端每 25.03 秒打一次）。
type OnlineStat struct {
	CourseID string
	Kind     string // "COR" 课程页 / "CO" 其它
	IsJS     int    // 教师认证标记 1/2
	IsSP     int
	IsBX     int
	XXID     string // 学校 ID
	XSXXID   string
}

// ---- 登录 ----

// cnonce 生成 16 位大写十六进制串，算法与前端 cnonce() 一致。
func cnonce() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return strings.ToUpper(hex.EncodeToString(buf)), nil
}

// Login 执行完整的账密登录，成功时把 token 写进 Client。
func (c *Client) Login(ctx context.Context, account, password string) (*LoginResult, error) {
	raw, err := c.do(ctx, "GET", "/auth/user/login/", nil, nil, false)
	if err != nil {
		return nil, fmt.Errorf("get nonce: %w", err)
	}
	var nonceResp struct {
		NONCE string `json:"NONCE"`
	}
	if err := json.Unmarshal(raw, &nonceResp); err != nil {
		return nil, fmt.Errorf("decode nonce: %w", err)
	}
	if nonceResp.NONCE == "" {
		return nil, fmt.Errorf("cqooc: empty nonce")
	}

	cn, err := cnonce()
	if err != nil {
		return nil, err
	}
	h1 := strings.ToUpper(hash256(password))
	h2 := strings.ToUpper(hash256(nonceResp.NONCE + h1 + cn))

	body := map[string]string{
		"DLZH":   account,
		"DLMM":   h2,
		"NONCE":  nonceResp.NONCE,
		"CNONCE": cn,
		"QMLX":   "",
		"YZMLP":  "",
	}
	raw, err = c.do(ctx, "POST", "/auth/user/login/do", nil, body, true)
	if err != nil {
		return nil, fmt.Errorf("login: %w", err)
	}

	var out LoginResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode login result: %w", err)
	}
	if out.SQLP == "" {
		return nil, fmt.Errorf("cqooc: login succeeded but SQLP is empty")
	}
	c.Token = out.SQLP
	// 学号（YHH）是论坛帖子里的 YHID，判断“我回复过没”靠它
	c.UserID = out.YHH
	c.UserName = out.YHZH
	return &out, nil
}

// LoginWithCookie 用已有会话恢复（只支持 SQLP token 形式）。
func (c *Client) LoginWithCookie(_ context.Context, cookie string) error {
	token := strings.TrimSpace(cookie)
	if token == "" {
		return fmt.Errorf("cqooc: empty cookie")
	}
	// 允许直接粘贴整段 Cookie 或 "SQLP=xxx"。
	if i := strings.Index(token, "SQLP="); i >= 0 {
		token = token[i+len("SQLP="):]
		if j := strings.IndexAny(token, ";,"); j >= 0 {
			token = token[:j]
		}
	}
	c.Token = strings.TrimSpace(token)
	return nil
}

func hash256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ---- 课程 / 章节 ----

// Courses 拉取当前账号的课程列表。
func (c *Client) Courses(ctx context.Context, pageSize int) ([]Course, error) {
	if pageSize <= 0 {
		pageSize = 200
	}
	q := url.Values{}
	q.Set("pageNo", "1")
	q.Set("pageSize", strconv.Itoa(pageSize))
	raw, err := c.do(ctx, "GET", "/student/my/course/self/list", q, nil, false)
	if err != nil {
		return nil, err
	}
	var out []Course
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode courses: %w", err)
	}
	return out, nil
}

// chapterNode / sectionNode 只保留解树需要的字段。
type chapterNode struct {
	ID       string        `json:"ZJID"`
	Name     string        `json:"ZJMC"`
	Sections []sectionNode `json:"ZLJH"`
}

type sectionNode struct {
	ID      string   `json:"ZJID"`
	Name    string   `json:"ZJMC"`
	Lessons []Lesson `json:"KJJH"`
}

// Chapters 拉取课程完整章节树。
func (c *Client) Chapters(ctx context.Context, kcid string) ([]chapterNode, error) {
	q := url.Values{}
	q.Set("KCID", kcid)
	raw, err := c.do(ctx, "GET", "/student/course/chapter/full/list", q, nil, false)
	if err != nil {
		return nil, err
	}
	var out []chapterNode
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode chapters: %w", err)
	}
	return out, nil
}

// FlattenLessons 把章节树拍平成课件列表。
func (c *Client) FlattenLessons(ctx context.Context, kcid string) ([]Lesson, error) {
	chapters, err := c.Chapters(ctx, kcid)
	if err != nil {
		return nil, err
	}
	var out []Lesson
	for _, ch := range chapters {
		for _, sec := range ch.Sections {
			for _, ls := range sec.Lessons {
				ls.ChapterName = ch.Name
				ls.SectionName = sec.Name
				out = append(out, ls)
			}
		}
	}
	return out, nil
}

// Progresses 拉取课时进度（JD 为百分比）。
func (c *Client) Progresses(ctx context.Context, kcid string, kjid string) ([]Progress, error) {
	q := url.Values{}
	q.Set("KCID", kcid)
	if kjid != "" {
		q.Set("KJID", kjid)
	}
	raw, err := c.do(ctx, "GET", "/student/course/lesson/progress", q, nil, false)
	if err != nil {
		return nil, err
	}
	var out []Progress
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode progress: %w", err)
	}
	return out, nil
}

// ---- 学习三段式 ----

// Start 开始学习某节课，返回服务端下发的总时长与会话起点。
func (c *Client) Start(ctx context.Context, kcid, kjid string) (*StartResult, error) {
	q := url.Values{}
	q.Set("KCID", kcid)
	q.Set("KJID", kjid)
	raw, err := c.do(ctx, "PUT", "/student/course/lesson/start", q, nil, false)
	if err != nil {
		return nil, err
	}
	var out StartResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode start: %w", err)
	}
	return &out, nil
}

// Record 上报当前进度（秒）。该接口成功时返回空 body。
func (c *Client) Record(ctx context.Context, kcid, kjid string, seconds int) error {
	q := url.Values{}
	q.Set("KCID", kcid)
	q.Set("KJID", kjid)
	q.Set("DQJD", strconv.Itoa(seconds))
	_, err := c.do(ctx, "PUT", "/student/course/lesson/record", q, nil, false)
	if err != nil && err != ErrEmptyBody {
		return err
	}
	return nil
}

// Finish 结束学习并落库。
func (c *Client) Finish(ctx context.Context, kcid, kjid string) error {
	q := url.Values{}
	q.Set("KCID", kcid)
	q.Set("KJID", kjid)
	_, err := c.do(ctx, "PUT", "/student/course/lesson/finish", q, nil, false)
	if err != nil && err != ErrEmptyBody {
		return err
	}
	return nil
}

// Heartbeat 打一次在线心跳。签名独立于主签名方案。
func (c *Client) Heartbeat(ctx context.Context, stat OnlineStat) error {
	now := strconv.FormatInt(timeNowMillis(), 10)
	sum := md5Hex("1_#F11" + stat.CourseID + "L?5" + now)
	sign := sum[8:24]

	q := url.Values{}
	q.Set("kcid", stat.CourseID)
	q.Set("mod", stat.Kind)
	q.Set("js", strconv.Itoa(stat.IsJS))
	q.Set("sp", strconv.Itoa(stat.IsSP))
	q.Set("bx", strconv.Itoa(stat.IsBX))
	q.Set("xx", stat.XXID)
	q.Set("xsxx", stat.XXID)
	q.Set("uid", "")
	q.Set("time", now)
	q.Set("sign", sign)

	_, err := c.do(ctx, "GET", "/stat/course/online/in", q, nil, false)
	return err
}

// ---- 讨论 ----

// ForumTopic 是「章节讨论区」的一个主题帖。
type ForumTopic struct {
	ID   string `json:"ID"`
	BT   string `json:"BT"`
	PLSL int    `json:"PLSL"`
	YHID string `json:"YHID"`
}

// ForumPost 是一条回复。
type ForumPost struct {
	ID   string `json:"ID"`
	YHID string `json:"YHID"`
	YHXM string `json:"YHXM"`
	NR   string `json:"NR"`
	DJ   string `json:"DJ"`
}

// ForumTopics 拉取课程讨论区的全部主题帖。
func (c *Client) ForumTopics(ctx context.Context, kcid string) ([]ForumTopic, error) {
	q := url.Values{}
	q.Set("KCID", kcid)
	q.Set("pageNo", "1")
	q.Set("pageSize", "100")
	raw, err := c.do(ctx, "GET", "/student/forum/list", q, nil, false)
	if err != nil {
		return nil, err
	}
	var out []ForumTopic
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode topics: %w", err)
	}
	return out, nil
}

// ForumPosts 拉取某个主题帖下的回复（第一页 100 条）。
func (c *Client) ForumPosts(ctx context.Context, kcid, fjid string) []ForumPost {
	q := url.Values{}
	q.Set("KCID", kcid)
	q.Set("FJID", fjid)
	q.Set("pageNo", "1")
	q.Set("pageSize", "100")
	raw, err := c.do(ctx, "GET", "/student/forum/post/list", q, nil, false)
	if err != nil {
		return nil
	}
	var out []ForumPost
	_ = json.Unmarshal(raw, &out)
	return out
}

// TopicDetail 是主题帖的正文与作者信息。
type TopicDetail struct {
	ID   string
	BT   string // 标题
	NR   string // 正文（含 HTML）
	LX   string
	YHID string
	YHXM string
	CJSJ string
}

// TopicDetail 拉取主题帖详情。
func (c *Client) TopicDetail(ctx context.Context, kcid, tid string) (*TopicDetail, error) {
	q := url.Values{}
	q.Set("KCID", kcid)
	q.Set("ID", tid)
	raw, err := c.do(ctx, "GET", "/student/forum/detail", q, nil, false)
	if err != nil {
		return nil, err
	}
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("decode detail: %w", err)
	}
	return &TopicDetail{
		ID:   str(d["ID"]),
		BT:   str(d["BT"]),
		NR:   str(d["NR"]),
		LX:   str(d["LX"]),
		YHID: str(d["YHID"]),
		YHXM: str(d["YHXM"]),
		CJSJ: str(d["CJSJ"]),
	}, nil
}

// Reply 往主题帖回一条帖（内部自己取详情）。
func (c *Client) Reply(ctx context.Context, kcid, tlid, content string) error {
	d, err := c.TopicDetail(ctx, kcid, tlid)
	if err != nil {
		return fmt.Errorf("取主帖: %w", err)
	}
	return c.ReplyTo(ctx, kcid, d, content)
}

// ReplyTo 用已有详情发帖，避免重复请求。
func (c *Client) ReplyTo(ctx context.Context, kcid string, d *TopicDetail, content string) error {
	q := url.Values{}
	q.Set("KCID", kcid)
	body := map[string]any{
		"BT":       d.BT,
		"CJSJ":     d.CJSJ,
		"FJID":     d.ID,
		"KCID":     kcid,
		"LX":       d.LX,
		"YHID":     d.YHID,
		"YHXM":     d.YHXM,
		"TLID":     d.ID,
		"DJ":       1,
		"NR":       content,
		"TPLB":     []any{},
		"BHFDYHID": d.YHID,
	}
	_, err := c.do(ctx, "POST", "/student/forum/post/create", q, body, false)
	if err != nil && err != ErrEmptyBody {
		return err
	}
	return nil
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
