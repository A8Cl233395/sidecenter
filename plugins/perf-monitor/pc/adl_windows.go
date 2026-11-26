//go:build windows

package pc

import (
	"fmt"
	"math"
	"sort"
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

type adlCollector struct {
	mu             sync.Mutex
	dll            *windows.LazyDLL
	ctx            uintptr
	adapterIdx     int32
	adapterName    string
	vramTotalGB    float64
	frameMetricsOn bool
	allocBufs      [][]byte // keep allocations alive for ADL's malloc callback
	allocCB        uintptr

	procCreate       *windows.LazyProc
	procDestroy      *windows.LazyProc
	procNumAdapters  *windows.LazyProc
	procAdapterInfo  *windows.LazyProc
	procMemInfo      *windows.LazyProc
	procDedVRAM      *windows.LazyProc
	procPMLog        *windows.LazyProc
	procFMCaps       *windows.LazyProc
	procFMStart      *windows.LazyProc
	procFMStop       *windows.LazyProc
	procFMGet        *windows.LazyProc
	procFMDurStart   *windows.LazyProc
	procFMDurStop    *windows.LazyProc
	procFMDurGet     *windows.LazyProc

	// Rolling FPS history (last 30 samples) for Avg / 1% Low / Max
	fpsRing []float64
}

func newADLCollector() (*adlCollector, error) {
	dll := windows.NewLazySystemDLL("atiadlxx.dll")
	if err := dll.Load(); err != nil {
		return nil, fmt.Errorf("load atiadlxx.dll: %w", err)
	}

	c := &adlCollector{
		dll:             dll,
		adapterIdx:      -1,
		procCreate:      dll.NewProc("ADL2_Main_Control_Create"),
		procDestroy:     dll.NewProc("ADL2_Main_Control_Destroy"),
		procNumAdapters: dll.NewProc("ADL2_Adapter_NumberOfAdapters_Get"),
		procAdapterInfo: dll.NewProc("ADL2_Adapter_AdapterInfo_Get"),
		procMemInfo:     dll.NewProc("ADL2_Adapter_MemoryInfo_Get"),
		procDedVRAM:     dll.NewProc("ADL2_Adapter_DedicatedVRAMUsage_Get"),
		procPMLog:       dll.NewProc("ADL2_New_QueryPMLogData_Get"),
		procFMCaps:      dll.NewProc("ADL2_Adapter_FrameMetrics_Caps"),
		procFMStart:     dll.NewProc("ADL2_Adapter_FrameMetrics_Start"),
		procFMStop:      dll.NewProc("ADL2_Adapter_FrameMetrics_Stop"),
		procFMGet:       dll.NewProc("ADL2_Adapter_FrameMetrics_Get"),
		procFMDurStart:  dll.NewProc("ADL2_Adapter_FrameMetrics_FrameDuration_Start"),
		procFMDurStop:   dll.NewProc("ADL2_Adapter_FrameMetrics_FrameDuration_Stop"),
		procFMDurGet:    dll.NewProc("ADL2_Adapter_FrameMetrics_FrameDuration_Get"),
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

	// Enable AMD driver FrameMetrics if supported (non-fatal if unsupported).
	var caps int32
	if r, _, _ := c.procFMCaps.Call(c.ctx, uintptr(c.adapterIdx), uintptr(unsafe.Pointer(&caps))); int32(r) == 0 && caps != 0 {
		if r2, _, _ := c.procFMStart.Call(c.ctx, uintptr(c.adapterIdx), 0); int32(r2) == 0 {
			c.frameMetricsOn = true
		}
	}

	return c, nil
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

	// 3. AMD FrameMetrics FPS (if active)
	if c.frameMetricsOn {
		var fps float32
		if r, _, _ := c.procFMGet.Call(c.ctx, uintptr(c.adapterIdx), 0, uintptr(unsafe.Pointer(&fps))); int32(r) == 0 && fps > 0 && fps < 10000 {
			c.fpsRing = append(c.fpsRing, float64(fps))
			if len(c.fpsRing) > 30 {
				c.fpsRing = c.fpsRing[len(c.fpsRing)-30:]
			}
		} else if len(c.fpsRing) > 0 {
			// Clear stale FPS if no game is presenting frames
			c.fpsRing = c.fpsRing[:0]
		}
	}

	if len(c.fpsRing) > 0 {
		snap.FPSActive = true
		snap.FPSAvg, snap.FPSLow1, snap.FPSMax = calcFPSStats(c.fpsRing)
	}

	return snap
}

func (c *adlCollector) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx != 0 {
		if c.frameMetricsOn && c.adapterIdx >= 0 {
			c.procFMStop.Call(c.ctx, uintptr(c.adapterIdx), 0)
			c.frameMetricsOn = false
		}
		c.procDestroy.Call(c.ctx)
		c.ctx = 0
	}
}

func calcFPSStats(samples []float64) (avg, low1, maxVal float64) {
	if len(samples) == 0 {
		return 0, 0, 0
	}

	// Short window (last 4 samples / ~4s) for responsive average FPS.
	avgWindow := samples
	if len(avgWindow) > 4 {
		avgWindow = samples[len(samples)-4:]
	}
	sum := 0.0
	for _, v := range avgWindow {
		sum += v
	}
	avg = math.Round(sum / float64(len(avgWindow)))

	// Full 30s window for meaningful 1% low and max.
	sorted := make([]float64, len(samples))
	copy(sorted, samples)
	sort.Float64s(sorted)

	maxVal = math.Round(sorted[len(sorted)-1])
	idx := int(math.Floor(float64(len(sorted)) * 0.01))
	if idx < 0 {
		idx = 0
	}
	low1 = math.Round(sorted[idx])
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
