// Package runner 负责按不同模式推进课程学习进度。
//
// 三个取值与配置里的 videoModel 一一对应：
//
//	ModeOff(0)    —— 不刷，直接返回
//	ModeNormal(1) —— 老老实实看：每 Step 秒上报一次，进度与真实播放一致
//	ModeFast(2)   —— 暴力模式：一次性上报到服务端下发的 ZSC 终点再 finish
//
// 回帖不在本包，见 main.go 的 doReplies。
package runner

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"time"

	api "cqooc-cli/internal/api/cqooc"
)

// Mode 是刷课模式。
type Mode int

const (
	// ModeOff 表示不刷。
	ModeOff Mode = 0
	// ModeNormal 按真实时长推进。
	ModeNormal Mode = 1
	// ModeFast 一次性推进到终点。
	ModeFast Mode = 2
	// ModeParallel 多任务点：同时处理 N 个课件，节奏按普通模式
	ModeParallel Mode = 3
)

// Phase 标记事件类型。
type Phase string

const (
	PhaseStart Phase = "start" // 课程开始，Total = 待处理节点数
	PhaseSkip  Phase = "skip"  // 跳过已完成
	PhaseTick  Phase = "tick"  // 一次进度上报
	PhaseDone  Phase = "done"  // 该节点完成
	PhaseFail  Phase = "fail"  // 该节点失败
)

// Event 是一次节点级事件，供调用方写日志。
type Event struct {
	Phase    Phase
	Course   string
	Chapter  string
	Section  string
	Lesson   string
	Kind     string
	Total    int     // 该节点总时长（秒）
	Position int     // 当前进度（秒）
	Percent  float64 // 完成百分比
	Message  string  // skip/fail 时的说明
}

// Options 控制单门课的执行细节。
type Options struct {
	Mode      Mode
	Step      int           // 普通模式每次推进的秒数，默认 5
	Speed     float64       // 普通模式倍速，默认 1.0
	Jitter    float64       // 上报间隔抖动比例，0.15 表示 ±15%
	Delay     time.Duration // 两个节点之间的间隔
	Heartbeat bool          // 是否发送在线心跳
	Redo      bool          // 是否重刷已完成节点
	MaxNodes  int           // 最多处理多少个节点，0 表示不限
	OnlyKJID  string        // 非空时只处理这个课件
	Parallel  int           // 并发数，1 = 串行
	Lessons   []api.Lesson  // 非空时直接用，避免重复拉章节树
	OnEvent   func(Event)   // 事件回调，可为空
}

// Stats 汇总一次执行结果。
type Stats struct {
	Total   int
	Done    int
	Skipped int
	Failed  int
	Seconds int
}

func (o *Options) emit(ev Event) {
	if o.OnEvent != nil {
		o.OnEvent(ev)
	}
}

func (o *Options) normalize() {
	if o.Step <= 0 {
		o.Step = 5
	}
	if o.Speed <= 0 {
		o.Speed = 1.0
	}
	if o.Jitter < 0 {
		o.Jitter = 0
	}
	if o.Jitter > 0.9 {
		o.Jitter = 0.9
	}
	if o.Delay < 0 {
		o.Delay = 0
	}
}

// nextInterval 计算下一次上报前的等待时间。
//
// 真实播放器的上报由 timeupdate 事件驱动，间隔本就有抖动；固定周期反而
// 是明显的机器特征。这里在基准间隔上叠加 ±Jitter 的随机扰动，并以小概率
// 模拟一次缓冲卡顿。
func (o *Options) nextInterval() time.Duration {
	base := float64(o.Step) / o.Speed * float64(time.Second)
	d := base
	if o.Jitter > 0 {
		d = base * (1 + (rand.Float64()*2-1)*o.Jitter)
	}
	if rand.Float64() < 0.03 {
		d += base * float64(1+rand.Float64()*2)
	}
	if d < float64(100*time.Millisecond) {
		d = float64(100 * time.Millisecond)
	}
	return time.Duration(d)
}

// RunCourse 处理单门课程的全部可刷节点。
//
// Options.Parallel > 1 时启用多任务点模式：同时推进 N 个课件。
// 每条请求仍按 Step 秒节流，并发只是把「等待」重叠起来。
func RunCourse(ctx context.Context, c *api.Client, courseName, kcid string, opts Options) (Stats, error) {
	opts.normalize()
	var st Stats

	if opts.Mode == ModeOff {
		return st, fmt.Errorf("videoModel=0，已跳过该课程")
	}
	// 多任务点也走普通节奏
	if opts.Mode == ModeParallel && opts.Parallel < 2 {
		opts.Parallel = 4
	}
	if opts.Parallel < 1 {
		opts.Parallel = 1
	}

	lessons := opts.Lessons
	if lessons == nil {
		var err error
		lessons, err = c.FlattenLessons(ctx, kcid)
		if err != nil {
			return st, err
		}
	}

	known := map[string]int{}
	if list, err := c.Progresses(ctx, kcid, ""); err == nil {
		for _, p := range list {
			known[p.KJID] = int(p.JD)
		}
	}

	var targets []api.Lesson
	for _, l := range lessons {
		switch l.MediaType {
		case "video", "doc", "audio":
		default:
			continue
		}
		if l.Duration() < 10 {
			continue
		}
		if opts.OnlyKJID != "" && l.KJID != opts.OnlyKJID {
			continue
		}
		if !opts.Redo && known[l.KJID] >= 95 {
			ev := Event{
				Phase: PhaseSkip, Course: courseName,
				Chapter: l.ChapterName, Lesson: l.Name, Kind: l.MediaType,
				Percent: float64(known[l.KJID]),
				Message: fmt.Sprintf("跳过（已完成 JD=%d）", known[l.KJID]),
			}
			opts.emit(ev)
			st.Skipped++
			continue
		}
		targets = append(targets, l)
	}

	// 本次要处理的数量（已跳过的不占配额）
	queue := targets
	if opts.MaxNodes > 0 && len(queue) > opts.MaxNodes {
		queue = queue[:opts.MaxNodes]
	}
	st.Total = len(queue)
	opts.emit(Event{Phase: PhaseStart, Course: courseName, Total: len(queue)})

	// jobExec 执行单个课件，返回耗时秒数
	type result struct {
		idx  int
		secs int
		err  error
		kind string
		base Event
	}

	sem := make(chan struct{}, opts.Parallel)
	results := make(chan result, len(queue))
	var wg sync.WaitGroup

	for i, l := range queue {
		if err := ctx.Err(); err != nil {
			break
		}
		wg.Add(1)
		go func(idx int, ls api.Lesson) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			base := Event{
				Course: courseName, Chapter: ls.ChapterName,
				Section: ls.SectionName, Lesson: ls.Name, Kind: ls.MediaType,
			}
			secs, err := runNode(ctx, c, kcid, ls, opts, known[ls.KJID], base)
			results <- result{idx: idx, secs: secs, err: err, kind: ls.MediaType, base: base}
		}(i, l)
	}

	go func() { wg.Wait(); close(results) }()

	for r := range results {
		if r.err != nil {
			st.Failed++
			ev := r.base
			ev.Phase = PhaseFail
			ev.Message = r.err.Error()
			opts.emit(ev)
		} else {
			st.Done++
			st.Seconds += r.secs
		}
		// 串行模式下节点之间停顿；并发模式由各协程自己节流，这里不再等
		if opts.Parallel <= 1 && opts.Delay > 0 && st.Done+st.Failed < len(queue) {
			select {
			case <-ctx.Done():
				return st, ctx.Err()
			case <-time.After(opts.Delay):
			}
		}
	}
	return st, nil
}

func runNode(ctx context.Context, c *api.Client, kcid string, l api.Lesson, opts Options,
	donePct int, base Event) (int, error) {

	start, err := c.Start(ctx, kcid, l.KJID)
	if err != nil {
		return 0, fmt.Errorf("start: %w", err)
	}
	totalSec := int(start.ZSC)
	if totalSec <= 0 {
		totalSec = l.Duration()
	}
	if totalSec <= 0 {
		return 0, fmt.Errorf("时长为 0")
	}

	if opts.Mode == ModeFast {
		if err := c.Record(ctx, kcid, l.KJID, totalSec); err != nil {
			return 0, fmt.Errorf("record: %w", err)
		}
	} else {
		// 起点用已完成百分比反算，不能用 start 返回的 BC（恒为 ZSC-1）
		pos := totalSec * donePct / 100
		if pos >= totalSec {
			pos = totalSec - opts.Step
		}
		lastHB := time.Now()
		for pos < totalSec {
			pos += opts.Step
			if pos > totalSec {
				pos = totalSec
			}
			if err := c.Record(ctx, kcid, l.KJID, pos); err != nil {
				return 0, fmt.Errorf("record(%d): %w", pos, err)
			}
			// 最后一次不再报 tick，交给 PhaseDone；也不再等待
			if pos >= totalSec {
				break
			}
			// 文档类不打逐次日志，只在完成时报一次
			if l.MediaType != "doc" {
				ev := base
				ev.Phase = PhaseTick
				ev.Total = totalSec
				ev.Position = pos
				ev.Percent = float64(pos) / float64(totalSec) * 100
				opts.emit(ev)
			}

			if opts.Heartbeat && time.Since(lastHB) >= 25*time.Second {
				_ = c.Heartbeat(ctx, api.OnlineStat{
					CourseID: kcid, Kind: "COR", IsJS: 2, IsSP: 2, IsBX: 2,
				})
				lastHB = time.Now()
			}
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(opts.nextInterval()):
			}
		}
	}

	if err := c.Finish(ctx, kcid, l.KJID); err != nil {
		return 0, fmt.Errorf("finish: %w", err)
	}

	ev := base
	ev.Phase = PhaseDone
	ev.Total = totalSec
	ev.Position = totalSec
	ev.Percent = 100
	opts.emit(ev)
	return totalSec, nil
}
