//go:build windows

package pc

import (
	"context"
	"encoding/json"
	"fmt"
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
	VRAMUsedGB   float64 `json:"vramUsedGb"`
	VRAMTotalGB  float64 `json:"vramTotalGb"`

	// RAM
	RAMUsedGB  float64 `json:"ramUsedGb"`
	RAMTotalGB float64 `json:"ramTotalGb"`

	UpdatedAt int64 `json:"updatedAt"`
}

type perfPlugin struct{}

func init() {
	plugin.RegisterPC(&perfPlugin{})
}

func (p *perfPlugin) ID() string { return "perf-monitor" }

func (p *perfPlugin) Start(ctx context.Context, pctx plugin.PCContext) error {
	sys := newSysCollector()
	defer sys.Close()
	adl, err := newADLCollector()
	if err != nil {
		pctx.Logf("AMD ADL unavailable (%v); continuing with CPU/RAM only", err)
	} else {
		pctx.Logf("AMD ADL initialized: %s (%.1f GB VRAM, frameMetrics=%v)", adl.adapterName, adl.vramTotalGB, adl.frameMetricsCap)
		defer adl.Close()
	}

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
			case <-ctx.Done():
				ticker.Stop()
				if adl != nil {
					adl.StopFrameMetrics()
				}
				return ctx.Err()
			}
		}
		ticker.Stop()
		if adl != nil {
			adl.StopFrameMetrics()
		}
	}
}

func (p *perfPlugin) HandleAction(_ context.Context, action string, _ json.RawMessage) (any, error) {
	return nil, fmt.Errorf("perf-monitor has no action %q", action)
}
