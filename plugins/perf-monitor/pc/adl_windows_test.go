//go:build windows

package pc

import "testing"

func TestCalcFrameStats_TrueOnePercentLow(t *testing.T) {
	// 400 frames across 4 buckets (4s window, 100 frames each):
	// 396 frames @ 10,000us (100 FPS), 3 frames @ 20,000us (50 FPS), 1 spike @ 100,000us (10 FPS).
	// Slowest 1% = 4 frames -> sum = 3*20000 + 100000 = 160000us -> 1% Low = round(4e6 / 160000) = 25 FPS
	// (distinct from minimum single frame 10 FPS).
	// Total duration = 396*10000 + 60000 + 100000 = 4,120,000us -> Avg = round(400e6 / 4120000) = 97 FPS.
	buckets := make([]frameBucket, 4)
	for i := range buckets {
		durs := make([]uint32, 100)
		for j := range durs {
			durs[j] = 10_000
		}
		if i == 0 {
			durs[0] = 20_000
			durs[1] = 20_000
			durs[2] = 20_000
			durs[3] = 100_000
		}
		var sum uint64
		for _, d := range durs {
			sum += uint64(d)
		}
		buckets[i] = frameBucket{
			durationsUS: durs,
			fpsAvg:      float64(len(durs)) * 1e6 / float64(sum),
		}
	}

	var sortBuf []uint32
	avg, low1, maxVal := calcFrameStats(buckets, &sortBuf)

	if avg != 97 {
		t.Fatalf("expected avg=97, got %v", avg)
	}
	if low1 != 25 {
		t.Fatalf("expected true 1%% low=25, got %v", low1)
	}
	if maxVal != 100 {
		t.Fatalf("expected max=100, got %v", maxVal)
	}
}

func TestCalcFrameStats_FallbackNoDurations(t *testing.T) {
	buckets := []frameBucket{
		{fpsAvg: 95},
		{fpsAvg: 110},
		{fpsAvg: 115},
		{fpsAvg: 120},
	}
	avg, low1, maxVal := calcFrameStats(buckets, nil)
	if avg != 110 {
		t.Fatalf("expected avg=110, got %v", avg)
	}
	if low1 != 95 {
		t.Fatalf("expected fallback low1=95, got %v", low1)
	}
	if maxVal != 120 {
		t.Fatalf("expected max=120, got %v", maxVal)
	}
}

func TestAppendFPSBucket_BoundedWindow(t *testing.T) {
	c := &adlCollector{}
	for i := 1; i <= 10; i++ {
		c.appendFPSBucket(frameBucket{fpsAvg: float64(i)})
	}
	if len(c.fpsBuckets) != fpsWindowSec {
		t.Fatalf("expected %d buckets, got %d", fpsWindowSec, len(c.fpsBuckets))
	}
	if c.fpsBuckets[0].fpsAvg != 7 || c.fpsBuckets[fpsWindowSec-1].fpsAvg != 10 {
		t.Fatalf("unexpected window bounds: first=%v last=%v", c.fpsBuckets[0].fpsAvg, c.fpsBuckets[fpsWindowSec-1].fpsAvg)
	}
}

func TestFPSSession_PercentilesAndHistogram(t *testing.T) {
	var s fpsSession
	var sortBuf []uint32
	// 10 ticks of 100 frames each = 1000 frames:
	// 990 frames @ 10,000us (100 FPS / 10ms)
	// 9 frames @ 25,000us (40 FPS / 25ms)
	// 1 frame @ 100,000us (10 FPS / 100ms, stutter + >16.7ms)
	for sec := 0; sec < 10; sec++ {
		durs := make([]uint32, 100)
		for i := range durs {
			durs[i] = 10_000
		}
		if sec == 0 {
			for i := 0; i < 9; i++ {
				durs[i] = 25_000
			}
			durs[9] = 100_000
		}
		var sum uint64
		for _, d := range durs {
			sum += uint64(d)
		}
		tickFPS := float64(len(durs)) * 1e6 / float64(sum)
		s.recordTick(int64(sec+1)*1000, tickFPS, durs, &sortBuf, "game.exe")
	}

	d := s.buildDetail(true, 100, gpuSnapshot{Available: true, Name: "RX 5700 XT", ClockMHz: 1900, PowerW: 180})
	if !d.HasData || d.TotalFrames != 1000 || d.DurationSec != 10 || d.AppName != "game.exe" {
		t.Fatalf("unexpected session metadata: %+v", d)
	}
	if d.AvgFPS < 96 || d.AvgFPS > 100 {
		t.Fatalf("expected AvgFPS ~98, got %v", d.AvgFPS)
	}
	// Slowest 1% (10 frames): 9x25ms + 1x100ms = 325ms -> ~31 FPS.
	if d.Low1FPS < 28 || d.Low1FPS > 34 {
		t.Fatalf("expected Low1FPS ~31, got %v", d.Low1FPS)
	}
	// Slowest 0.1% (1 frame): 1x100ms -> ~10 FPS.
	if d.Low01FPS < 9 || d.Low01FPS > 11 {
		t.Fatalf("expected Low01FPS ~10, got %v", d.Low01FPS)
	}
	if d.StutterCount < 1 {
		t.Fatalf("expected at least 1 stutter, got %d", d.StutterCount)
	}
	if d.FTMaxMs != 100 {
		t.Fatalf("expected FTMaxMs=100, got %v", d.FTMaxMs)
	}
	if len(d.History) != 10 {
		t.Fatalf("expected 10 history points, got %d", len(d.History))
	}
	if len(d.Distribution) != 7 {
		t.Fatalf("expected 7 distribution buckets, got %d", len(d.Distribution))
	}
	var distTotal uint64
	for _, b := range d.Distribution {
		distTotal += b.Count
	}
	if distTotal != 1000 {
		t.Fatalf("distribution counts should sum to 1000, got %d", distTotal)
	}
}

func TestFPSSession_HistoryCapAndIdleReset(t *testing.T) {
	var s fpsSession
	var sortBuf []uint32
	durs := []uint32{10_000, 10_000}
	for i := 0; i < fpsHistoryCap+20; i++ {
		s.recordTick(int64(i+1)*1000, 100, durs, &sortBuf, "game.exe")
	}
	if len(s.history) != fpsHistoryCap {
		t.Fatalf("expected capped history %d, got %d", fpsHistoryCap, len(s.history))
	}
	for i := 0; i < fpsSessionIdleResetSec; i++ {
		s.recordIdle()
	}
	s.recordTick(999_000, 120, []uint32{8_333}, &sortBuf, "other.exe")
	if s.totalFrames != 1 || s.appName != "other.exe" || len(s.history) != 1 {
		t.Fatalf("expected session auto-reset after idle, got frames=%d app=%q hist=%d", s.totalFrames, s.appName, len(s.history))
	}
}
