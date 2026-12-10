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
}

func TestFPSSession_RingBufferEvictionAndIdleReset(t *testing.T) {
	var s fpsSession
	var sortBuf []uint32

	// First 5 ticks: slow 25 FPS (40ms) with a 100ms stutter spike.
	slowDurs := []uint32{40_000, 100_000}
	for i := 0; i < 5; i++ {
		s.recordTick(int64(i+1)*1000, 25, slowDurs, &sortBuf, "game.exe")
	}

	// Next 600 ticks (full 10m window): steady 100 FPS (10ms), which must evict all 5 slow ticks.
	fastDurs := []uint32{10_000, 10_000}
	for i := 0; i < fpsSessionWindowSec; i++ {
		s.recordTick(int64(i+6)*1000, 100, fastDurs, &sortBuf, "game.exe")
	}

	d := s.buildDetail(true, 100, gpuSnapshot{Available: true})
	if d.DurationSec != fpsSessionWindowSec {
		t.Fatalf("expected rolling duration %d, got %d", fpsSessionWindowSec, d.DurationSec)
	}
	if d.TotalFrames != uint64(fpsSessionWindowSec*len(fastDurs)) {
		t.Fatalf("expected %d frames after eviction, got %d", fpsSessionWindowSec*len(fastDurs), d.TotalFrames)
	}
	if d.StutterCount != 0 {
		t.Fatalf("expected old stutters evicted (0), got %d", d.StutterCount)
	}
	if d.MinFPS != 100 || d.MaxFPS != 100 || d.AvgFPS != 100 {
		t.Fatalf("expected evicted window to be steady 100 FPS, got min=%v avg=%v max=%v", d.MinFPS, d.AvgFPS, d.MaxFPS)
	}
	if d.FTMaxMs != 10 {
		t.Fatalf("expected old 100ms spike evicted (FTMaxMs=10), got %v", d.FTMaxMs)
	}
	if d.StartedAt != 6*1000 {
		t.Fatalf("expected StartedAt=6000 (oldest slot in ring), got %d", d.StartedAt)
	}
	if len(d.History) != fpsChartMaxPoints {
		t.Fatalf("expected downsampled history %d, got %d", fpsChartMaxPoints, len(d.History))
	}

	for i := 0; i < fpsSessionIdleResetSec; i++ {
		s.recordIdle()
	}
	s.recordTick(999_000, 120, []uint32{8_333}, &sortBuf, "other.exe")
	d2 := s.buildDetail(true, 120, gpuSnapshot{Available: true})
	if d2.TotalFrames != 1 || d2.AppName != "other.exe" || len(d2.History) != 1 || d2.DurationSec != 1 {
		t.Fatalf("expected session auto-reset after idle, got %+v", d2)
	}
}
