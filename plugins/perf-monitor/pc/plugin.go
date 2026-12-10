//go:build windows

package pc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"sidecenter/pkg/plugin"
)

// PerfState is published every second by the PC perf-monitor plugin.
type PerfState struct {
	// FPS (from AMD ADL2 FrameMetrics)
	FPSActive bool    `json:"fpsActive"`
	FPSAvg    float64 `json:"fpsAvg"`
	FPSLow1   float64 `json:"fpsLow1"`
	FPSMax    float64 `json:"fpsMax"`

	// CPU
	CPUAvgPct  float64 `json:"cpuAvgPct"`
	CPUMaxCore float64 `json:"cpuMaxCore"`
	CPUTempC   float64 `json:"cpuTempC,omitempty"`
	CPUAvgGHz  float64 `json:"cpuAvgGhz,omitempty"`
	CPUMaxGHz  float64 `json:"cpuMaxGhz,omitempty"`

	// GPU (from atiadlxx.dll)
	GPUAvailable bool    `json:"gpuAvailable"`
	GPUName      string  `json:"gpuName,omitempty"`
	GPUUsagePct  float64 `json:"gpuUsagePct"`
	GPUTempC     float64 `json:"gpuTempC"`
	GPUHotspotC  float64 `json:"gpuHotspotC,omitempty"`
	GPUClockMHz  float64 `json:"gpuClockMhz,omitempty"`
	GPUPowerW    float64 `json:"gpuPowerW,omitempty"`
	VRAMUsedGB   float64 `json:"vramUsedGb"`
	VRAMTotalGB  float64 `json:"vramTotalGb"`

	// RAM
	RAMUsedGB  float64 `json:"ramUsedGb"`
	RAMTotalGB float64 `json:"ramTotalGb"`

	UpdatedAt int64 `json:"updatedAt"`
}

type perfPlugin struct {
	mu   sync.RWMutex
	adl  *adlCollector
	proc *procCollector
}

func init() {
	plugin.RegisterPC(&perfPlugin{})
}

func (p *perfPlugin) ID() string { return "perf-monitor" }

func (p *perfPlugin) Start(ctx context.Context, pctx plugin.PCContext) error {
	sys := newSysCollector()
	defer sys.Close()

	proc := newProcCollector()
	defer proc.Close()

	adl, err := newADLCollector()
	if err != nil {
		pctx.Logf("AMD ADL unavailable (%v); continuing with CPU/RAM only", err)
	} else {
		pctx.Logf("AMD ADL initialized: %s (%.1f GB VRAM, frameMetrics=%v)", adl.adapterName, adl.vramTotalGB, adl.frameMetricsCap)
		defer adl.Close()
	}

	p.mu.Lock()
	p.adl = adl
	p.proc = proc
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.adl = nil
		p.proc = nil
		p.mu.Unlock()
	}()

	sampleAndPublish := func() {
		s := sys.Sample()
		st := PerfState{
			CPUAvgPct:  s.CPUAvgPct,
			CPUMaxCore: s.CPUMaxCore,
			CPUTempC:   s.CPUTempC,
			CPUAvgGHz:  s.CPUAvgGHz,
			CPUMaxGHz:  s.CPUMaxGHz,
			RAMUsedGB:  s.RAMUsedGB,
			RAMTotalGB: s.RAMTotalGB,
			UpdatedAt:  time.Now().UnixMilli(),
		}
		if adl != nil {
			g := adl.Sample()
			st.GPUAvailable = g.Available
			st.GPUName = g.Name
			st.GPUUsagePct = g.UsagePct
			st.GPUTempC = g.TempC
			st.GPUHotspotC = g.HotspotC
			st.GPUClockMHz = g.ClockMHz
			st.GPUPowerW = g.PowerW
			st.VRAMUsedGB = g.VRAMUsedGB
			st.VRAMTotalGB = g.VRAMTotalGB
			st.FPSActive = g.FPSActive
			st.FPSAvg = g.FPSAvg
			st.FPSLow1 = g.FPSLow1
			st.FPSMax = g.FPSMax
		}
		pctx.PublishState(st)
	}

	for {
		// Sleep completely when no Web Display is connected.
		if !pctx.WaitDisplays(ctx) {
			return ctx.Err()
		}
		if adl != nil {
			adl.StartFrameMetrics()
		}
		// Refresh CPU delta baseline & publish immediately on wake.
		sampleAndPublish()

		ticker := time.NewTicker(1 * time.Second)
		for pctx.HasDisplays() {
			select {
			case <-ticker.C:
				if !pctx.HasDisplays() {
					break
				}
				sampleAndPublish()
				proc.CloseIfIdle(procIdleCloseTime)
			case <-ctx.Done():
				ticker.Stop()
				if adl != nil {
					adl.StopFrameMetrics()
				}
				proc.Close()
				return ctx.Err()
			}
		}
		ticker.Stop()
		if adl != nil {
			adl.StopFrameMetrics()
		}
		proc.Close()
	}
}

func (p *perfPlugin) HandleAction(ctx context.Context, action string, payload json.RawMessage) (any, error) {
	p.mu.RLock()
	adl := p.adl
	proc := p.proc
	p.mu.RUnlock()

	switch action {
	case "processes":
		if proc == nil {
			return nil, errors.New("process collector not initialized")
		}
		q := ProcessQuery{Sort: "cpu", Group: true, Limit: defaultProcLimit}
		if len(payload) > 0 {
			_ = json.Unmarshal(payload, &q)
		}
		return proc.Snapshot(ctx, q)

	case "focus_process":
		if proc == nil {
			return nil, errors.New("process collector not initialized")
		}
		var req ProcessTarget
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("invalid focus_process payload: %w", err)
		}
		if err := proc.FocusProcess(req); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil

	case "kill_process":
		if proc == nil {
			return nil, errors.New("process collector not initialized")
		}
		var req ProcessTarget
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("invalid kill_process payload: %w", err)
		}
		return proc.KillProcess(req)

	case "fps_stats":
		if adl == nil {
			return FPSDetailSnapshot{UpdatedAt: time.Now().UnixMilli()}, nil
		}
		return adl.FPSDetail(), nil

	case "fps_reset":
		if adl == nil {
			return FPSDetailSnapshot{UpdatedAt: time.Now().UnixMilli()}, nil
		}
		return adl.ResetFPSStats(), nil

	default:
		return nil, fmt.Errorf("perf-monitor has no action %q", action)
	}
}
