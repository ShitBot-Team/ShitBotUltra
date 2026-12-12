package telemetry

import (
	"testing"
	"time"
)

func TestSamplerSample(t *testing.T) {
	s := New(time.Now().Add(-5*time.Second), "postgres")
	time.Sleep(250 * time.Millisecond)
	m := s.Sample()
	if m.DatabaseDriver != "postgres" {
		t.Fatalf("DatabaseDriver = %q, want postgres", m.DatabaseDriver)
	}
	if m.HeapAllocBytes == 0 || m.Goroutines < 1 || m.NumCPU < 1 {
		t.Fatalf("unexpected sample metrics: %+v", m)
	}
	if m.UptimeSeconds < 4 {
		t.Fatalf("UptimeSeconds = %d, want >= 4", m.UptimeSeconds)
	}
}
