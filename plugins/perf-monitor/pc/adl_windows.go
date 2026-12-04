//go:build windows

package pc

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"syscall"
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
	Available    bool
	Name         string
	UsagePct     float64
	TempC        float64
	HotspotC     float64
	VRAMUsedGB   float64
	VRAMTotalGB  float64
	FPSAvg       float64
	FPSLow1      float64
	FPSMax       float64
	FPSActive    bool
}

const (
	// Keep at most 4 one-second buckets (~4s rolling window for Avg / 1% Low / Max).
	fpsWindowSec = 4
	// Cap per-tick frame duration reads to bound memory (2048 FPS upper bound).
	maxFramesPerTick = 2048
	// Sanity bounds for a single frame duration in microseconds (0.1ms .. 5s).
	minFrameDurUS = 100
	maxFrameDurUS = 5_000_000
	// Require 2 consecutive idle ticks before clearing FPS history (avoids 1-tick flicker).
	fpsIdleClearTicks = 2
)

type frameBucket struct {
	durationsUS []uint32
	fpsAvg      float64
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

	// 1. PMLogData: GPU usage & temperature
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
	}

	// 2. Dedicated VRAM usage (MB -> GB)
	var vramMB int32
	if r, _, _ := c.procDedVRAM.Call(c.ctx, uintptr(c.adapterIdx), uintptr(unsafe.Pointer(&vramMB))); int32(r) == 0 && vramMB >= 0 {
		snap.VRAMUsedGB = math.Round((float64(vramMB)/1024.0)*10) / 10
	}

	// 3. AMD FrameMetrics per-frame durations & FPS (if active)
	if c.frameMetricsOn {
		gotFrames := false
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
					tickFPS := float64(len(durs)) * 1e6 / float64(sumUS)
					c.appendFPSBucket(frameBucket{durationsUS: durs, fpsAvg: tickFPS})
					gotFrames = true
				}
			}
		}

		// Fallback to driver-averaged FPS if FrameDuration returned nothing.
		if !gotFrames {
			var fps float32
			if r, _, _ := c.procFMGet.Call(c.ctx, uintptr(c.adapterIdx), 0, uintptr(unsafe.Pointer(&fps))); int32(r) == 0 && fps > 0 && fps < 10000 {
				c.appendFPSBucket(frameBucket{fpsAvg: float64(fps)})
				gotFrames = true
			}
		}

		if gotFrames {
			c.fpsIdleCnt = 0
		} else if len(c.fpsBuckets) > 0 {
			c.fpsIdleCnt++
			if c.fpsIdleCnt >= fpsIdleClearTicks {
				c.fpsBuckets = c.fpsBuckets[:0]
				c.fpsIdleCnt = 0
			}
		}
	}

	if len(c.fpsBuckets) > 0 {
		snap.FPSActive = true
		snap.FPSAvg, snap.FPSLow1, snap.FPSMax = calcFrameStats(c.fpsBuckets, &c.sortBuf)
	}

	return snap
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
