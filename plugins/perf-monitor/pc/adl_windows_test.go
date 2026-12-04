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
