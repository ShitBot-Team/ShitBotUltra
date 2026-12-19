//go:build windows

package telemetry

import (
	"math"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

var (
	procK32GetMemoryInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")
	procPSAPIMemoryInfo  = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
)

func filetimeDuration(ft windows.Filetime) (time.Duration, bool) {
	ticks := uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
	const maxTicks = uint64(math.MaxInt64) / 100
	if ticks > maxTicks {
		return 0, false
	}
	return time.Duration(ticks * 100), true
}

func processCPUTime() (time.Duration, bool) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user); err != nil {
		return 0, false
	}
	k, ok := filetimeDuration(kernel)
	if !ok {
		return 0, false
	}
	u, ok := filetimeDuration(user)
	if !ok || u > math.MaxInt64-k {
		return 0, false
	}
	return k + u, true
}

func processRSSBytes() (uint64, bool) {
	var counters processMemoryCounters
	counters.cb = uint32(unsafe.Sizeof(counters))
	handle := uintptr(windows.CurrentProcess())

	if procK32GetMemoryInfo.Find() == nil {
		r1, _, _ := procK32GetMemoryInfo.Call(handle, uintptr(unsafe.Pointer(&counters)), uintptr(counters.cb))
		if r1 != 0 {
			return uint64(counters.workingSetSize), true
		}
	}
	if procPSAPIMemoryInfo.Find() == nil {
		r1, _, _ := procPSAPIMemoryInfo.Call(handle, uintptr(unsafe.Pointer(&counters)), uintptr(counters.cb))
		if r1 != 0 {
			return uint64(counters.workingSetSize), true
		}
	}
	return 0, false
}
