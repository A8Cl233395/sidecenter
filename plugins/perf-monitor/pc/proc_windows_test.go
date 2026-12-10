//go:build windows

package pc

import (
	"context"
	"testing"
	"time"
)

func TestParseGPUEngineInstance(t *testing.T) {
	cases := []struct {
		inst       string
		wantPID    uint32
		wantLUID   string
		wantFamily string
		wantOK     bool
	}{
		{
			inst:       "pid_15916_luid_0x00000000_0x00012f21_phys_0_eng_14_engtype_video codec 0",
			wantPID:    15916,
			wantLUID:   "0x00000000_0x00012f21",
			wantFamily: "Video",
			wantOK:     true,
		},
		{
			inst:       "pid_15100_luid_0x00000000_0x00012f21_phys_0_eng_0_engtype_3d",
			wantPID:    15100,
			wantLUID:   "0x00000000_0x00012f21",
			wantFamily: "3D",
			wantOK:     true,
		},
		{
			inst:       "pid_15916_luid_0x00000000_0x00012f21_phys_0_eng_9_engtype_high priority compute",
			wantPID:    15916,
			wantLUID:   "0x00000000_0x00012f21",
			wantFamily: "Compute",
			wantOK:     true,
		},
		{
			inst:   "invalid_name",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		pid, luid, fam, ok := parseGPUEngineInstance(tc.inst)
		if ok != tc.wantOK || pid != tc.wantPID || luid != tc.wantLUID || fam != tc.wantFamily {
			t.Errorf("parseGPUEngineInstance(%q) = (%d,%q,%q,%v), want (%d,%q,%q,%v)",
				tc.inst, pid, luid, fam, ok, tc.wantPID, tc.wantLUID, tc.wantFamily, tc.wantOK)
		}
	}
}

func TestGroupProcessTree_TaskManagerSemantics(t *testing.T) {
	nodes := []flatProcNode{
		// OS boundary: explorer.exe must NOT swallow launched apps.
		{ppid: 1, createTime: 100, item: ProcessItem{Key: "pid:10", Name: "explorer.exe", ExeName: "explorer.exe", PID: 10, Count: 1, RAMMB: 80, HasWindow: true, Protected: true}},
		// Antigravity parent-child tree: Antigravity -> language_server -> dev-client, plus cmd.exe child + orphan Antigravity.
		{ppid: 10, createTime: 200, item: ProcessItem{Key: "pid:100", Name: "Antigravity.exe", ExeName: "Antigravity.exe", PID: 100, Count: 1, RAMMB: 120, CPUPct: 2, HasWindow: true}},
		{ppid: 100, createTime: 210, item: ProcessItem{Key: "pid:101", Name: "language_server.exe", ExeName: "language_server.exe", PID: 101, Count: 1, RAMMB: 160, CPUPct: 5}},
		{ppid: 101, createTime: 220, item: ProcessItem{Key: "pid:102", Name: "dev-client.exe", ExeName: "dev-client.exe", PID: 102, Count: 1, RAMMB: 35, CPUPct: 1}},
		{ppid: 101, createTime: 230, item: ProcessItem{Key: "pid:103", Name: "cmd.exe", ExeName: "cmd.exe", PID: 103, Count: 1, RAMMB: 2}},
		{ppid: 9999, createTime: 240, item: ProcessItem{Key: "pid:104", Name: "Antigravity.exe", ExeName: "Antigravity.exe", PID: 104, Count: 1, RAMMB: 60}},
		// Steam launching a standalone GUI game: cs2.exe has HasWindow + different exe -> splits out as its own app!
		{ppid: 10, createTime: 300, item: ProcessItem{Key: "pid:200", Name: "steam.exe", ExeName: "steam.exe", PID: 200, Count: 1, RAMMB: 90, HasWindow: true}},
		{ppid: 200, createTime: 310, item: ProcessItem{Key: "pid:201", Name: "cs2.exe", ExeName: "cs2.exe", PID: 201, Count: 1, RAMMB: 3200, GPUPct: 88, VRAMMB: 4500, GPUEngine: "3D", HasWindow: true}},
		// Two unrelated svchost.exe instances must NOT merge into one mega-group.
		{ppid: 4, createTime: 50, item: ProcessItem{Key: "pid:300", Name: "svchost.exe", ExeName: "svchost.exe", PID: 300, Count: 1, RAMMB: 40, Protected: true}},
		{ppid: 4, createTime: 55, item: ProcessItem{Key: "pid:301", Name: "svchost.exe", ExeName: "svchost.exe", PID: 301, Count: 1, RAMMB: 30, Protected: true}},
	}

	grouped := groupProcessTree(nodes, "ram")
	sortProcessItems(grouped, "ram")

	// Expect: cs2.exe, Antigravity (5), steam.exe, explorer.exe, svchost(300), svchost(301) -> 6 groups.
	if len(grouped) != 6 {
		t.Fatalf("expected 6 groups, got %d: %+v", len(grouped), grouped)
	}
	if grouped[0].ExeName != "cs2.exe" || grouped[0].Count != 1 {
		t.Fatalf("expected cs2.exe split out at index 0, got %+v", grouped[0])
	}
	ag := grouped[1]
	if ag.ExeName != "Antigravity.exe" || ag.Count != 5 || ag.RAMMB != 377 || ag.CPUPct != 8 || !ag.HasWindow {
		t.Fatalf("unexpected Antigravity tree group: %+v", ag)
	}
	if len(ag.Children) != 5 {
		t.Fatalf("expected 5 children under Antigravity, got %d", len(ag.Children))
	}
	// Children must be sorted descending by RAM: language_server(160) > Antigravity(120) > Antigravity(60) > dev-client(35) > cmd(2).
	if ag.Children[0].ExeName != "language_server.exe" || ag.Children[4].ExeName != "cmd.exe" {
		t.Fatalf("unexpected child sort order: first=%s last=%s", ag.Children[0].ExeName, ag.Children[4].ExeName)
	}
}

func TestProcCollector_LiveSnapshotAndIdleCleanup(t *testing.T) {
	c := newProcCollector()
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := c.Snapshot(ctx, ProcessQuery{Sort: "ram", Group: true, Limit: 10})
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.TotalProcs == 0 || len(snap.Items) == 0 || len(snap.Items) > 10 {
		t.Fatalf("unexpected snapshot counts: total=%d items=%d", snap.TotalProcs, len(snap.Items))
	}
	if snap.Items[0].RAMMB <= 0 {
		t.Fatalf("expected positive RAM on top RAM process: %+v", snap.Items[0])
	}
	for _, it := range snap.Items {
		if it.Count > 1 && len(it.Children) == 0 {
			t.Fatalf("expected grouped item %q (count=%d) to include children", it.Name, it.Count)
		}
	}

	// Verify idle cleanup releases internal buffers, caches & PDH query cleanly.
	c.CloseIfIdle(0)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gpuQuery != 0 || c.ntBuf != nil || c.prevProcs != nil || c.pidPathCache != nil || c.descCache != nil {
		t.Fatalf("expected CloseIfIdle(0) to clear handles and caches")
	}
}

func TestPerfPlugin_HandleActions(t *testing.T) {
	p := &perfPlugin{
		proc: newProcCollector(),
	}
	defer p.proc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. processes action across all 4 sort modes + grouped/flat.
	for _, payload := range []string{
		`{"sort":"cpu","group":true,"limit":5}`,
		`{"sort":"ram","group":true,"limit":5}`,
		`{"sort":"gpu","group":true,"limit":5}`,
		`{"sort":"vram","group":false,"limit":5}`,
	} {
		res, err := p.HandleAction(ctx, "processes", []byte(payload))
		if err != nil {
			t.Fatalf("processes(%s) failed: %v", payload, err)
		}
		snap, ok := res.(ProcessSnapshot)
		if !ok || len(snap.Items) == 0 || len(snap.Items) > 5 {
			t.Fatalf("unexpected processes(%s) result: %#v", payload, res)
		}
	}

	// 2. kill_process must refuse protected system PID 4.
	if _, err := p.HandleAction(ctx, "kill_process", []byte(`{"pid":4,"exeName":"System"}`)); err == nil {
		t.Fatalf("expected protected System process kill to be refused")
	}

	// 3. fps_stats and fps_reset work gracefully even when ADL is nil.
	if _, err := p.HandleAction(ctx, "fps_stats", nil); err != nil {
		t.Fatalf("fps_stats failed: %v", err)
	}
	if _, err := p.HandleAction(ctx, "fps_reset", nil); err != nil {
		t.Fatalf("fps_reset failed: %v", err)
	}
}
