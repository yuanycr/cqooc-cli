package runner

import (
	"testing"
	"time"
)

// 有抖动时：间隔应各不相同，且落在合理区间内。
func TestNextIntervalJitter(t *testing.T) {
	o := Options{Step: 5, Speed: 1, Jitter: 0.15}
	o.normalize()

	seen := map[int64]struct{}{}
	for i := 0; i < 300; i++ {
		d := o.nextInterval()
		if d < 4*time.Second || d > 22*time.Second {
			t.Fatalf("间隔越界: %v", d)
		}
		seen[d.Milliseconds()] = struct{}{}
	}
	if len(seen) < 100 {
		t.Fatalf("抖动不足，300 次只出现 %d 种间隔", len(seen))
	}
}

// 关闭抖动时：间隔应恒等于 Step / Speed。
func TestNextIntervalNoJitter(t *testing.T) {
	o := Options{Step: 5, Speed: 1, Jitter: 0}
	o.normalize()

	// 有 3% 概率模拟卡顿，这里只检查绝大多数情况
	normal := 0
	for i := 0; i < 300; i++ {
		if o.nextInterval() == 5*time.Second {
			normal++
		}
	}
	if normal < 250 {
		t.Fatalf("无抖动时间隔不稳定，命中 %d/300", normal)
	}
}

// 倍速生效：2 倍速时基准间隔约为 2.5 秒。
func TestNextIntervalSpeed(t *testing.T) {
	o := Options{Step: 5, Speed: 2, Jitter: 0}
	o.normalize()

	normal := 0
	for i := 0; i < 300; i++ {
		if o.nextInterval() == 2500*time.Millisecond {
			normal++
		}
	}
	if normal < 250 {
		t.Fatalf("倍速未生效，命中 %d/300", normal)
	}
}

// Step 越小，单次等待越短。
func TestNextIntervalStep(t *testing.T) {
	o := Options{Step: 1, Speed: 1, Jitter: 0}
	o.normalize()

	normal := 0
	for i := 0; i < 300; i++ {
		if o.nextInterval() == time.Second {
			normal++
		}
	}
	if normal < 250 {
		t.Fatalf("步长未生效，命中 %d/300", normal)
	}
}
