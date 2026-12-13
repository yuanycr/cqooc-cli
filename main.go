// Command cqooc-cli 是重庆智慧教育平台（cqooc）的课程自动化工具。
//
// 用法见 usage()；配置见 cqooc.json（cqooc-cli init 生成模板）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cqooc-cli/internal/ai"
	api "cqooc-cli/internal/api/cqooc"
	"cqooc-cli/internal/jsonc"
	"cqooc-cli/internal/logx"
	"cqooc-cli/internal/runner"
)

// log 是全局日志器，main 里初始化。
var log *logx.Logger

// Account 是一个账号配置。
type Account struct {
	Name     string `json:"name"`
	Username string `json:"username"`
	Password string `json:"password"`
	Host     string `json:"host"`
}

// Config 是配置文件结构。
type Config struct {
	Accounts       []Account `json:"accounts"`
	VideoModel     int       `json:"videoModel"`  // 刷课：0 不刷 / 1 普通 / 2 暴力 / 3 多任务点
	ReplyModel     int       `json:"replyModel"`  // 回帖：0 不回 / 1 AI 回帖
	ReplyMinSec    int       `json:"replyMinSec"` // 回帖间隔下限（秒）
	ReplyMaxSec    int       `json:"replyMaxSec"` // 回帖间隔上限（秒）
	Step           int       `json:"step"`        // 普通模式步长（秒）
	Speed          float64   `json:"speed"`       // 普通模式倍速
	Jitter         float64   `json:"jitter"`      // 上报间隔抖动
	DelayMs        int       `json:"delayMs"`     // 节点间隔
	Heartbeat      bool      `json:"heartbeat"`   // 在线心跳
	MaxNodes       int       `json:"maxNodes"`    // 单课最多处理节点数
	Parallel       int       `json:"parallel"`    // 多任务点并发数
	IncludeCourses []string  `json:"includeCourses"`
	ExcludeCourses []string  `json:"excludeCourses"`
	AI             ai.Config `json:"ai"`
}

const defaultConfig = `{
  // ========== 账号 ==========
  "accounts": [
    {
      "name": "主账号",              // 备注名，随便写
      "username": "你的账号",         // 平台登录账号
      "password": "你的密码",         // 平台登录密码
      "host": ""                     // 留空=www.cqooc.com；职教节点填 https://vocational.cq.smartedu.cn
    }
  ],

  // ========== 刷课开关 ==========
  // 0 = 不刷课（只回帖）
  // 1 = 普通模式：按真实时长推进，最像真人，一门 6 小时的课要跑 6 小时
  // 2 = 暴力模式：一次性上报到服务端下发的总时长，几十秒刷完一门
  // 3 = 多任务点：同时推进 N 个课件（N = parallel），节奏仍是真实时长
  "videoModel": 2,

  "step": 5,        // 普通模式每次上报推进多少秒（真实前端就是 5 秒，别乱改）
  "speed": 1.0,     // 普通模式倍速，1.0=真实速度
  "jitter": 0.15,   // 上报间隔抖动比例，0.15 = ±15%；另含 3% 概率模拟播放卡顿
  "delayMs": 2000,  // 两个课件之间的间隔（毫秒）
  "heartbeat": true,// 是否每 25 秒打一次在线心跳
  "maxNodes": 0,    // 单门课最多处理多少个课件，0=不限
  "parallel": 4,    // 多任务点并发数（videoModel=3 时生效）

  // ========== 回帖开关（与刷课完全独立）==========
  // 0 = 不回帖
  // 1 = AI 逐个生成并回帖：未回复的话题全部处理，每个话题只回 1 条
  //     （需配置下面的 ai 段）
  "replyModel": 0,

  // 相邻两条回复之间的间隔（秒），在这个范围内取随机值
  "replyMinSec": 30,
  "replyMaxSec": 90,

  // ========== 课程筛选（按课程名包含关键字）==========
  "includeCourses": [],
  "excludeCourses": [],

  // ========== AI 回帖（replyModel=1 时必需）==========
  "ai": {
    "baseUrl": "https://api.deepseek.com/v1",  // 要带 /v1，不要带 /chat/completions
    "apiKey": "",                              // 你的 API Key
    "model": "deepseek-chat",                  // 模型名
    "temperature": 0.9,                        // 0.9 偏发散，回帖需要点变化
    "system": "",                              // 留空用内置人设
    "minLen": 40,                              // 回复最少多少个汉字
    "maxLen": 400,                             // 回复最多多少个汉字，超了自动截断
    "maxTokens": 0,                            // 0 = 按 maxLen 自动推算
    "retry": 3                                 // 不合格时重写几次
  }
}`

// 项目信息，发布时改这里就行
const (
	appName = "cqooc-cli"
	appVer  = "v1.0.0"
	repoURL = "https://github.com/yuanglove/cqooc-cli"
)

// printBanner 打印启动公告。
func printBanner() {
	fmt.Print(`
============================================================
        仅用于学习交流，请勿用于违法和商业用途！！！
============================================================
  ` + appName + ` ` + appVer + `   重庆智慧教育平台课程工具
  GitHub: ` + repoURL + `

  -----公告-----
  本软件开源免费，没有任何收费版本。请勿相信任何贩卖信息，
  禁止用于代刷代考等商业用途。使用本工具产生的一切后果
  由使用者自行承担，请遵守所在学校的学术诚信规定。

  配置文件生成器：运行本目录下的 配置生成器.html
============================================================

`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]

	cfgPath := "cqooc.json"
	if v := os.Getenv("CQOOC_CONFIG"); v != "" {
		cfgPath = v
	}
	// 当前目录找不到配置时，回退到 exe 所在目录（双击运行更不容易出错）
	if _, err := os.Stat(cfgPath); err != nil && !filepath.IsAbs(cfgPath) {
		if exe, e2 := os.Executable(); e2 == nil {
			dir := filepath.Dir(exe)
			alt := filepath.Join(dir, cfgPath)
			if _, e3 := os.Stat(alt); e3 == nil {
				_ = os.Chdir(dir)
				cfgPath = alt
			}
		}
	}
	if cmd == "init" {
		initConfig(cfgPath)
		return
	}
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		printBanner()
		usage()
		return
	}

	cfg := loadConfig(cfgPath)
	acc := cfg.Accounts[0]

	if v := os.Getenv("CQOOC_PASSWORD"); v != "" {
		acc.Password = v
	}
	client := api.NewClient(acc.Host, nil)
	savedToken, savedUID, savedName := loadState(acc.Username)
	client.Token, client.UserID = savedToken, savedUID

	// 只有会产生大量输出的命令才启用日志；
	// courses --json 这类机器读取的输出不能被日志行污染。
	if cmd == "run" || cmd == "replyall" || cmd == "login" {
		printBanner()
		log = logx.New("logs")
		defer log.Close()
		prefix := savedName
		if prefix == "" {
			prefix = acc.Username
		}
		log.SetAccount(prefix)
		if p := log.Path(); p != "" {
			log.Infof("日志文件：%s", p)
		}
	} else {
		// 其他命令不写文件，但保留一个不会 panic 的实例
		log = logx.New("")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 没有缓存 token 时自动登录，避免上手就撞 401
	if cmd != "login" && client.Token == "" {
		if acc.Username == "" || acc.Password == "" {
			fatal(fmt.Errorf("配置里没有账号或密码，请先填好 cqooc.json"))
		}
		log.Infof("未找到登录状态，正在自动登录…")
		if _, err := client.Login(ctx, acc.Username, acc.Password); err != nil {
			fatal(fmt.Errorf("自动登录失败：%w", err))
		}
		saveState(acc.Username, client.Token, client.UserID, client.UserName)
		log.SetAccount(client.UserName)
	}

	switch cmd {
	case "login":
		doLogin(ctx, client, acc)
	case "courses":
		listCourses(ctx, client, args)
	case "tree":
		showTree(ctx, client, mustArg(args, "<KCID>"))
	case "progress":
		showProgress(ctx, client, mustArg(args, "<KCID>"))
	case "run":
		runCmd(ctx, client, cfg, args)
	case "forum":
		showForum(ctx, client, cfg, mustArg(args, "<KCID>"))
	case "replyall":
		replyAllCmd(ctx, client, cfg, args)
	default:
		usage()
		os.Exit(2)
	}
}

func doLogin(ctx context.Context, c *api.Client, acc Account) {
	res, err := c.Login(ctx, acc.Username, acc.Password)
	if err != nil {
		fatal(err)
	}
	saveState(acc.Username, c.Token, c.UserID, res.YHZH)
	if log != nil {
		log.SetAccount(res.YHZH)
		log.Infof("登录成功：%s（%s），token 已缓存", res.YHZH, res.YHH)
	} else {
		fmt.Printf("登录成功：%s（%s）\ntoken 已缓存\n", res.YHZH, res.YHH)
	}
}

func listCourses(ctx context.Context, c *api.Client, args []string) {
	courses, err := c.Courses(ctx, 200)
	if err != nil {
		fatal(err)
	}
	asJSON := false
	for _, a := range args {
		if a == "--json" {
			asJSON = true
		}
	}
	if asJSON {
		type row struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Status  string `json:"status"`
			School  string `json:"school"`
			Teacher string `json:"teacher"`
		}
		out := make([]row, 0, len(courses))
		for _, v := range courses {
			out = append(out, row{v.ID, v.Name, v.Status, v.School, v.Teacher})
		}
		raw, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(raw))
		return
	}
	names := map[string]string{"1": "进行中", "2": "已结束"}
	for _, v := range courses {
		status := names[v.Status]
		if status == "" {
			status = "状态" + v.Status
		}
		fmt.Printf("%-20s %-6s %s | %s\n", v.ID, status, v.Name, v.School)
	}
}

func showTree(ctx context.Context, c *api.Client, kcid string) {
	lessons, err := c.FlattenLessons(ctx, kcid)
	if err != nil {
		fatal(err)
	}
	videoSec, docSec := 0, 0
	for _, l := range lessons {
		tag := l.MediaType
		if tag == "" {
			tag = "LX" + l.LX
		}
		switch l.MediaType {
		case "video":
			videoSec += l.Duration()
		case "doc":
			docSec += l.Duration()
		}
		fmt.Printf("[%s|%-5s] %5d  %s  %s\n", l.LX, tag, l.Duration(), l.KJID, l.Name)
	}
	fmt.Printf("\n共 %d 个节点：视频 %d 秒（%.1f 小时），文档 %d 秒\n",
		len(lessons), videoSec, float64(videoSec)/3600, docSec)
}

func showProgress(ctx context.Context, c *api.Client, kcid string) {
	list, err := c.Progresses(ctx, kcid, "")
	if err != nil {
		fatal(err)
	}
	for _, p := range list {
		fmt.Printf("%-34s JD=%d%%\n", p.KJID, p.JD)
	}
	fmt.Printf("共 %d 条进度记录\n", len(list))
}

// reorderFlags 把 flag 及其取值挪到前面，位置参数放后面。
//
// Go 标准库 flag 遇到第一个非 flag 参数就停止解析，
// 所以 "run <KCID> --video 0" 里的 --video 会被静默忽略——
// 这曾导致一次真实的误发帖。这里统一重排，两种写法都成立。
func reorderFlags(args []string, takesValue map[string]bool) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) > 0 && a[0] == '-' && a != "-" {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if k := strings.IndexByte(name, '='); k >= 0 {
				continue // --flag=value 自带取值
			}
			if takesValue[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, a)
	}
	return append(flags, positional...)
}

// nodeTag 生成 yatori 风格的【课程】【章节】【课件】前缀。
func nodeTag(ev runner.Event) string {
	var b strings.Builder
	if ev.Course != "" {
		b.WriteString("【" + ev.Course + "】")
	}
	if ev.Chapter != "" && ev.Chapter != ev.Lesson {
		b.WriteString("【" + ev.Chapter + "】")
	}
	if ev.Lesson != "" {
		b.WriteString("【" + ev.Lesson + "】")
	}
	return b.String()
}

// eventHandler 把 runner 事件打成 yatori 风格的日志行。
func eventHandler() func(runner.Event) {
	return func(ev runner.Event) {
		if log == nil {
			return
		}
		switch ev.Phase {
		case runner.PhaseStart:
			log.Infof("[%s] 获取课程章节成功，待处理 %d 个课件", ev.Course, ev.Total)
		case runner.PhaseSkip:
			log.Infof("%s >>> %s", nodeTag(ev), ev.Message)
		case runner.PhaseTick:
			if ev.Kind == "doc" {
				return
			}
			log.Infof("%s >>> 提交状态：false 观看时间：%d/%d 观看进度：%.2f%%",
				nodeTag(ev), ev.Position, ev.Total, ev.Percent)
		case runner.PhaseDone:
			if ev.Kind == "doc" {
				log.Infof("%s >>> 文档阅览状态：true", nodeTag(ev))
				return
			}
			log.Infof("%s >>> 提交状态：true 观看时间：%d/%d 观看进度：100.00%%",
				nodeTag(ev), ev.Total, ev.Total)
		case runner.PhaseFail:
			log.Warnf("%s >>> 失败：%s", nodeTag(ev), ev.Message)
		}
	}
}

func runCmd(ctx context.Context, c *api.Client, cfg Config, args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	max := fs.Int("max", cfg.MaxNodes, "本次最多处理节点数")
	video := fs.Int("video", cfg.VideoModel, "刷课：0 不刷 / 1 普通 / 2 暴力 / 3 多任务点")
	reply := fs.Int("reply", cfg.ReplyModel, "回帖：0 不回 / 1 AI")
	dry := fs.Bool("dry", false, "回帖只打印不发送")
	kjid := fs.String("kjid", "", "只刷指定课件 ID")
	_ = fs.Parse(reorderFlags(args, map[string]bool{
		"video": true, "reply": true, "max": true, "kjid": true,
	}))
	only := fs.Arg(0)

	videoName := map[int]string{0: "不刷", 1: "普通(真实时长)", 2: "暴力(秒刷)",
		3: fmt.Sprintf("多任务点(%d 并发)", effectiveParallel(cfg.Parallel))}[*video]
	replyName := map[int]string{0: "不回", 1: "AI 自动回帖"}[*reply]
	log.Infof("生效设置：刷课=%s｜回帖=%s｜干跑=%v", videoName, replyName, *dry)

	if *video == 0 && *reply == 0 {
		log.Infof("两个开关都是 0，不会做任何写入")
		return
	}

	log.Infof("开始执行任务扫描...")
	courses, err := c.Courses(ctx, 200)
	if err != nil {
		fatal(err)
	}

	var picked []api.Course
	for _, co := range courses {
		if only != "" && co.ID != only {
			continue
		}
		if !wantCourse(co.Name, cfg) {
			continue
		}
		picked = append(picked, co)
	}
	log.Infof("共 %d 门课程，筛选后 %d 门", len(courses), len(picked))

	for _, course := range picked {
		var wg sync.WaitGroup

		// 章节树只拉一次：回帖用它排序，刷课直接复用
		lessons, lerr := c.FlattenLessons(ctx, course.ID)
		if lerr != nil {
			log.Warnf("[%s] 获取章节失败：%v", course.Name, lerr)
		}

		// 回帖与刷课并发：普通模式刷完要几小时，回帖不该被拖到最后
		if *reply > 0 {
			minS, maxS := cfg.ReplyMinSec, cfg.ReplyMaxSec
			if minS <= 0 {
				minS = 30
			}
			if maxS <= 0 {
				maxS = 90
			}
			var ordered []api.ForumTopic
			for _, ls := range lessons {
				if ls.LX == "3" && ls.TopicID != "" {
					ordered = append(ordered, api.ForumTopic{ID: ls.TopicID, BT: ls.Name})
				}
			}
			wg.Add(1)
			go func(co api.Course, topics []api.ForumTopic) {
				defer wg.Done()
				doReplies(ctx, c, cfg, co.Name, co.ID, replySpec{
					Dry:    *dry,
					MinS:   minS,
					MaxS:   maxS,
					Topics: topics,
				})
			}(course, ordered)
		} else {
			log.Infof("[%s] replyModel=0，跳过回帖", course.Name)
		}

		// 刷课
		if *video == 0 {
			log.Infof("[%s] videoModel=0，跳过刷课", course.Name)
		} else {
			log.Infof("[%s] 正在学习该课程", course.Name)
			st, err := runner.RunCourse(ctx, c, course.Name, course.ID, runner.Options{
				Mode:      runner.Mode(*video),
				Step:      cfg.Step,
				Speed:     cfg.Speed,
				Jitter:    cfg.Jitter,
				Delay:     time.Duration(cfg.DelayMs) * time.Millisecond,
				Heartbeat: cfg.Heartbeat,
				MaxNodes:  *max,
				OnlyKJID:  *kjid,
				Parallel:  cfg.Parallel,
				Lessons:   lessons,
				OnEvent:   eventHandler(),
			})
			if err != nil {
				log.Warnf("[%s] 刷课中断：%v", course.Name, err)
			}
			log.Infof("[%s] 刷课结束：完成 %d｜跳过 %d｜失败 %d",
				course.Name, st.Done, st.Skipped, st.Failed)
		}

		wg.Wait()
	}
}

func showForum(ctx context.Context, c *api.Client, cfg Config, kcid string) {
	topics, err := c.ForumTopics(ctx, kcid)
	if err != nil {
		fatal(err)
	}
	pending := 0
	for _, t := range topics {
		mine := hasMyPost(ctx, c, kcid, t.ID)
		if !mine {
			pending++
		}
		mark := "TODO"
		if mine {
			mark = "OK  "
		}
		fmt.Printf("%s 回复=%-4d %-26s %s\n", mark, t.PLSL, t.BT, t.ID)
	}
	fmt.Printf("\n共 %d 个话题，未回复 %d 个\n", len(topics), pending)
}

func hasMyPost(ctx context.Context, c *api.Client, kcid, tid string) bool {
	if c.UserID == "" {
		return false
	}
	for _, p := range c.ForumPosts(ctx, kcid, tid) {
		if p.YHID == c.UserID {
			return true
		}
	}
	return false
}

// replySpec 是回帖的参数集合，run 和 replyall 共用。
type replySpec struct {
	Dry     bool
	MinS    int              // 最小间隔秒
	MaxS    int              // 最大间隔秒
	TopicID string           // 非空时只处理这个话题
	Report  string           // 非空时把「问题 + 生成内容」导出成 Markdown
	Topics  []api.ForumTopic // 非空时按此顺序处理（来自章节树）
}

// doReplies 用 AI 逐个话题生成回复并发送，返回 发送/跳过/失败 数量。
//
// 只处理「我还没回复过」的话题，因此可重复执行。
func doReplies(ctx context.Context, c *api.Client, cfg Config, courseName, kcid string, sp replySpec) (int, int, int) {
	// 安全闸：拿不到学号就无法判断“我回没回过”，
	// 宁可不回，也不能把所有话题重复回一遍。
	if c.UserID == "" {
		log.Warnf("[%s] 回帖跳过：无法识别当前用户（请重新执行 login）", courseName)
		return 0, 0, 0
	}

	gen := ai.New(cfg.AI)
	if !gen.Enabled() {
		log.Warnf("[%s] 回帖跳过：未配置 ai.baseUrl / ai.apiKey", courseName)
		return 0, 0, 0
	}
	topics := sp.Topics
	if len(topics) == 0 {
		var err error
		topics, err = c.ForumTopics(ctx, kcid)
		if err != nil {
			log.Errorf("[%s] 取讨论话题失败：%v", courseName, err)
			return 0, 0, 0
		}
	}

	var pending []api.ForumTopic
	for _, tp := range topics {
		if sp.TopicID != "" {
			if tp.ID == sp.TopicID {
				pending = append(pending, tp)
			}
			continue
		}
		if hasMyPost(ctx, c, kcid, tp.ID) {
			continue
		}
		pending = append(pending, tp)
	}
	if len(pending) == 0 {
		log.Infof("[%s] 所有讨论话题都已回复过", courseName)
		return 0, 0, 0
	}
	log.Infof("[%s] 待回复话题 %d 个", courseName, len(pending))

	type rec struct{ ID, Title, Question, Answer string }
	var records []rec

	sent, failed := 0, 0
	for i, tp := range pending {
		detail, derr := c.TopicDetail(ctx, kcid, tp.ID)
		if derr != nil {
			log.Warnf("【%s】【%s】 >>> 取话题详情失败：%v", courseName, tp.BT, derr)
			failed++
			continue
		}
		question := stripHTML(detail.NR)
		content, err := gen.GenerateCtx(ctx, courseName, tp.BT, question)
		if err != nil {
			log.Warnf("【%s】【%s】 >>> 生成失败：%v", courseName, tp.BT, err)
			failed++
			continue
		}
		records = append(records, rec{ID: tp.ID, Title: tp.BT, Question: question, Answer: content})
		if sp.Dry {
			log.Infof("【%s】【%s】 >>> [干跑] %s", courseName, tp.BT, content)
			continue
		}
		if err := c.ReplyTo(ctx, kcid, detail, content); err != nil {
			log.Warnf("【%s】【%s】 >>> 发送失败：%v", courseName, tp.BT, err)
			failed++
		} else {
			sent++
			log.Infof("【%s】【%s】 >>> 回帖成功 %d 字：%s",
				courseName, tp.BT, len([]rune(content)), trunc(content, 40))
		}
		if i < len(pending)-1 && !sp.Dry {
			d := sp.MinS
			if sp.MaxS > sp.MinS {
				d = sp.MinS + (i*7)%(sp.MaxS-sp.MinS+1)
			}
			select {
			case <-ctx.Done():
				return sent, 0, failed
			case <-time.After(time.Duration(d) * time.Second):
			}
		}
	}
	log.Infof("[%s] 回帖结束：发送 %d｜失败 %d", courseName, sent, failed)

	if sp.Report != "" && len(records) > 0 {
		var b strings.Builder
		b.WriteString("# 讨论对照报告\n\n")
		b.WriteString("课程：" + courseName + "（" + kcid + "）\n\n")
		fmt.Fprintf(&b, "共 %d 条\n\n---\n\n", len(records))
		for i, r := range records {
			fmt.Fprintf(&b, "## %d. %s\n\n", i+1, r.Title)
			if r.Question != "" {
				fmt.Fprintf(&b, "**问题**：%s\n\n", r.Question)
			}
			fmt.Fprintf(&b, "**回答**：%s\n\n", r.Answer)
			fmt.Fprintf(&b, "字数：%d　ID：`%s`\n\n", len([]rune(r.Answer)), r.ID)
		}
		if err := os.WriteFile(sp.Report, []byte(b.String()), 0o644); err == nil {
			log.Infof("报告已写入：%s", sp.Report)
		} else {
			log.Warnf("报告写入失败：%v", err)
		}
	}
	return sent, 0, failed
}

// replyAllCmd 是独立的回帖命令，参数优先取命令行，缺省取配置。
func replyAllCmd(ctx context.Context, c *api.Client, cfg Config, args []string) {
	fs := flag.NewFlagSet("replyall", flag.ExitOnError)
	dry := fs.Bool("dry", false, "只打印不发送")
	minS := fs.Int("min", cfg.ReplyMinSec, "最小间隔（秒）")
	maxS := fs.Int("max", cfg.ReplyMaxSec, "最大间隔（秒）")
	topic := fs.String("topic", "", "只处理指定话题 ID（常配合 --dry 验证效果）")
	report := fs.String("report", "", "把「问题 + 生成内容」导出成 Markdown")
	_ = fs.Parse(reorderFlags(args, map[string]bool{"min": true, "max": true, "topic": true, "report": true}))
	kcid := fs.Arg(0)
	if kcid == "" {
		fatal(fmt.Errorf("缺少 KCID"))
	}
	if *minS <= 0 {
		*minS = 30
	}
	if *maxS <= 0 {
		*maxS = 90
	}
	if *dry {
		fmt.Println("干跑模式：只生成不发送")
	}
	// 取课程名用于生成上下文
	courseName := kcid
	if courses, err := c.Courses(ctx, 200); err == nil {
		for _, co := range courses {
			if co.ID == kcid {
				courseName = co.Name
				break
			}
		}
	}
	doReplies(ctx, c, cfg, courseName, kcid, replySpec{
		Dry: *dry, MinS: *minS, MaxS: *maxS, TopicID: *topic, Report: *report,
	})
}

// stripHTML 粗略去掉 HTML 标签与常见实体，用于把话题正文喂给模型。
func stripHTML(s string) string {
	var b strings.Builder
	skip := false
	for _, r := range s {
		switch {
		case r == '<':
			skip = true
		case r == '>':
			skip = false
		case !skip:
			b.WriteRune(r)
		}
	}
	out := b.String()
	for _, kv := range [][2]string{
		{"&nbsp;", " "}, {"&amp;", "&"}, {"&lt;", "<"},
		{"&gt;", ">"}, {"&quot;", `"`}, {"&#39;", "'"},
	} {
		out = strings.ReplaceAll(out, kv[0], kv[1])
	}
	out = strings.Join(strings.Fields(out), " ")
	if r := []rune(out); len(r) > 200 {
		out = string(r[:200])
	}
	return strings.TrimSpace(out)
}

// effectiveParallel 返回实际并发数（多任务点默认 4，上限 8）。
func effectiveParallel(n int) int {
	if n < 2 {
		return 4
	}
	if n > 8 {
		return 8
	}
	return n
}

func wantCourse(name string, cfg Config) bool {
	for _, k := range cfg.ExcludeCourses {
		if k != "" && strings.Contains(name, k) {
			return false
		}
	}
	if len(cfg.IncludeCourses) == 0 {
		return true
	}
	for _, k := range cfg.IncludeCourses {
		if k != "" && strings.Contains(name, k) {
			return true
		}
	}
	return false
}

func initConfig(path string) {
	if _, err := os.Stat(path); err == nil {
		fmt.Println("配置已存在：", path)
		return
	}
	if err := os.WriteFile(path, []byte(defaultConfig), 0o644); err != nil {
		fatal(err)
	}
	fmt.Println("已生成：", path, "\n请填写账号后运行 cqooc-cli login")
}

func statePath(user string) string {
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, user)
	return filepath.Join(".", ".cqooc-state-"+safe+".json")
}

func loadState(user string) (token, uid, name string) {
	raw, err := os.ReadFile(statePath(user))
	if err != nil {
		return "", "", ""
	}
	var v struct {
		Token  string `json:"token"`
		UserID string `json:"userId"`
		Name   string `json:"name"`
	}
	_ = json.Unmarshal(raw, &v)
	return v.Token, v.UserID, v.Name
}

func saveState(user, token, uid, name string) {
	raw, _ := json.Marshal(map[string]string{
		"token": token, "userId": uid, "name": name,
	})
	_ = os.WriteFile(statePath(user), raw, 0o600)
}

func loadConfig(path string) Config {
	raw, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取配置失败：%v\n先运行 cqooc-cli init\n", err)
		os.Exit(1)
	}
	var cfg Config
	if err := json.Unmarshal(jsonc.Strip(raw), &cfg); err != nil {
		fatal(err)
	}
	if len(cfg.Accounts) == 0 {
		fatal(fmt.Errorf("配置里没有 accounts"))
	}
	return cfg
}

func mustArg(args []string, what string) string {
	if len(args) == 0 {
		fatal(fmt.Errorf("缺少参数 %s", what))
	}
	return args[0]
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func fatal(err error) {
	var apiErr *api.APIError
	if errors.As(err, &apiErr) && apiErr.Code == 401 {
		fmt.Fprintln(os.Stderr, "错误：登录状态已失效，请先执行：cqooc-cli.exe login")
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "错误：", err)
	os.Exit(1)
}

func usage() {
	fmt.Print(`cqooc-cli -- 重庆智慧教育平台课程工具

  init                       生成配置模板 cqooc.json
  login                      登录并缓存 token
  courses                    列出课程
  tree <KCID>                查看章节树
  progress <KCID>            查看课时进度（JD 百分比）
  forum <KCID>               查看讨论话题与回复状态

  run [flags] <KCID>         按配置执行：刷课 + 回帖（参数顺序不敏感）
      --video 0|1|2          0 不刷 / 1 普通（真实时长）/ 2 暴力（秒刷）
      --reply 0|1            0 不回 / 1 AI 自动回帖
      --max N                本次最多处理 N 个课件
      --kjid ID              只处理指定课件
      --dry                  回帖只打印不发送

  replyall [flags] <KCID>    只回帖（参数顺序不敏感）
      --dry                  只打印不发送
      --min 30 --max 90      两条回复的间隔区间（秒）

配置：cqooc.json（或环境变量 CQOOC_CONFIG）
`)
}
