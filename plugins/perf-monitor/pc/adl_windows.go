//go:build windows

package pc

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// AMD ADL2 PMLog sensor IDs (from AMD ADL SDK adl_defines.h)
const (
	pmLogClkGfxClk        = 1
	pmLogTemperatureEdge  = 8
	pmLogTemperatureHot   = 9
	pmLogInfoActivityGfx  = 19
	pmLogGfxPower         = 23
)

type adlAdapterInfo struct {
	Size          int32
	AdapterIndex  int32
	UDID          [256]byte
	BusNumber     int32
	DeviceNumber  int32
	FunctionNum   int32
	VendorID      int32
	AdapterName   [256]byte
	DisplayName   [256]byte
	Present       int32
	Exist         int32
	DriverPath    [256]byte
	DriverPathExt [256]byte
	PNPString     [256]byte
	OSDisplayIdx  int32
}

type adlMemoryInfo struct {
	MemorySize      int64
	MemoryType      [256]byte
	MemoryBandwidth int64
}

type adlSingleSensorData struct {
	Supported int32
	Value     int32
}

type adlPMLogDataOutput struct {
	Size    int32
	Sensors [256]adlSingleSensorData
}

// gpuSnapshot holds metrics read from atiadlxx.dll.
type gpuSnapshot struct {
	Available   bool
	Name        string
	UsagePct    float64
	TempC       float64
	HotspotC    float64
	ClockMHz    float64
	PowerW      float64
	VRAMUsedGB  float64
	VRAMTotalGB float64
	FPSAvg      float64
	FPSLow1     float64
	FPSMax      float64
	FPSActive   bool
}

const (
	// Keep at most 4 one-second buckets (~4s rolling window for Avg / 1% Low / Max).
	fpsWindowSec = 4
	// Keep a 10-minute (600s) ring buffer for FPS detail statistics.
	fpsSessionWindowSec = 600
	// Downsample detail trend charts to at most 120 points to keep JSON compact.
	fpsChartMaxPoints = 120
	// Auto-start a fresh FPS session if a new 3D app begins after >= 30s idle.
	fpsSessionIdleResetSec = 30
	// Cap per-tick frame duration reads to bound memory (2048 FPS upper bound).
	maxFramesPerTick = 2048
	// Sanity bounds for a single frame duration in microseconds (0.1ms .. 5s).
	minFrameDurUS = 100
	maxFrameDurUS = 5_000_000
	// Require 2 consecutive idle ticks before clearing live FPS active indicator.
	fpsIdleClearTicks = 2
	// Fixed-size piecewise histogram for O(1)-memory rolling percentiles.
	fpsHistBins = 256
)

type frameBucket struct {
	durationsUS []uint32
	fpsAvg      float64
}

// FPSHistoryPoint is a compact 1-second summary point for the detail trend charts.
type FPSHistoryPoint struct {
	TS      int64   `json:"ts"`
	FPSAvg  float64 `json:"fpsAvg"`
	FPSLow1 float64 `json:"fpsLow1"`
	FTAvgMs float64 `json:"ftAvgMs"`
	FTP99Ms float64 `json:"ftP99Ms"`
}

// FPSDetailSnapshot is returned on-demand by the fps_stats action.
type FPSDetailSnapshot struct {
	Active       bool              `json:"active"`
	HasData      bool              `json:"hasData"`
	AppName      string            `json:"appName,omitempty"`
	StartedAt    int64             `json:"startedAt,omitempty"`
	DurationSec  int64             `json:"durationSec"`
	TotalFrames  uint64            `json:"totalFrames"`
	CurrentFPS   float64           `json:"currentFps"`
	AvgFPS       float64           `json:"avgFps"`
	Low1FPS      float64           `json:"low1Fps"`
	Low01FPS     float64           `json:"low01Fps"`
	MinFPS       float64           `json:"minFps"`
	MaxFPS       float64           `json:"maxFps"`
	FTAvgMs      float64           `json:"ftAvgMs"`
	FTP95Ms      float64           `json:"ftP95Ms"`
	FTP99Ms      float64           `json:"ftP99Ms"`
	FTMaxMs      float64           `json:"ftMaxMs"`
	StutterCount uint64            `json:"stutterCount"`
	Slow60Pct    float64           `json:"slow60Pct"`
	History      []FPSHistoryPoint `json:"history"`
	GPUAvailable bool              `json:"gpuAvailable"`
	GPUName      string            `json:"gpuName,omitempty"`
	GPUUsagePct  float64           `json:"gpuUsagePct"`
	GPUTempC     float64           `json:"gpuTempC"`
	GPUHotspotC  float64           `json:"gpuHotspotC,omitempty"`
	GPUClockMHz  float64           `json:"gpuClockMhz,omitempty"`
	GPUPowerW    float64           `json:"gpuPowerW,omitempty"`
	VRAMUsedGB   float64           `json:"vramUsedGb"`
	VRAMTotalGB  float64           `json:"vramTotalGb"`
	UpdatedAt    int64             `json:"updatedAt"`
}

// fpsRingSlot holds one 1-second slice inside the 10-minute rolling ring buffer.
type fpsRingSlot struct {
	point        FPSHistoryPoint
	tickFPS      float64
	frames       uint32
	durUS        uint64
	maxDurUS     uint32
	stutterCount uint32
	slow60Count  uint32
	fallback     bool
	hist         [fpsHistBins]uint16
}

// fpsSession maintains a bounded 10-minute (600s) ring buffer of frame timing statistics.
type fpsSession struct {
	idleSec int64
	appName string

	ring  [fpsSessionWindowSec]fpsRingSlot
	head  int // next write index [0..fpsSessionWindowSec-1]
	count int // valid slots currently in ring [0..fpsSessionWindowSec]

	// Running aggregates over the active slots in ring.
	totalFrames    uint64
	totalDurUS     uint64
	stutterCount   uint64
	slow60Count    uint64
	hist           [fpsHistBins]uint64
	fallbackSec    uint64
	fallbackFPSSum float64
}

func (s *fpsSession) reset() {
	*s = fpsSession{}
}

// fpsHistBinIndex maps a frame duration in microseconds to a fixed bin [0..255]:
//   - [0..99]:   0..20ms   in 0.2ms (200us) steps
//   - [100..179]: 20..60ms in 0.5ms (500us) steps
//   - [180..239]: 60..180ms in 2.0ms (2000us) steps
//   - [240..254]: 180..480ms in 20.0ms (20000us) steps
//   - [255]:      >= 480ms
func fpsHistBinIndex(durUS uint32) int {
	switch {
	case durUS < 20_000:
		return int(durUS / 200)
	case durUS < 60_000:
		return 100 + int((durUS-20_000)/500)
	case durUS < 180_000:
		return 180 + int((durUS-60_000)/2_000)
	case durUS < 480_000:
		return 240 + int((durUS-180_000)/20_000)
	default:
		return fpsHistBins - 1
	}
}

// fpsHistBinMidUS returns the representative midpoint duration (in microseconds) for a bin.
func fpsHistBinMidUS(idx int) float64 {
	switch {
	case idx < 100:
		return float64(idx)*200.0 + 100.0
	case idx < 180:
		return 20_000.0 + float64(idx-100)*500.0 + 250.0
	case idx < 240:
		return 60_000.0 + float64(idx-180)*2_000.0 + 1_000.0
	case idx < fpsHistBins-1:
		return 180_000.0 + float64(idx-240)*20_000.0 + 10_000.0
	default:
		return 500_000.0
	}
}

func (s *fpsSession) recordIdle() {
	if s.count > 0 {
		s.idleSec++
	}
}

func (s *fpsSession) subtractSlot(old *fpsRingSlot) {
	s.totalFrames -= uint64(old.frames)
	s.totalDurUS -= old.durUS
	s.stutterCount -= uint64(old.stutterCount)
	s.slow60Count -= uint64(old.slow60Count)
	if old.fallback {
		s.fallbackSec--
		s.fallbackFPSSum -= old.tickFPS
		if s.fallbackSec == 0 || s.fallbackFPSSum < 0 {
			s.fallbackFPSSum = 0
		}
	}
	if old.frames > 0 {
		for i := 0; i < fpsHistBins; i++ {
			if c := old.hist[i]; c > 0 {
				s.hist[i] -= uint64(c)
			}
		}
	}
}

func (s *fpsSession) addSlot(cur *fpsRingSlot) {
	s.totalFrames += uint64(cur.frames)
	s.totalDurUS += cur.durUS
	s.stutterCount += uint64(cur.stutterCount)
	s.slow60Count += uint64(cur.slow60Count)
	if cur.fallback {
		s.fallbackSec++
		s.fallbackFPSSum += cur.tickFPS
	}
	if cur.frames > 0 {
		for i := 0; i < fpsHistBins; i++ {
			if c := cur.hist[i]; c > 0 {
				s.hist[i] += uint64(c)
			}
		}
	}
}

func (s *fpsSession) recordTick(nowMs int64, tickFPS float64, durs []uint32, sortBuf *[]uint32, appName string) {
	if s.count == 0 || s.idleSec >= fpsSessionIdleResetSec {
		s.reset()
	}
	s.idleSec = 0
	if appName != "" {
		s.appName = appName
	}

	slot := fpsRingSlot{
		tickFPS: tickFPS,
		point: FPSHistoryPoint{
			TS:     nowMs,
			FPSAvg: math.Round(tickFPS*10) / 10,
		},
	}

	if len(durs) > 0 {
		var tickSumUS uint64
		for _, d := range durs {
			tickSumUS += uint64(d)
		}
		tickAvgUS := float64(tickSumUS) / float64(len(durs))
		refAvgUS := tickAvgUS
		if s.totalFrames > 0 {
			refAvgUS = float64(s.totalDurUS) / float64(s.totalFrames)
		}
		stutterThreshUS := math.Max(25_000.0, refAvgUS*2.0)

		for _, d := range durs {
			slot.frames++
			slot.durUS += uint64(d)
			if d > slot.maxDurUS {
				slot.maxDurUS = d
			}
			if float64(d) > stutterThreshUS || d >= 50_000 {
				slot.stutterCount++
			}
			if d > 16_667 {
				slot.slow60Count++
			}
			slot.hist[fpsHistBinIndex(d)]++
		}

		// Per-second 1% Low and P99 frame time for the rolling trend chart.
		var buf []uint32
		if sortBuf != nil {
			buf = (*sortBuf)[:0]
		}
		if cap(buf) < len(durs) {
			buf = make([]uint32, 0, len(durs))
		}
		buf = append(buf, durs...)
		slices.Sort(buf)

		slowCount := int(math.Ceil(float64(len(buf)) * 0.01))
		if slowCount < 1 {
			slowCount = 1
		}
		var slowSum uint64
		for _, d := range buf[len(buf)-slowCount:] {
			slowSum += uint64(d)
		}
		if slowSum > 0 {
			slot.point.FPSLow1 = math.Round((float64(slowCount)*1e6/float64(slowSum))*10) / 10
		}
		p99Idx := int(math.Ceil(float64(len(buf))*0.99)) - 1
		if p99Idx < 0 {
			p99Idx = 0
		} else if p99Idx >= len(buf) {
			p99Idx = len(buf) - 1
		}
		slot.point.FTAvgMs = math.Round((tickAvgUS/1000.0)*10) / 10
		slot.point.FTP99Ms = math.Round((float64(buf[p99Idx])/1000.0)*10) / 10
		if sortBuf != nil {
			*sortBuf = buf
		}
	} else if tickFPS > 0 {
		slot.fallback = true
		slot.point.FPSLow1 = slot.point.FPSAvg
		slot.point.FTAvgMs = math.Round((1000.0/tickFPS)*10) / 10
		slot.point.FTP99Ms = slot.point.FTAvgMs
	}

	if s.count == fpsSessionWindowSec {
		s.subtractSlot(&s.ring[s.head])
	} else {
		s.count++
	}
	s.ring[s.head] = slot
	s.addSlot(&s.ring[s.head])
	s.head = (s.head + 1) % fpsSessionWindowSec
}

func (s *fpsSession) histPercentileMs(pct float64, maxDurUS uint32) float64 {
	if s.totalFrames == 0 {
		return 0
	}
	target := uint64(math.Ceil(float64(s.totalFrames) * pct))
	if target < 1 {
		target = 1
	}
	var acc uint64
	for i := 0; i < fpsHistBins; i++ {
		acc += s.hist[i]
		if acc >= target {
			return math.Round((fpsHistBinMidUS(i)/1000.0)*10) / 10
		}
	}
	return math.Round((float64(maxDurUS)/1000.0)*10) / 10
}

// histSlowTailFPS computes the average FPS of the slowest `frac` (e.g. 0.01 or 0.001) of frames.
func (s *fpsSession) histSlowTailFPS(frac float64) float64 {
	if s.totalFrames == 0 {
		return 0
	}
	need := uint64(math.Ceil(float64(s.totalFrames) * frac))
	if need < 1 {
		need = 1
	}
	var taken uint64
	var durSumUS float64
	for i := fpsHistBins - 1; i >= 0 && taken < need; i-- {
		c := s.hist[i]
		if c == 0 {
			continue
		}
		take := c
		if taken+take > need {
			take = need - taken
		}
		durSumUS += float64(take) * fpsHistBinMidUS(i)
		taken += take
	}
	if taken == 0 || durSumUS <= 0 {
		return 0
	}
	return math.Round(float64(taken) * 1e6 / durSumUS)
}

func (s *fpsSession) buildHistory(start int) []FPSHistoryPoint {
	if s.count == 0 {
		return nil
	}
	if s.count <= fpsChartMaxPoints {
		out := make([]FPSHistoryPoint, s.count)
		for i := 0; i < s.count; i++ {
			out[i] = s.ring[(start+i)%fpsSessionWindowSec].point
		}
		return out
	}

	out := make([]FPSHistoryPoint, fpsChartMaxPoints)
	for b := 0; b < fpsChartMaxPoints; b++ {
		lo := b * s.count / fpsChartMaxPoints
		hi := (b + 1) * s.count / fpsChartMaxPoints
		if hi <= lo {
			hi = lo + 1
		}
		var fpsSum, ftSum float64
		var minLow1, maxP99 float64
		var lastTS int64
		for i := lo; i < hi; i++ {
			p := s.ring[(start+i)%fpsSessionWindowSec].point
			fpsSum += p.FPSAvg
			ftSum += p.FTAvgMs
			if i == lo || (p.FPSLow1 > 0 && (minLow1 == 0 || p.FPSLow1 < minLow1)) {
				minLow1 = p.FPSLow1
			}
			if p.FTP99Ms > maxP99 {
				maxP99 = p.FTP99Ms
			}
			lastTS = p.TS
		}
		n := float64(hi - lo)
		out[b] = FPSHistoryPoint{
			TS:      lastTS,
			FPSAvg:  math.Round((fpsSum/n)*10) / 10,
			FPSLow1: math.Round(minLow1*10) / 10,
			FTAvgMs: math.Round((ftSum/n)*10) / 10,
			FTP99Ms: math.Round(maxP99*10) / 10,
		}
	}
	return out
}

func (s *fpsSession) buildDetail(active bool, curFPS float64, lastGPU gpuSnapshot) FPSDetailSnapshot {
	start := (s.head - s.count + fpsSessionWindowSec) % fpsSessionWindowSec
	var startedAt int64
	var minSecFPS, maxSecFPS float64
	var maxDurUS uint32
	if s.count > 0 {
		startedAt = s.ring[start].point.TS
		for i := 0; i < s.count; i++ {
			sl := &s.ring[(start+i)%fpsSessionWindowSec]
			if sl.tickFPS > 0 {
				if minSecFPS == 0 || sl.tickFPS < minSecFPS {
					minSecFPS = sl.tickFPS
				}
				if sl.tickFPS > maxSecFPS {
					maxSecFPS = sl.tickFPS
				}
			}
			if sl.maxDurUS > maxDurUS {
				maxDurUS = sl.maxDurUS
			}
		}
	}

	hasData := s.totalFrames > 0 || s.fallbackSec > 0
	out := FPSDetailSnapshot{
		Active:       active,
		HasData:      hasData,
		AppName:      s.appName,
		StartedAt:    startedAt,
		DurationSec:  int64(s.count),
		TotalFrames:  s.totalFrames,
		CurrentFPS:   math.Round(curFPS),
		MinFPS:       math.Round(minSecFPS),
		MaxFPS:       math.Round(maxSecFPS),
		StutterCount: s.stutterCount,
		History:      s.buildHistory(start),
		GPUAvailable: lastGPU.Available,
		GPUName:      lastGPU.Name,
		GPUUsagePct:  lastGPU.UsagePct,
		GPUTempC:     lastGPU.TempC,
		GPUHotspotC:  lastGPU.HotspotC,
		GPUClockMHz:  lastGPU.ClockMHz,
		GPUPowerW:    lastGPU.PowerW,
		VRAMUsedGB:   lastGPU.VRAMUsedGB,
		VRAMTotalGB:  lastGPU.VRAMTotalGB,
		UpdatedAt:    time.Now().UnixMilli(),
	}

	if s.totalFrames > 0 && s.totalDurUS > 0 {
		out.AvgFPS = math.Round(float64(s.totalFrames) * 1e6 / float64(s.totalDurUS))
		out.Low1FPS = s.histSlowTailFPS(0.01)
		out.Low01FPS = s.histSlowTailFPS(0.001)
		out.FTAvgMs = math.Round((float64(s.totalDurUS)/float64(s.totalFrames)/1000.0)*10) / 10
		out.FTP95Ms = s.histPercentileMs(0.95, maxDurUS)
		out.FTP99Ms = s.histPercentileMs(0.99, maxDurUS)
		out.FTMaxMs = math.Round((float64(maxDurUS)/1000.0)*10) / 10
		out.Slow60Pct = math.Round((float64(s.slow60Count)/float64(s.totalFrames))*1000) / 10
	} else if s.fallbackSec > 0 {
		avg := s.fallbackFPSSum / float64(s.fallbackSec)
		out.AvgFPS = math.Round(avg)
		out.Low1FPS = out.MinFPS
		out.Low01FPS = out.MinFPS
		if avg > 0 {
			out.FTAvgMs = math.Round((1000.0/avg)*10) / 10
		}
	}
	return out
}

type adlCollector struct {
	mu              sync.Mutex
	dll             *windows.LazyDLL
	ctx             uintptr
	adapterIdx      int32
	adapterName     string
	vramTotalGB     float64
	frameMetricsCap bool
	frameMetricsOn  bool
	frameDurOn      bool
	frameDurHandle  uintptr
	allocBufs       [][]byte // keep allocations alive for ADL's malloc callback
	allocCB         uintptr

	procCreate        *windows.LazyProc
	procDestroy       *windows.LazyProc
	procNumAdapters   *windows.LazyProc
	procAdapterInfo   *windows.LazyProc
	procMemInfo       *windows.LazyProc
	procDedVRAM       *windows.LazyProc
	procPMLog         *windows.LazyProc
	procFMCaps        *windows.LazyProc
	procFMStart       *windows.LazyProc
	procFMStop        *windows.LazyProc
	procFMGet         *windows.LazyProc
	procFMDurEnable   *windows.LazyProc
	procFMDurDisable  *windows.LazyProc
	procFMDurStart    *windows.LazyProc
	procFMDurStop     *windows.LazyProc
	procFMDurGet      *windows.LazyProc

	// Rolling per-second frame buckets (last 4s) for Avg / true 1% Low / Max.
	fpsBuckets []frameBucket
	fpsIdleCnt int
	durReadBuf []uint64
	sortBuf    []uint32

	// Bounded session FPS accumulator & last GPU metrics for on-demand FPS detail view.
	session fpsSession
	lastGPU gpuSnapshot
}

func newADLCollector() (*adlCollector, error) {
	dll := windows.NewLazySystemDLL("atiadlxx.dll")
	if err := dll.Load(); err != nil {
		return nil, fmt.Errorf("load atiadlxx.dll: %w", err)
	}

	c := &adlCollector{
		dll:              dll,
		adapterIdx:       -1,
		procCreate:       dll.NewProc("ADL2_Main_Control_Create"),
		procDestroy:      dll.NewProc("ADL2_Main_Control_Destroy"),
		procNumAdapters:  dll.NewProc("ADL2_Adapter_NumberOfAdapters_Get"),
		procAdapterInfo:  dll.NewProc("ADL2_Adapter_AdapterInfo_Get"),
		procMemInfo:      dll.NewProc("ADL2_Adapter_MemoryInfo_Get"),
		procDedVRAM:      dll.NewProc("ADL2_Adapter_DedicatedVRAMUsage_Get"),
		procPMLog:        dll.NewProc("ADL2_New_QueryPMLogData_Get"),
		procFMCaps:       dll.NewProc("ADL2_Adapter_FrameMetrics_Caps"),
		procFMStart:      dll.NewProc("ADL2_Adapter_FrameMetrics_Start"),
		procFMStop:       dll.NewProc("ADL2_Adapter_FrameMetrics_Stop"),
		procFMGet:        dll.NewProc("ADL2_Adapter_FrameMetrics_Get"),
		procFMDurEnable:  dll.NewProc("ADL2_Adapter_FrameMetrics_FrameDuration_Enable"),
		procFMDurDisable: dll.NewProc("ADL2_Adapter_FrameMetrics_FrameDuration_Disable"),
		procFMDurStart:   dll.NewProc("ADL2_Adapter_FrameMetrics_FrameDuration_Start"),
		procFMDurStop:    dll.NewProc("ADL2_Adapter_FrameMetrics_FrameDuration_Stop"),
		procFMDurGet:     dll.NewProc("ADL2_Adapter_FrameMetrics_FrameDuration_Get"),
		durReadBuf:       make([]uint64, maxFramesPerTick),
	}

	c.allocCB = syscall.NewCallback(func(size uintptr) uintptr {
		if size == 0 {
			size = 1
		}
		buf := make([]byte, size)
		c.allocBufs = append(c.allocBufs, buf)
		if len(c.allocBufs) > 64 {
			c.allocBufs = c.allocBufs[len(c.allocBufs)-32:]
		}
		return uintptr(unsafe.Pointer(&buf[0]))
	})

	r, _, _ := c.procCreate.Call(c.allocCB, 1, uintptr(unsafe.Pointer(&c.ctx)))
	if int32(r) != 0 {
		return nil, fmt.Errorf("ADL2_Main_Control_Create failed: %d", int32(r))
	}

	if err := c.pickPrimaryAdapter(); err != nil {
		c.Close()
		return nil, err
	}

	// Probe AMD driver FrameMetrics capability (started lazily when displays connect).
	var caps int32
	if r, _, _ := c.procFMCaps.Call(c.ctx, uintptr(c.adapterIdx), uintptr(unsafe.Pointer(&caps))); int32(r) == 0 && caps != 0 {
		c.frameMetricsCap = true
	}

	return c, nil
}

// StartFrameMetrics enables AMD driver frame timing collection while displays are active.
func (c *adlCollector) StartFrameMetrics() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx == 0 || c.adapterIdx < 0 || !c.frameMetricsCap || c.frameMetricsOn {
		return
	}
	if r, _, _ := c.procFMStart.Call(c.ctx, uintptr(c.adapterIdx), 0); int32(r) != 0 {
		return
	}
	c.frameMetricsOn = true

	// Enable per-frame duration tracking for accurate 1% Low calculation.
	// Note: FrameMetrics_Start must succeed before FrameDuration_Enable.
	if c.procFMDurEnable.Find() == nil && c.procFMDurStart.Find() == nil && c.procFMDurGet.Find() == nil {
		var h uintptr
		if r, _, _ := c.procFMDurEnable.Call(c.ctx, uintptr(c.adapterIdx), uintptr(unsafe.Pointer(&h))); int32(r) == 0 && h != 0 {
			if r2, _, _ := c.procFMDurStart.Call(c.ctx, uintptr(c.adapterIdx), 0); int32(r2) == 0 {
				c.frameDurHandle = h
				c.frameDurOn = true
			} else if c.procFMDurDisable.Find() == nil {
				c.procFMDurDisable.Call(c.ctx, uintptr(c.adapterIdx), uintptr(unsafe.Pointer(&h)))
			}
		}
	}
}

// StopFrameMetrics stops AMD driver frame timing collection and clears stale history.
func (c *adlCollector) StopFrameMetrics() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopFrameMetricsLocked()
}

func (c *adlCollector) stopFrameMetricsLocked() {
	if c.ctx != 0 && c.adapterIdx >= 0 {
		if c.frameDurOn {
			if c.procFMDurStop.Find() == nil {
				c.procFMDurStop.Call(c.ctx, uintptr(c.adapterIdx), 0)
			}
			if c.frameDurHandle != 0 && c.procFMDurDisable.Find() == nil {
				h := c.frameDurHandle
				c.procFMDurDisable.Call(c.ctx, uintptr(c.adapterIdx), uintptr(unsafe.Pointer(&h)))
			}
			c.frameDurHandle = 0
			c.frameDurOn = false
		}
		if c.frameMetricsOn {
			c.procFMStop.Call(c.ctx, uintptr(c.adapterIdx), 0)
			c.frameMetricsOn = false
		}
	}
	c.fpsBuckets = c.fpsBuckets[:0]
	c.fpsIdleCnt = 0
}

func (c *adlCollector) pickPrimaryAdapter() error {
	var num int32
	r, _, _ := c.procNumAdapters.Call(c.ctx, uintptr(unsafe.Pointer(&num)))
	if int32(r) != 0 || num <= 0 {
		return fmt.Errorf("ADL2_Adapter_NumberOfAdapters_Get failed: r=%d num=%d", int32(r), num)
	}

	infos := make([]adlAdapterInfo, num)
	r, _, _ = c.procAdapterInfo.Call(c.ctx, uintptr(unsafe.Pointer(&infos[0])), uintptr(len(infos))*unsafe.Sizeof(infos[0]))
	if int32(r) != 0 {
		return fmt.Errorf("ADL2_Adapter_AdapterInfo_Get failed: %d", int32(r))
	}

	// Pick the first present discrete AMD GPU with valid MemoryInfo & PMLog.
	seenBus := make(map[int32]bool)
	bestIdx := int32(-1)
	var bestName string
	var bestVRAM float64

	for _, inf := range infos {
		if seenBus[inf.BusNumber] {
			continue
		}
		seenBus[inf.BusNumber] = true

		var mi adlMemoryInfo
		if rm, _, _ := c.procMemInfo.Call(c.ctx, uintptr(inf.AdapterIndex), uintptr(unsafe.Pointer(&mi))); int32(rm) == 0 && mi.MemorySize > 0 {
			gb := float64(mi.MemorySize) / (1024 * 1024 * 1024)
			name := cString(inf.AdapterName[:])
			if inf.Present != 0 && gb > bestVRAM {
				bestIdx = inf.AdapterIndex
				bestName = name
				bestVRAM = gb
			} else if bestIdx == -1 {
				bestIdx = inf.AdapterIndex
				bestName = name
				bestVRAM = gb
			}
		}
	}

	if bestIdx == -1 {
		return fmt.Errorf("no active AMD GPU adapter found via ADL2")
	}
	c.adapterIdx = bestIdx
	c.adapterName = bestName
	c.vramTotalGB = math.Round(bestVRAM*10) / 10
	return nil
}

func (c *adlCollector) Sample() gpuSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := gpuSnapshot{
		Available:   true,
		Name:        c.adapterName,
		VRAMTotalGB: c.vramTotalGB,
	}

	// 1. PMLogData: GPU usage, temperature, clock, and board power
	var pm adlPMLogDataOutput
	pm.Size = int32(unsafe.Sizeof(pm))
	if r, _, _ := c.procPMLog.Call(c.ctx, uintptr(c.adapterIdx), uintptr(unsafe.Pointer(&pm))); int32(r) == 0 {
		if pm.Sensors[pmLogInfoActivityGfx].Supported != 0 {
			snap.UsagePct = float64(pm.Sensors[pmLogInfoActivityGfx].Value)
		}
		if pm.Sensors[pmLogTemperatureEdge].Supported != 0 {
			snap.TempC = float64(pm.Sensors[pmLogTemperatureEdge].Value)
		}
		if pm.Sensors[pmLogTemperatureHot].Supported != 0 {
			snap.HotspotC = float64(pm.Sensors[pmLogTemperatureHot].Value)
		}
		if pm.Sensors[pmLogClkGfxClk].Supported != 0 && pm.Sensors[pmLogClkGfxClk].Value > 0 {
			snap.ClockMHz = float64(pm.Sensors[pmLogClkGfxClk].Value)
		}
		if pm.Sensors[pmLogGfxPower].Supported != 0 && pm.Sensors[pmLogGfxPower].Value > 0 {
			snap.PowerW = float64(pm.Sensors[pmLogGfxPower].Value)
		}
	}

	// 2. Dedicated VRAM usage (MB -> GB)
	var vramMB int32
	if r, _, _ := c.procDedVRAM.Call(c.ctx, uintptr(c.adapterIdx), uintptr(unsafe.Pointer(&vramMB))); int32(r) == 0 && vramMB >= 0 {
		snap.VRAMUsedGB = math.Round((float64(vramMB)/1024.0)*10) / 10
	}

	// 3. AMD FrameMetrics per-frame durations & FPS (if active)
	nowMs := time.Now().UnixMilli()
	if c.frameMetricsOn {
		gotFrames := false
		var tickFPS float64
		var tickDurs []uint32

		if c.frameDurOn && c.frameDurHandle != 0 {
			var copied uint32
			r, _, _ := c.procFMDurGet.Call(
				c.ctx,
				c.frameDurHandle,
				uintptr(unsafe.Pointer(&c.durReadBuf[0])),
				uintptr(len(c.durReadBuf)),
				uintptr(unsafe.Pointer(&copied)),
			)
			if int32(r) == 0 && copied > 0 {
				if int(copied) > len(c.durReadBuf) {
					copied = uint32(len(c.durReadBuf))
				}
				durs := make([]uint32, 0, copied)
				var sumUS uint64
				for i := uint32(0); i < copied; i++ {
					d := c.durReadBuf[i]
					if d >= minFrameDurUS && d <= maxFrameDurUS {
						durs = append(durs, uint32(d))
						sumUS += d
					}
				}
				if len(durs) > 0 && sumUS > 0 {
					tickFPS = float64(len(durs)) * 1e6 / float64(sumUS)
					tickDurs = durs
					c.appendFPSBucket(frameBucket{durationsUS: durs, fpsAvg: tickFPS})
					gotFrames = true
				}
			}
		}

		// Fallback to driver-averaged FPS if FrameDuration returned nothing.
		if !gotFrames {
			var fps float32
			if r, _, _ := c.procFMGet.Call(c.ctx, uintptr(c.adapterIdx), 0, uintptr(unsafe.Pointer(&fps))); int32(r) == 0 && fps > 0 && fps < 10000 {
				tickFPS = float64(fps)
				c.appendFPSBucket(frameBucket{fpsAvg: tickFPS})
				gotFrames = true
			}
		}

		if gotFrames {
			c.fpsIdleCnt = 0
			appName := ""
			if c.session.count == 0 || c.session.idleSec >= fpsSessionIdleResetSec || c.session.head%5 == 0 {
				appName = foregroundProcessName()
			}
			c.session.recordTick(nowMs, tickFPS, tickDurs, &c.sortBuf, appName)
		} else {
			c.session.recordIdle()
			if len(c.fpsBuckets) > 0 {
				c.fpsIdleCnt++
				if c.fpsIdleCnt >= fpsIdleClearTicks {
					c.fpsBuckets = c.fpsBuckets[:0]
					c.fpsIdleCnt = 0
				}
			}
		}
	}

	if len(c.fpsBuckets) > 0 {
		snap.FPSActive = true
		snap.FPSAvg, snap.FPSLow1, snap.FPSMax = calcFrameStats(c.fpsBuckets, &c.sortBuf)
	}

	c.lastGPU = snap
	return snap
}

// FPSDetail returns the current session FPS statistics, 60s trend history, and GPU context.
func (c *adlCollector) FPSDetail() FPSDetailSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	active := len(c.fpsBuckets) > 0
	curFPS := 0.0
	if active {
		curFPS = c.lastGPU.FPSAvg
	}
	return c.session.buildDetail(active, curFPS, c.lastGPU)
}

// ResetFPSStats clears the accumulated FPS session statistics and 60s history.
func (c *adlCollector) ResetFPSStats() FPSDetailSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.session.reset()
	active := len(c.fpsBuckets) > 0
	curFPS := 0.0
	if active {
		curFPS = c.lastGPU.FPSAvg
	}
	return c.session.buildDetail(active, curFPS, c.lastGPU)
}

func (c *adlCollector) appendFPSBucket(b frameBucket) {
	c.fpsBuckets = append(c.fpsBuckets, b)
	if len(c.fpsBuckets) > fpsWindowSec {
		// Copy to keep backing array bounded and allow GC of old slices.
		copy(c.fpsBuckets, c.fpsBuckets[len(c.fpsBuckets)-fpsWindowSec:])
		c.fpsBuckets[fpsWindowSec] = frameBucket{}
		c.fpsBuckets = c.fpsBuckets[:fpsWindowSec]
	}
}

func (c *adlCollector) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx != 0 {
		c.stopFrameMetricsLocked()
		c.procDestroy.Call(c.ctx)
		c.ctx = 0
	}
}

// calcFrameStats computes Avg FPS, true 1% Low FPS (average of the slowest 1%
// of individual frames), and Max FPS (highest 1s bucket average) over the same
// rolling window (last ~4s).
func calcFrameStats(buckets []frameBucket, sortBuf *[]uint32) (avg, low1, maxVal float64) {
	if len(buckets) == 0 {
		return 0, 0, 0
	}

	var totalFrames uint64
	var totalDurUS uint64
	var fpsSum float64
	maxFPS := buckets[0].fpsAvg
	minFPS := buckets[0].fpsAvg

	for _, b := range buckets {
		fpsSum += b.fpsAvg
		if b.fpsAvg > maxFPS {
			maxFPS = b.fpsAvg
		}
		if b.fpsAvg < minFPS {
			minFPS = b.fpsAvg
		}
		for _, d := range b.durationsUS {
			totalFrames++
			totalDurUS += uint64(d)
		}
	}

	if totalFrames > 0 && totalDurUS > 0 {
		avg = math.Round(float64(totalFrames) * 1e6 / float64(totalDurUS))
	} else {
		avg = math.Round(fpsSum / float64(len(buckets)))
	}
	maxVal = math.Round(maxFPS)

	// True 1% Low: average FPS of the slowest 1% of frames (longest durations).
	if totalFrames > 0 {
		var buf []uint32
		if sortBuf != nil {
			buf = (*sortBuf)[:0]
		}
		if cap(buf) < int(totalFrames) {
			buf = make([]uint32, 0, totalFrames)
		}
		for _, b := range buckets {
			buf = append(buf, b.durationsUS...)
		}
		slices.Sort(buf)

		slowCount := int(math.Ceil(float64(len(buf)) * 0.01))
		if slowCount < 1 {
			slowCount = 1
		}
		var slowSumUS uint64
		for _, d := range buf[len(buf)-slowCount:] {
			slowSumUS += uint64(d)
		}
		if slowSumUS > 0 {
			low1 = math.Round(float64(slowCount) * 1e6 / float64(slowSumUS))
		}
		if sortBuf != nil {
			*sortBuf = buf
		}
	} else {
		// Fallback when per-frame durations are unavailable.
		low1 = math.Round(minFPS)
	}

	return avg, low1, maxVal
}

func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return strings.TrimSpace(string(b[:i]))
		}
	}
	return strings.TrimSpace(string(b))
}
