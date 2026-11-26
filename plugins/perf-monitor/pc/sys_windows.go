//go:build windows

package pc

import (
	"math"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modNtdll    = windows.NewLazySystemDLL("ntdll.dll")
	modKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	modPowrprof = windows.NewLazySystemDLL("powrprof.dll")
	modPdh      = windows.NewLazySystemDLL("pdh.dll")

	procNtQuerySystemInformation    = modNtdll.NewProc("NtQuerySystemInformation")
	procGlobalMemoryStatusEx        = modKernel32.NewProc("GlobalMemoryStatusEx")
	procCallNtPowerInformation      = modPowrprof.NewProc("CallNtPowerInformation")
	procPdhOpenQueryW               = modPdh.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounterW       = modPdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData         = modPdh.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterArray = modPdh.NewProc("PdhGetFormattedCounterArrayW")
	procPdhCloseQuery               = modPdh.NewProc("PdhCloseQuery")
)

const (
	systemProcessorPerformanceInformation = 8
	processorPowerInformationLevel        = 11

	pdhFmtDouble         = 0x00000200
	pdhFmtNocap100       = 0x00008000
	pdhMoreData          = 0x800007D2
	pdhCstatusValidData  = 0x00000000
	pdhCstatusNewData    = 0x00000001
)

type pdhFmtCounterValueItemW struct {
	Name        *uint16
	CStatus     uint32
	_           uint32
	DoubleValue float64
}

type systemProcessorPerformanceInfo struct {
	IdleTime       int64
	KernelTime     int64
	UserTime       int64
	DpcTime        int64
	InterruptTime  int64
	InterruptCount uint32
	_              uint32
}

type processorPowerInfo struct {
	Number           uint32
	MaxMhz           uint32
	CurrentMhz       uint32
	MhzLimit         uint32
	MaxIdleState     uint32
	CurrentIdleState uint32
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type sysSnapshot struct {
	CPUAvgPct    float64
	CPUMaxCore   float64
	CPUTempC     float64 // 0 if unavailable (Windows has no native Ryzen Tdie API)
	CPUAvgGHz    float64
	CPUMaxGHz    float64
	RAMUsedGB    float64
	RAMTotalGB   float64
}

type sysCollector struct {
	numCPU   int
	baseMhz  float64
	prevInfo []systemProcessorPerformanceInfo

	pdhQuery   uintptr
	pdhCounter uintptr
	pdhBuf     []byte
}

func newSysCollector() *sysCollector {
	n := runtime.NumCPU()
	if n < 1 {
		n = 1
	}
	sc := &sysCollector{numCPU: n}
	sc.prevInfo = sc.queryPerfInfo()
	sc.baseMhz = sc.queryBaseMhz()
	sc.initPDH()
	return sc
}

func (s *sysCollector) Close() {
	if s.pdhQuery != 0 {
		procPdhCloseQuery.Call(s.pdhQuery)
		s.pdhQuery = 0
		s.pdhCounter = 0
	}
}

func (s *sysCollector) queryBaseMhz() float64 {
	pwr := make([]processorPowerInfo, s.numCPU)
	if r, _, _ := procCallNtPowerInformation.Call(
		processorPowerInformationLevel,
		0, 0,
		uintptr(unsafe.Pointer(&pwr[0])),
		uintptr(len(pwr))*unsafe.Sizeof(pwr[0]),
	); r == 0 {
		for _, p := range pwr {
			if p.MaxMhz > 0 {
				return float64(p.MaxMhz)
			}
		}
	}
	return 0
}

func (s *sysCollector) initPDH() {
	if s.baseMhz <= 0 {
		return
	}
	var query uintptr
	if r, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&query))); r != 0 {
		return
	}
	path, err := windows.UTF16PtrFromString(`\Processor Information(*)\% Processor Performance`)
	if err != nil {
		procPdhCloseQuery.Call(query)
		return
	}
	var counter uintptr
	if r, _, _ := procPdhAddEnglishCounterW.Call(
		query,
		uintptr(unsafe.Pointer(path)),
		0,
		uintptr(unsafe.Pointer(&counter)),
	); r != 0 {
		procPdhCloseQuery.Call(query)
		return
	}
	// Prime baseline sample so the first Sample() call already has a valid delta.
	procPdhCollectQueryData.Call(query)
	s.pdhQuery = query
	s.pdhCounter = counter
}

func (s *sysCollector) samplePDHClock() (avgGHz, maxGHz float64, ok bool) {
	if s.pdhQuery == 0 || s.pdhCounter == 0 || s.baseMhz <= 0 {
		return 0, 0, false
	}
	if r, _, _ := procPdhCollectQueryData.Call(s.pdhQuery); r != 0 {
		return 0, 0, false
	}

	const fmtFlags = pdhFmtDouble | pdhFmtNocap100
	var bufSize uint32 = uint32(len(s.pdhBuf))
	var itemCount uint32

	var bufPtr uintptr
	if bufSize > 0 {
		bufPtr = uintptr(unsafe.Pointer(&s.pdhBuf[0]))
	}
	r, _, _ := procPdhGetFormattedCounterArray.Call(
		s.pdhCounter,
		fmtFlags,
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		bufPtr,
	)
	if r == pdhMoreData && bufSize > 0 {
		s.pdhBuf = make([]byte, bufSize)
		r, _, _ = procPdhGetFormattedCounterArray.Call(
			s.pdhCounter,
			fmtFlags,
			uintptr(unsafe.Pointer(&bufSize)),
			uintptr(unsafe.Pointer(&itemCount)),
			uintptr(unsafe.Pointer(&s.pdhBuf[0])),
		)
	}
	if r != 0 || itemCount == 0 || len(s.pdhBuf) == 0 {
		return 0, 0, false
	}

	items := unsafe.Slice((*pdhFmtCounterValueItemW)(unsafe.Pointer(&s.pdhBuf[0])), int(itemCount))
	sumGHz := 0.0
	cnt := 0
	for i := range items {
		it := &items[i]
		if it.CStatus != pdhCstatusValidData && it.CStatus != pdhCstatusNewData {
			continue
		}
		if it.Name == nil || it.DoubleValue <= 0 {
			continue
		}
		name := windows.UTF16PtrToString(it.Name)
		if strings.Contains(strings.ToLower(name), "_total") {
			continue
		}
		ghz := (s.baseMhz * it.DoubleValue / 100.0) / 1000.0
		sumGHz += ghz
		if ghz > maxGHz {
			maxGHz = ghz
		}
		cnt++
	}
	if cnt == 0 {
		return 0, 0, false
	}
	avgGHz = math.Round((sumGHz/float64(cnt))*100) / 100
	maxGHz = math.Round(maxGHz*100) / 100
	return avgGHz, maxGHz, true
}

func (s *sysCollector) queryPerfInfo() []systemProcessorPerformanceInfo {
	buf := make([]systemProcessorPerformanceInfo, s.numCPU)
	var retLen uint32
	r, _, _ := procNtQuerySystemInformation.Call(
		systemProcessorPerformanceInformation,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf))*unsafe.Sizeof(buf[0]),
		uintptr(unsafe.Pointer(&retLen)),
	)
	if r != 0 {
		return nil
	}
	count := int(retLen) / int(unsafe.Sizeof(buf[0]))
	if count > len(buf) {
		count = len(buf)
	}
	return buf[:count]
}

func (s *sysCollector) Sample() sysSnapshot {
	var snap sysSnapshot

	// 1. Per-core CPU usage -> Avg % and Max Single-Core %
	cur := s.queryPerfInfo()
	if len(cur) > 0 && len(cur) == len(s.prevInfo) {
		sumPct := 0.0
		maxPct := 0.0
		for i := range cur {
			dIdle := cur[i].IdleTime - s.prevInfo[i].IdleTime
			// KernelTime includes IdleTime on Windows
			dTotal := (cur[i].KernelTime - s.prevInfo[i].KernelTime) + (cur[i].UserTime - s.prevInfo[i].UserTime)
			if dTotal <= 0 {
				continue
			}
			busy := float64(dTotal-dIdle) / float64(dTotal) * 100.0
			if busy < 0 {
				busy = 0
			} else if busy > 100 {
				busy = 100
			}
			sumPct += busy
			if busy > maxPct {
				maxPct = busy
			}
		}
		snap.CPUAvgPct = math.Round(sumPct / float64(len(cur)))
		snap.CPUMaxCore = math.Round(maxPct)
	}
	if len(cur) > 0 {
		s.prevInfo = cur
	}

	// 2. Per-core dynamic CPU clock -> Avg GHz and Max GHz
	// Prefer PDH (% Processor Performance * base MHz) for real dynamic/boost clocks;
	// fall back to CallNtPowerInformation if PDH is unavailable.
	if avgGHz, maxGHz, ok := s.samplePDHClock(); ok {
		snap.CPUAvgGHz = avgGHz
		snap.CPUMaxGHz = maxGHz
	} else {
		pwr := make([]processorPowerInfo, s.numCPU)
		if r, _, _ := procCallNtPowerInformation.Call(
			processorPowerInformationLevel,
			0, 0,
			uintptr(unsafe.Pointer(&pwr[0])),
			uintptr(len(pwr))*unsafe.Sizeof(pwr[0]),
		); r == 0 {
			sumMhz := 0.0
			maxMhz := 0.0
			cnt := 0
			for _, p := range pwr {
				if p.CurrentMhz > 0 {
					m := float64(p.CurrentMhz)
					sumMhz += m
					if m > maxMhz {
						maxMhz = m
					}
					cnt++
				}
			}
			if cnt > 0 {
				snap.CPUAvgGHz = math.Round((sumMhz/float64(cnt)/1000.0)*100) / 100
				snap.CPUMaxGHz = math.Round((maxMhz/1000.0)*100) / 100
			}
		}
	}

	// 3. RAM Used / Total GB
	var mem memoryStatusEx
	mem.Length = uint32(unsafe.Sizeof(mem))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&mem))); r != 0 && mem.TotalPhys > 0 {
		const gib = 1024.0 * 1024.0 * 1024.0
		total := float64(mem.TotalPhys) / gib
		used := float64(mem.TotalPhys-mem.AvailPhys) / gib
		snap.RAMTotalGB = math.Round(total*10) / 10
		snap.RAMUsedGB = math.Round(used*10) / 10
	}

	return snap
}
