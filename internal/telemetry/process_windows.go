//go:build windows

package telemetry

import (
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

func processCPUTime() (time.Duration, bool) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user); err != nil {
		return 0, false
	}
	return time.Duration(kernel.Nanoseconds() + user.Nanoseconds()), true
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
