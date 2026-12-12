package telemetry

import (
	"math"
	"runtime"
	"sync"
	"time"
)

type HostMetrics struct {
	MeasuredAt     time.Time `json:"measured_at"`
	UptimeSeconds  int64     `json:"uptime_seconds"`
	OS             string    `json:"os"`
	Arch           string    `json:"arch"`
	NumCPU         int       `json:"num_cpu"`
	CPUPercent     *float64  `json:"cpu_percent,omitempty"`
	MemoryRSSBytes uint64    `json:"memory_rss_bytes,omitempty"`
	HeapAllocBytes uint64    `json:"heap_alloc_bytes"`
	HeapSysBytes   uint64    `json:"heap_sys_bytes"`
	SysBytes       uint64    `json:"sys_bytes"`
	Goroutines     int       `json:"goroutines"`
	DatabaseDriver string    `json:"database_driver,omitempty"`
}

type Sampler struct {
	startedAt time.Time
	dbDriver  string
	mu        sync.Mutex
	hasPrev   bool
	prevWall  time.Time
	prevCPU   time.Duration
}

func New(startedAt time.Time, dbDriver string) *Sampler {
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	if dbDriver == "" {
		dbDriver = "sqlite"
	}
	s := &Sampler{startedAt: startedAt, dbDriver: dbDriver}
	if cpu, ok := processCPUTime(); ok {
		s.hasPrev = true
		s.prevWall = time.Now()
		s.prevCPU = cpu
	}
	return s
}

func (s *Sampler) Sample() HostMetrics {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	now := time.Now().UTC()
	numCPU := runtime.NumCPU()
	if numCPU < 1 {
		numCPU = 1
	}

	rss, _ := processRSSBytes()
	var cpuPct *float64
	if cpuNow, ok := processCPUTime(); ok {
		s.mu.Lock()
		if s.hasPrev {
			wallDelta := now.Sub(s.prevWall)
			cpuDelta := cpuNow - s.prevCPU
			if wallDelta >= 200*time.Millisecond && cpuDelta >= 0 {
				pct := (float64(cpuDelta) / (float64(wallDelta) * float64(numCPU))) * 100.0
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
				rounded := math.Round(pct*100) / 100
				cpuPct = &rounded
				s.prevWall = now
				s.prevCPU = cpuNow
			}
		} else {
			s.hasPrev = true
			s.prevWall = now
			s.prevCPU = cpuNow
		}
		s.mu.Unlock()
	}

	uptime := int64(now.Sub(s.startedAt).Seconds())
	if uptime < 0 {
		uptime = 0
	}

	return HostMetrics{
		MeasuredAt:     now,
		UptimeSeconds:  uptime,
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		NumCPU:         numCPU,
		CPUPercent:     cpuPct,
		MemoryRSSBytes: rss,
		HeapAllocBytes: mem.HeapAlloc,
		HeapSysBytes:   mem.HeapSys,
		SysBytes:       mem.Sys,
		Goroutines:     runtime.NumGoroutine(),
		DatabaseDriver: s.dbDriver,
	}
}
