//go:build windows

package pc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32               = windows.NewLazySystemDLL("user32.dll")
	procGetForegroundWindow = modUser32.NewProc("GetForegroundWindow")
	procGetWindowThreadPID  = modUser32.NewProc("GetWindowThreadProcessId")
	procEnumWindows         = modUser32.NewProc("EnumWindows")
	procIsWindowVisible     = modUser32.NewProc("IsWindowVisible")
	procGetWindowTextW      = modUser32.NewProc("GetWindowTextW")
	procIsIconic            = modUser32.NewProc("IsIconic")
	procShowWindow          = modUser32.NewProc("ShowWindow")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procBringWindowToTop    = modUser32.NewProc("BringWindowToTop")
	procAttachThreadInput   = modUser32.NewProc("AttachThreadInput")

	modVersion                 = windows.NewLazySystemDLL("version.dll")
	procGetFileVersionInfoSize = modVersion.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfo     = modVersion.NewProc("GetFileVersionInfoW")
	procVerQueryValue          = modVersion.NewProc("VerQueryValueW")
)

const (
	systemProcessInformation = 5
	statusInfoLengthMismatch = 0xC0000004
	swShow                   = 5
	swRestore                = 9

	maxProcessLimit     = 100
	defaultProcLimit    = 25
	maxGroupPIDs        = 64
	maxGroupChildren    = 24
	maxDescCacheEntries = 512
	procIdleCloseTime   = 15 * time.Second
)

// ProcessQuery specifies sorting and grouping for the on-demand processes action.
type ProcessQuery struct {
	Sort  string `json:"sort"`  // "cpu" | "ram" | "gpu" | "vram"
	Group bool   `json:"group"` // true = Task Manager style process-tree grouping
	Limit int    `json:"limit"` // default 25
}

// ProcessItem represents a single process or a Task-Manager-style process group with expandable children.
type ProcessItem struct {
	Key       string        `json:"key"`
	Name      string        `json:"name"`
	ExeName   string        `json:"exeName,omitempty"`
	PID       uint32        `json:"pid"`
	PIDs      []uint32      `json:"pids,omitempty"`
	Count     int           `json:"count"`
	CPUPct    float64       `json:"cpuPct"`
	RAMMB     float64       `json:"ramMb"`
	GPUPct    float64       `json:"gpuPct"`
	VRAMMB    float64       `json:"vramMb"`
	GPUEngine string        `json:"gpuEngine,omitempty"`
	Threads   uint32        `json:"threads"`
	HasWindow bool          `json:"hasWindow"`
	Protected bool          `json:"protected"`
	Children  []ProcessItem `json:"children,omitempty"`
}

// ProcessSnapshot is returned by the on-demand processes action.
type ProcessSnapshot struct {
	Sort       string        `json:"sort"`
	Grouped    bool          `json:"grouped"`
	TotalProcs int           `json:"totalProcs"`
	Items      []ProcessItem `json:"items"`
	UpdatedAt  int64         `json:"updatedAt"`
}

// ProcessTarget identifies a process or process group for focus/kill actions.
type ProcessTarget struct {
	PID     uint32   `json:"pid"`
	PIDs    []uint32 `json:"pids,omitempty"`
	Name    string   `json:"name,omitempty"`
	ExeName string   `json:"exeName,omitempty"`
}

// KillProcessResult reports the outcome of a kill_process action.
type KillProcessResult struct {
	Killed int `json:"killed"`
	Failed int `json:"failed"`
}

type procKey struct {
	pid        uint32
	createTime int64
}

type rawProc struct {
	pid        uint32
	ppid       uint32
	createTime int64
	name       string
	cpuTime    int64 // 100ns ticks (Kernel + User)
	ramMB      float64
	threads    uint32
}

type flatProcNode struct {
	item       ProcessItem
	ppid       uint32
	createTime int64
}

type gpuProcUsage struct {
	usagePct float64
	engine   string
	vramMB   float64
}

// procCollector collects per-process CPU, RAM, GPU, and VRAM strictly on-demand,
// releasing buffers, caches, and PDH handles automatically once idle.
type procCollector struct {
	mu           sync.Mutex
	numCPU       int
	selfPID      uint32
	ntBuf        []byte
	prevProcs    map[procKey]int64
	prevSampleAt time.Time
	lastAccess   time.Time

	gpuQuery      uintptr
	gpuEngCounter uintptr
	gpuMemCounter uintptr
	gpuEngBuf     []byte
	gpuMemBuf     []byte
	gpuInitFailed bool

	// Bounded caches for PE FileDescription friendly names (cleared on idle).
	pidPathCache map[procKey]string
	descCache    map[string]string
}

func newProcCollector() *procCollector {
	n := runtime.NumCPU()
	if n < 1 {
		n = 1
	}
	return &procCollector{
		numCPU:  n,
		selfPID: uint32(os.Getpid()),
	}
}

func (c *procCollector) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resetLocked()
}

// CloseIfIdle releases PDH handles and cached maps when no detail queries arrive for maxIdle.
func (c *procCollector) CloseIfIdle(maxIdle time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastAccess.IsZero() || time.Since(c.lastAccess) < maxIdle {
		return
	}
	c.resetLocked()
}

func (c *procCollector) resetLocked() {
	if c.gpuQuery != 0 {
		procPdhCloseQuery.Call(c.gpuQuery)
		c.gpuQuery = 0
		c.gpuEngCounter = 0
		c.gpuMemCounter = 0
	}
	c.gpuInitFailed = false
	c.gpuEngBuf = nil
	c.gpuMemBuf = nil
	c.ntBuf = nil
	c.prevProcs = nil
	c.pidPathCache = nil
	c.descCache = nil
	c.prevSampleAt = time.Time{}
	c.lastAccess = time.Time{}
}

func (c *procCollector) ensureGPUPDHLocked() (newlyPrimed bool) {
	if c.gpuQuery != 0 || c.gpuInitFailed {
		return false
	}
	var q uintptr
	if r, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&q))); r != 0 {
		c.gpuInitFailed = true
		return false
	}

	var cEng, cMem uintptr
	if pEng, err := windows.UTF16PtrFromString(`\GPU Engine(*)\Utilization Percentage`); err == nil {
		if r, _, _ := procPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(pEng)), 0, uintptr(unsafe.Pointer(&cEng))); r != 0 {
			cEng = 0
		}
	}
	if pMem, err := windows.UTF16PtrFromString(`\GPU Process Memory(*)\Dedicated Usage`); err == nil {
		if r, _, _ := procPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(pMem)), 0, uintptr(unsafe.Pointer(&cMem))); r != 0 {
			cMem = 0
		}
	}
	if cEng == 0 && cMem == 0 {
		procPdhCloseQuery.Call(q)
		c.gpuInitFailed = true
		return false
	}
	// Prime baseline sample so the next Collect has a valid delta.
	procPdhCollectQueryData.Call(q)
	c.gpuQuery = q
	c.gpuEngCounter = cEng
	c.gpuMemCounter = cMem
	return true
}

func (c *procCollector) sampleNTProcessesLocked() ([]rawProc, error) {
	if len(c.ntBuf) < 512*1024 {
		c.ntBuf = make([]byte, 512*1024)
	}
	var retLen uint32
	for attempt := 0; attempt < 6; attempt++ {
		r, _, _ := procNtQuerySystemInformation.Call(
			systemProcessInformation,
			uintptr(unsafe.Pointer(&c.ntBuf[0])),
			uintptr(len(c.ntBuf)),
			uintptr(unsafe.Pointer(&retLen)),
		)
		if r == 0 {
			break
		}
		if uint32(r) == statusInfoLengthMismatch {
			nextSize := int(retLen) + 64*1024
			if nextSize <= len(c.ntBuf) {
				nextSize = len(c.ntBuf) * 2
			}
			// Cap growth to a sane maximum (32 MB).
			if nextSize > 32*1024*1024 {
				return nil, fmt.Errorf("process info buffer exceeded cap (%d bytes)", nextSize)
			}
			c.ntBuf = make([]byte, nextSize)
			continue
		}
		return nil, fmt.Errorf("NtQuerySystemInformation(5) failed: 0x%x", uint32(r))
	}

	const mb = 1024.0 * 1024.0
	procs := make([]rawProc, 0, 256)
	base := uintptr(unsafe.Pointer(&c.ntBuf[0]))
	limit := uintptr(len(c.ntBuf))
	entrySize := unsafe.Sizeof(windows.SYSTEM_PROCESS_INFORMATION{})

	var offset uintptr
	for {
		if offset+entrySize > limit {
			break
		}
		spi := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(base + offset))
		pid := uint32(spi.UniqueProcessID)
		if pid != 0 {
			name := spi.ImageName.String()
			if name == "" {
				if pid == 4 {
					name = "System"
				} else {
					name = fmt.Sprintf("pid-%d", pid)
				}
			}
			ramBytes := float64(spi.WorkingSetPrivateSize)
			if ramBytes <= 0 {
				ramBytes = float64(spi.WorkingSetSize)
			}
			procs = append(procs, rawProc{
				pid:        pid,
				ppid:       uint32(spi.InheritedFromUniqueProcessID),
				createTime: spi.CreateTime,
				name:       name,
				cpuTime:    spi.KernelTime + spi.UserTime,
				ramMB:      ramBytes / mb,
				threads:    spi.NumberOfThreads,
			})
		}
		if spi.NextEntryOffset == 0 {
			break
		}
		offset += uintptr(spi.NextEntryOffset)
	}
	return procs, nil
}

func (c *procCollector) readPDHCounterArray(counter uintptr, flags uint32, buf *[]byte) []pdhFmtCounterValueItemW {
	if counter == 0 {
		return nil
	}
	var bufSize uint32 = uint32(len(*buf))
	var itemCount uint32
	var bufPtr uintptr
	if bufSize > 0 {
		bufPtr = uintptr(unsafe.Pointer(&(*buf)[0]))
	}
	r, _, _ := procPdhGetFormattedCounterArray.Call(
		counter,
		uintptr(flags),
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		bufPtr,
	)
	if r == pdhMoreData && bufSize > 0 {
		*buf = make([]byte, bufSize)
		r, _, _ = procPdhGetFormattedCounterArray.Call(
			counter,
			uintptr(flags),
			uintptr(unsafe.Pointer(&bufSize)),
			uintptr(unsafe.Pointer(&itemCount)),
			uintptr(unsafe.Pointer(&(*buf)[0])),
		)
	}
	if r != 0 || itemCount == 0 || len(*buf) == 0 {
		return nil
	}
	return unsafe.Slice((*pdhFmtCounterValueItemW)(unsafe.Pointer(&(*buf)[0])), int(itemCount))
}

func (c *procCollector) sampleGPUPDHLocked() map[uint32]gpuProcUsage {
	out := make(map[uint32]gpuProcUsage)
	if c.gpuQuery == 0 {
		return out
	}
	if r, _, _ := procPdhCollectQueryData.Call(c.gpuQuery); r != 0 {
		return out
	}

	// 1. Per-PID GPU utilization: sum engines of the same (pid, luid, engFamily),
	// then take the maximum across engine families (matches Windows Task Manager).
	type engKey struct {
		pid    uint32
		luid   string
		family string
	}
	engSums := make(map[engKey]float64)
	if items := c.readPDHCounterArray(c.gpuEngCounter, pdhFmtDouble|pdhFmtNocap100, &c.gpuEngBuf); len(items) > 0 {
		for i := range items {
			it := &items[i]
			if it.CStatus != pdhCstatusValidData && it.CStatus != pdhCstatusNewData {
				continue
			}
			if it.Name == nil || it.DoubleValue <= 0 {
				continue
			}
			pid, luid, fam, ok := parseGPUEngineInstance(windows.UTF16PtrToString(it.Name))
			if !ok || pid == 0 {
				continue
			}
			engSums[engKey{pid: pid, luid: luid, family: fam}] += it.DoubleValue
		}
	}
	for k, val := range engSums {
		if val > 100 {
			val = 100
		}
		cur := out[k.pid]
		if val > cur.usagePct {
			cur.usagePct = val
			cur.engine = k.family
			out[k.pid] = cur
		}
	}

	// 2. Per-PID Dedicated VRAM usage (summed across adapters, converted to MB).
	const mb = 1024.0 * 1024.0
	if items := c.readPDHCounterArray(c.gpuMemCounter, pdhFmtDouble, &c.gpuMemBuf); len(items) > 0 {
		for i := range items {
			it := &items[i]
			if it.CStatus != pdhCstatusValidData && it.CStatus != pdhCstatusNewData {
				continue
			}
			if it.Name == nil || it.DoubleValue <= 0 {
				continue
			}
			pid, ok := parseGPUPIDPrefix(windows.UTF16PtrToString(it.Name))
			if !ok || pid == 0 {
				continue
			}
			cur := out[pid]
			cur.vramMB += it.DoubleValue / mb
			out[pid] = cur
		}
	}

	return out
}

// Snapshot collects per-process CPU, RAM, GPU, and VRAM metrics sorted and optionally grouped
// using Windows Task Manager style parent-child process tree grouping.
func (c *procCollector) Snapshot(ctx context.Context, q ProcessQuery) (ProcessSnapshot, error) {
	sortKey := normalizeSortKey(q.Sort)
	limit := q.Limit
	if limit <= 0 {
		limit = defaultProcLimit
	} else if limit > maxProcessLimit {
		limit = maxProcessLimit
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastAccess = time.Now()

	// Cold start: prime CPU baseline first, then initialize GPU PDH (~390ms), then wait a short
	// delta so the very first response has accurate non-zero CPU% and GPU% values.
	needWarmup := c.prevProcs == nil || time.Since(c.prevSampleAt) > 12*time.Second
	if needWarmup {
		if baseProcs, err := c.sampleNTProcessesLocked(); err == nil {
			prev := make(map[procKey]int64, len(baseProcs))
			for _, p := range baseProcs {
				prev[procKey{pid: p.pid, createTime: p.createTime}] = p.cpuTime
			}
			c.prevProcs = prev
			c.prevSampleAt = time.Now()
		}
	}

	newlyPrimedGPU := c.ensureGPUPDHLocked()
	if needWarmup || newlyPrimedGPU {
		select {
		case <-time.After(220 * time.Millisecond):
		case <-ctx.Done():
			return ProcessSnapshot{}, ctx.Err()
		}
	}

	now := time.Now()
	rawList, err := c.sampleNTProcessesLocked()
	if err != nil {
		return ProcessSnapshot{}, err
	}
	gpuMap := c.sampleGPUPDHLocked()
	winPIDs := visibleWindowPIDSet()

	dWall100ns := float64(now.Sub(c.prevSampleAt).Nanoseconds()) / 100.0
	if dWall100ns <= 0 {
		dWall100ns = 1
	}
	cpuDenom := dWall100ns * float64(c.numCPU)

	nextPrev := make(map[procKey]int64, len(rawList))
	createByPID := make(map[uint32]int64, len(rawList))
	nodes := make([]flatProcNode, 0, len(rawList))
	for _, rp := range rawList {
		k := procKey{pid: rp.pid, createTime: rp.createTime}
		nextPrev[k] = rp.cpuTime
		createByPID[rp.pid] = rp.createTime

		var cpuPct float64
		if prevCPU, ok := c.prevProcs[k]; ok && rp.cpuTime >= prevCPU {
			cpuPct = float64(rp.cpuTime-prevCPU) / cpuDenom * 100.0
			if cpuPct < 0 {
				cpuPct = 0
			} else if cpuPct > 100 {
				cpuPct = 100
			}
		}

		gpu := gpuMap[rp.pid]
		nodes = append(nodes, flatProcNode{
			ppid:       rp.ppid,
			createTime: rp.createTime,
			item: ProcessItem{
				Key:       fmt.Sprintf("pid:%d", rp.pid),
				Name:      rp.name,
				ExeName:   rp.name,
				PID:       rp.pid,
				Count:     1,
				CPUPct:    cpuPct,
				RAMMB:     rp.ramMB,
				GPUPct:    gpu.usagePct,
				VRAMMB:    gpu.vramMB,
				GPUEngine: gpu.engine,
				Threads:   rp.threads,
				HasWindow: winPIDs[rp.pid],
				Protected: isProtectedProcess(rp.pid, rp.name, c.selfPID),
			},
		})
	}
	c.prevProcs = nextPrev
	c.prevSampleAt = now

	var items []ProcessItem
	if q.Group {
		items = groupProcessTree(nodes, sortKey)
	} else {
		items = make([]ProcessItem, len(nodes))
		for i := range nodes {
			items[i] = nodes[i].item
		}
	}

	sortProcessItems(items, sortKey)
	if len(items) > limit {
		items = items[:limit]
	}

	// Enrich friendly PE FileDescription names ONLY for the final top-N visible rows & children.
	c.enrichDisplayNamesLocked(items, createByPID)

	for i := range items {
		roundProcessItem(&items[i])
	}

	return ProcessSnapshot{
		Sort:       sortKey,
		Grouped:    q.Group,
		TotalProcs: len(rawList),
		Items:      items,
		UpdatedAt:  now.UnixMilli(),
	}, nil
}

func roundProcessItem(it *ProcessItem) {
	it.CPUPct = math.Round(it.CPUPct*10) / 10
	it.RAMMB = math.Round(it.RAMMB*10) / 10
	it.GPUPct = math.Round(it.GPUPct*10) / 10
	it.VRAMMB = math.Round(it.VRAMMB*10) / 10
	if strings.EqualFold(it.Name, it.ExeName) {
		it.ExeName = ""
	}
	for i := range it.Children {
		roundProcessItem(&it.Children[i])
	}
}

func (c *procCollector) enrichDisplayNamesLocked(items []ProcessItem, createByPID map[uint32]int64) {
	if c.pidPathCache == nil {
		c.pidPathCache = make(map[procKey]string, 64)
	}
	if c.descCache == nil {
		c.descCache = make(map[string]string, 64)
	}
	// Keep caches strictly bounded.
	if len(c.pidPathCache) > maxDescCacheEntries {
		for k := range c.pidPathCache {
			if ct, ok := createByPID[k.pid]; !ok || ct != k.createTime {
				delete(c.pidPathCache, k)
			}
		}
		if len(c.pidPathCache) > maxDescCacheEntries {
			c.pidPathCache = make(map[procKey]string, 64)
		}
	}
	if len(c.descCache) > maxDescCacheEntries {
		c.descCache = make(map[string]string, 64)
	}

	applyName := func(it *ProcessItem) {
		ct, ok := createByPID[it.PID]
		if !ok {
			return
		}
		if desc := c.friendlyNameLocked(it.PID, ct); desc != "" {
			it.Name = desc
		}
	}

	for i := range items {
		applyName(&items[i])
		for j := range items[i].Children {
			applyName(&items[i].Children[j])
		}
	}
}

func (c *procCollector) friendlyNameLocked(pid uint32, createTime int64) string {
	pk := procKey{pid: pid, createTime: createTime}
	exePath, cached := c.pidPathCache[pk]
	if !cached {
		exePath = queryProcessImagePath(pid)
		c.pidPathCache[pk] = exePath
	}
	if exePath == "" {
		return ""
	}
	pathKey := strings.ToLower(exePath)
	if desc, ok := c.descCache[pathKey]; ok {
		return desc
	}
	desc := readExeFileDescription(exePath)
	c.descCache[pathKey] = desc
	return desc
}

func queryProcessImagePath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	var buf [windows.MAX_PATH]uint16
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil || size == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

func readExeFileDescription(exePath string) string {
	pathPtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return ""
	}
	var handle uint32
	sz, _, _ := procGetFileVersionInfoSize.Call(uintptr(unsafe.Pointer(pathPtr)), uintptr(unsafe.Pointer(&handle)))
	if sz == 0 || sz > 4*1024*1024 {
		return ""
	}
	buf := make([]byte, sz)
	r, _, _ := procGetFileVersionInfo.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		0,
		sz,
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if r == 0 {
		return ""
	}

	queryStr := func(subBlock string) string {
		subPtr, err := windows.UTF16PtrFromString(subBlock)
		if err != nil {
			return ""
		}
		var valPtr uintptr
		var valLen uint32
		ok, _, _ := procVerQueryValue.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(subPtr)),
			uintptr(unsafe.Pointer(&valPtr)),
			uintptr(unsafe.Pointer(&valLen)),
		)
		if ok == 0 || valPtr == 0 || valLen == 0 {
			return ""
		}
		// valLen is in UTF-16 characters including trailing NUL.
		if valLen > 256 {
			valLen = 256
		}
		u16 := unsafe.Slice((*uint16)(unsafe.Pointer(valPtr)), valLen)
		return strings.TrimSpace(windows.UTF16ToString(u16))
	}

	// 1. Check declared translation table first (returns localized name matching OS/binary).
	if transPtr, err := windows.UTF16PtrFromString(`\VarFileInfo\Translation`); err == nil {
		var lpTranslate uintptr
		var cbTranslate uint32
		ok, _, _ := procVerQueryValue.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(transPtr)),
			uintptr(unsafe.Pointer(&lpTranslate)),
			uintptr(unsafe.Pointer(&cbTranslate)),
		)
		if ok != 0 && lpTranslate != 0 && cbTranslate >= 4 {
			type langCP struct {
				lang uint16
				cp   uint16
			}
			n := int(cbTranslate / 4)
			if n > 8 {
				n = 8
			}
			pairs := unsafe.Slice((*langCP)(unsafe.Pointer(lpTranslate)), n)
			for _, p := range pairs {
				if desc := queryStr(fmt.Sprintf(`\StringFileInfo\%04x%04x\FileDescription`, p.lang, p.cp)); desc != "" {
					return desc
				}
			}
		}
	}

	// 2. Fallback to common codepages.
	for _, code := range []string{"040904b0", "040904e4", "080404b0", "000004b0"} {
		if desc := queryStr(`\StringFileInfo\` + code + `\FileDescription`); desc != "" {
			return desc
		}
	}
	return ""
}

// FocusProcess brings the first visible titled window belonging to the target PID(s)/exe to the foreground.
func (c *procCollector) FocusProcess(req ProcessTarget) error {
	pidSet := make(map[uint32]bool)
	for _, pid := range req.PIDs {
		if pid != 0 {
			pidSet[pid] = true
		}
	}
	if req.PID != 0 {
		pidSet[req.PID] = true
	}

	hwnd := findVisibleWindowForPIDs(pidSet)
	// Fallback: if grouped processes rotated PIDs, match live processes by exact image name.
	matchExe := strings.ToLower(strings.TrimSpace(req.ExeName))
	if matchExe == "" {
		matchExe = strings.ToLower(strings.TrimSpace(req.Name))
	}
	if hwnd == 0 && matchExe != "" {
		c.mu.Lock()
		rawList, err := c.sampleNTProcessesLocked()
		c.mu.Unlock()
		if err == nil {
			namePIDs := make(map[uint32]bool)
			for _, rp := range rawList {
				if strings.ToLower(rp.name) == matchExe {
					namePIDs[rp.pid] = true
				}
			}
			hwnd = findVisibleWindowForPIDs(namePIDs)
		}
	}
	if hwnd == 0 {
		return errors.New("no visible window found for process")
	}
	bringWindowToFront(hwnd)
	return nil
}

// KillProcess safely terminates non-protected user process(es).
func (c *procCollector) KillProcess(req ProcessTarget) (KillProcessResult, error) {
	c.mu.Lock()
	rawList, err := c.sampleNTProcessesLocked()
	selfPID := c.selfPID
	c.mu.Unlock()
	if err != nil {
		return KillProcessResult{}, err
	}

	liveByPID := make(map[uint32]string, len(rawList))
	for _, rp := range rawList {
		liveByPID[rp.pid] = rp.name
	}

	wantExe := strings.ToLower(strings.TrimSpace(req.ExeName))
	if wantExe == "" && len(req.PIDs) <= 1 {
		// Backward-compatible fallback if only Name was passed for a single process.
		if n := strings.ToLower(strings.TrimSpace(req.Name)); strings.HasSuffix(n, ".exe") || n == "system" {
			wantExe = n
		}
	}

	targetPIDs := make([]uint32, 0, len(req.PIDs)+1)
	seen := make(map[uint32]bool)
	addPID := func(pid uint32) {
		if pid == 0 || seen[pid] {
			return
		}
		seen[pid] = true
		targetPIDs = append(targetPIDs, pid)
	}
	for _, pid := range req.PIDs {
		addPID(pid)
	}
	if req.PID != 0 {
		addPID(req.PID)
	}
	// If no explicit PIDs were passed, match by exe name.
	if len(targetPIDs) == 0 && wantExe != "" {
		for _, rp := range rawList {
			if strings.ToLower(rp.name) == wantExe {
				addPID(rp.pid)
			}
		}
	}
	if len(targetPIDs) == 0 {
		return KillProcessResult{}, errors.New("process not found")
	}

	singleTarget := len(targetPIDs) == 1
	var res KillProcessResult
	protectedSkipped := 0
	for _, pid := range targetPIDs {
		liveName, alive := liveByPID[pid]
		if !alive {
			continue
		}
		// For single-PID kills, guard against PID reuse between refresh and tap.
		if singleTarget && wantExe != "" && strings.ToLower(liveName) != wantExe {
			continue
		}
		if isProtectedProcess(pid, liveName, selfPID) {
			if singleTarget {
				return res, fmt.Errorf("refused to terminate protected process %q", liveName)
			}
			protectedSkipped++
			continue
		}
		h, openErr := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
		if openErr != nil {
			res.Failed++
			continue
		}
		termErr := windows.TerminateProcess(h, 1)
		_ = windows.CloseHandle(h)
		if termErr != nil {
			res.Failed++
			continue
		}
		res.Killed++
	}

	if res.Killed == 0 {
		if protectedSkipped > 0 {
			return res, errors.New("refused to terminate protected system process")
		}
		if res.Failed > 0 {
			return res, errors.New("access denied (elevated or protected process)")
		}
		return res, errors.New("process already exited")
	}
	return res, nil
}

func normalizeSortKey(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ram", "mem", "memory":
		return "ram"
	case "gpu":
		return "gpu"
	case "vram":
		return "vram"
	default:
		return "cpu"
	}
}

func sortMetricValue(it ProcessItem, sortKey string) float64 {
	switch sortKey {
	case "ram":
		return it.RAMMB
	case "gpu":
		return it.GPUPct
	case "vram":
		return it.VRAMMB
	default:
		return it.CPUPct
	}
}

// treeBoundaryNames are OS shell / service hosts that must NOT swallow spawned user apps into one group.
var treeBoundaryNames = map[string]bool{
	"system":                    true,
	"registry":                  true,
	"memory compression":        true,
	"secure system":             true,
	"smss.exe":                  true,
	"csrss.exe":                 true,
	"wininit.exe":               true,
	"winlogon.exe":              true,
	"services.exe":              true,
	"lsass.exe":                 true,
	"svchost.exe":               true,
	"explorer.exe":              true,
	"sihost.exe":                true,
	"taskhostw.exe":             true,
	"userinit.exe":              true,
	"runtimebroker.exe":         true,
	"applicationframehost.exe":  true,
	"wmiprvse.exe":              true,
	"dllhost.exe":               true,
	"spoolsv.exe":               true,
	"searchindexer.exe":         true,
	"startmenuexperiencehost.exe": true,
	"shellexperiencehost.exe":   true,
}

// noExeMergeNames are generic multi-instance hosts that stay separate per tree/instance
// (just like Windows Task Manager keeps each Service Host / console host distinct).
var noExeMergeNames = map[string]bool{
	"svchost.exe":            true,
	"conhost.exe":            true,
	"dllhost.exe":            true,
	"rundll32.exe":           true,
	"cmd.exe":                true,
	"pwsh.exe":               true,
	"powershell.exe":         true,
	"wslhost.exe":            true,
	"runtimebroker.exe":      true,
	"backgroundtaskhost.exe": true,
	"taskhostw.exe":          true,
	"searchprotocolhost.exe": true,
	"wmiprvse.exe":           true,
	"msiexec.exe":            true,
}

// groupProcessTree builds Windows Task Manager style groups:
//  1. Climbs parent-child links (guarded by CreateTime so recycled PIDs never falsely merge),
//     stopping at OS shell/service boundaries and splitting out standalone GUI child apps
//     (e.g. a game launched by Steam) that own a visible window under a different executable.
//  2. Consolidates orphan sibling trees sharing the same non-host executable (e.g. Chromium /
//     Electron apps whose launcher process already exited) into one clean app group.
//  3. Attaches sorted per-PID Children to every multi-process group for expandable inspection.
func groupProcessTree(nodes []flatProcNode, sortKey string) []ProcessItem {
	byPID := make(map[uint32]*flatProcNode, len(nodes))
	for i := range nodes {
		byPID[nodes[i].item.PID] = &nodes[i]
	}

	rootOf := func(n *flatProcNode) *flatProcNode {
		cur := n
		for depth := 0; depth < 32; depth++ {
			if cur.ppid == 0 || cur.ppid == cur.item.PID {
				break
			}
			parent, ok := byPID[cur.ppid]
			if !ok {
				break
			}
			// Guard against PID reuse: a real parent cannot be younger than its child.
			if parent.createTime > 0 && cur.createTime > 0 && parent.createTime > cur.createTime {
				break
			}
			parentExe := strings.ToLower(parent.item.ExeName)
			if parent.item.PID <= 4 || treeBoundaryNames[parentExe] {
				break
			}
			// Split standalone GUI child apps with their own visible window & different executable
			// (e.g. games launched by Steam or Steam Client WebHelper under steam.exe).
			curExe := strings.ToLower(cur.item.ExeName)
			if cur.item.HasWindow && curExe != parentExe {
				break
			}
			cur = parent
		}
		return cur
	}

	type treeGroup struct {
		key     string
		root    *flatProcNode
		members []ProcessItem
	}

	groups := make(map[string]*treeGroup, len(nodes))
	order := make([]string, 0, len(nodes))

	for i := range nodes {
		n := &nodes[i]
		root := rootOf(n)
		rootExe := strings.ToLower(root.item.ExeName)

		var gKey string
		if !treeBoundaryNames[rootExe] && !noExeMergeNames[rootExe] {
			gKey = "app:" + rootExe
		} else {
			gKey = fmt.Sprintf("tree:%d", root.item.PID)
		}

		g, exists := groups[gKey]
		if !exists {
			g = &treeGroup{
				key:  gKey,
				root: root,
			}
			groups[gKey] = g
			order = append(order, gKey)
		} else if root.item.PID != g.root.item.PID {
			// When consolidating multiple roots of the same app, prefer a window-owning or older root.
			if (!g.root.item.HasWindow && root.item.HasWindow) ||
				(g.root.item.HasWindow == root.item.HasWindow && root.createTime > 0 && (g.root.createTime == 0 || root.createTime < g.root.createTime)) {
				g.root = root
			}
		}
		g.members = append(g.members, n.item)
	}

	out := make([]ProcessItem, 0, len(order))
	for _, gKey := range order {
		g := groups[gKey]
		if len(g.members) == 1 {
			it := g.members[0]
			it.Key = gKey
			out = append(out, it)
			continue
		}

		sortProcessItems(g.members, sortKey)

		agg := ProcessItem{
			Key:       gKey,
			Name:      g.root.item.Name,
			ExeName:   g.root.item.ExeName,
			PID:       g.root.item.PID,
			Count:     len(g.members),
			Protected: g.root.item.Protected,
		}

		pids := make([]uint32, 0, min(len(g.members), maxGroupPIDs))
		pids = append(pids, g.root.item.PID)
		seenPID := map[uint32]bool{g.root.item.PID: true}

		var bestGPU float64
		for _, m := range g.members {
			agg.CPUPct += m.CPUPct
			agg.RAMMB += m.RAMMB
			agg.GPUPct += m.GPUPct
			agg.VRAMMB += m.VRAMMB
			agg.Threads += m.Threads
			if m.HasWindow {
				agg.HasWindow = true
			}
			if m.GPUPct > bestGPU && m.GPUEngine != "" {
				bestGPU = m.GPUPct
				agg.GPUEngine = m.GPUEngine
			}
			if !seenPID[m.PID] && len(pids) < maxGroupPIDs {
				seenPID[m.PID] = true
				pids = append(pids, m.PID)
			}
		}
		if agg.CPUPct > 100 {
			agg.CPUPct = 100
		}
		if agg.GPUPct > 100 {
			agg.GPUPct = 100
		}
		agg.PIDs = pids

		childCap := len(g.members)
		if childCap > maxGroupChildren {
			childCap = maxGroupChildren
		}
		agg.Children = make([]ProcessItem, childCap)
		copy(agg.Children, g.members[:childCap])

		out = append(out, agg)
	}

	return out
}

func sortProcessItems(items []ProcessItem, sortKey string) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		va, vb := sortMetricValue(a, sortKey), sortMetricValue(b, sortKey)
		if va != vb {
			return va > vb
		}
		// Secondary tie-breakers for stable, sensible ordering.
		if sortKey == "gpu" && a.VRAMMB != b.VRAMMB {
			return a.VRAMMB > b.VRAMMB
		}
		if sortKey == "vram" && a.GPUPct != b.GPUPct {
			return a.GPUPct > b.GPUPct
		}
		if a.CPUPct != b.CPUPct {
			return a.CPUPct > b.CPUPct
		}
		if a.RAMMB != b.RAMMB {
			return a.RAMMB > b.RAMMB
		}
		an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if an != bn {
			return an < bn
		}
		return a.PID < b.PID
	})
}

var protectedProcessNames = map[string]bool{
	"system":             true,
	"registry":           true,
	"memory compression": true,
	"secure system":      true,
	"smss.exe":           true,
	"csrss.exe":          true,
	"wininit.exe":        true,
	"winlogon.exe":       true,
	"services.exe":       true,
	"lsass.exe":          true,
	"svchost.exe":        true,
	"dwm.exe":            true,
	"fontdrvhost.exe":    true,
	"ntoskrnl.exe":       true,
	"audiodg.exe":        true,
	"explorer.exe":       true,
	"sihost.exe":         true,
	"taskhostw.exe":      true,
	"sidecenter-pc.exe":  true,
}

func isProtectedProcess(pid uint32, name string, selfPID uint32) bool {
	if pid == 0 || pid == 4 || pid == selfPID {
		return true
	}
	return protectedProcessNames[strings.ToLower(strings.TrimSpace(name))]
}

func parseGPUPIDPrefix(inst string) (uint32, bool) {
	low := strings.ToLower(inst)
	if !strings.HasPrefix(low, "pid_") {
		return 0, false
	}
	rest := low[4:]
	end := strings.IndexByte(rest, '_')
	if end <= 0 {
		return 0, false
	}
	v, err := strconv.ParseUint(rest[:end], 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func parseGPUEngineInstance(inst string) (pid uint32, luid string, family string, ok bool) {
	low := strings.ToLower(inst)
	pid, ok = parseGPUPIDPrefix(low)
	if !ok {
		return 0, "", "", false
	}
	if idx := strings.Index(low, "_luid_"); idx >= 0 {
		sub := low[idx+6:]
		if end := strings.Index(sub, "_phys_"); end > 0 {
			luid = sub[:end]
		}
	}
	if idx := strings.Index(low, "_engtype_"); idx >= 0 {
		family = normalizeGPUEngineLabel(low[idx+9:])
	}
	return pid, luid, family, true
}

func normalizeGPUEngineLabel(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	switch {
	case s == "" || s == "other":
		return ""
	case s == "3d" || strings.HasPrefix(s, "3d "):
		return "3D"
	case strings.Contains(s, "decode"):
		return "Video Dec"
	case strings.Contains(s, "encode"):
		return "Video Enc"
	case strings.Contains(s, "video"):
		return "Video"
	case strings.Contains(s, "compute"):
		return "Compute"
	case strings.Contains(s, "copy"):
		return "Copy"
	case strings.Contains(s, "vr"):
		return "VR"
	default:
		if len(s) > 12 {
			s = s[:12]
		}
		return strings.ToUpper(s[:1]) + s[1:]
	}
}

// foregroundProcessName returns the executable basename of the current foreground window.
func foregroundProcessName() string {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return ""
	}
	var pid uint32
	procGetWindowThreadPID.Call(fg, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	path := queryProcessImagePath(pid)
	if path == "" {
		return ""
	}
	return filepath.Base(path)
}

// Package-level EnumWindows callback allocated once to avoid exhausting Go's fixed callback table.
var (
	enumWinMu      sync.Mutex
	enumWinMode    int // 1 = collect visible PIDs, 2 = find first HWND in filter
	enumWinPIDSet  map[uint32]bool
	enumWinFoundHW uintptr
	enumWinCB      = syscall.NewCallback(enumWindowsHandler)
)

func enumWindowsHandler(hwnd uintptr, _ uintptr) uintptr {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	var titleBuf [64]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
	if n == 0 {
		return 1
	}
	var pid uint32
	procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return 1
	}
	if enumWinMode == 1 {
		enumWinPIDSet[pid] = true
		return 1
	}
	if enumWinMode == 2 && enumWinPIDSet[pid] {
		enumWinFoundHW = hwnd
		return 0 // stop enumeration
	}
	return 1
}

func visibleWindowPIDSet() map[uint32]bool {
	enumWinMu.Lock()
	defer enumWinMu.Unlock()
	out := make(map[uint32]bool, 32)
	enumWinMode = 1
	enumWinPIDSet = out
	enumWinFoundHW = 0
	procEnumWindows.Call(enumWinCB, 0)
	enumWinPIDSet = nil
	enumWinMode = 0
	return out
}

func findVisibleWindowForPIDs(pids map[uint32]bool) uintptr {
	if len(pids) == 0 {
		return 0
	}
	enumWinMu.Lock()
	defer enumWinMu.Unlock()
	enumWinMode = 2
	enumWinPIDSet = pids
	enumWinFoundHW = 0
	procEnumWindows.Call(enumWinCB, 0)
	hw := enumWinFoundHW
	enumWinPIDSet = nil
	enumWinMode = 0
	return hw
}

func bringWindowToFront(hwnd uintptr) {
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}

	fg, _, _ := procGetForegroundWindow.Call()
	fgThread, _, _ := procGetWindowThreadPID.Call(fg, 0)
	targetThread, _, _ := procGetWindowThreadPID.Call(hwnd, 0)
	curThread := uintptr(windows.GetCurrentThreadId())

	if fgThread != 0 && fgThread != curThread {
		procAttachThreadInput.Call(curThread, fgThread, 1)
		defer procAttachThreadInput.Call(curThread, fgThread, 0)
	}
	if targetThread != 0 && targetThread != curThread {
		procAttachThreadInput.Call(curThread, targetThread, 1)
		defer procAttachThreadInput.Call(curThread, targetThread, 0)
	}

	procBringWindowToTop.Call(hwnd)
	procSetForegroundWindow.Call(hwnd)
}
