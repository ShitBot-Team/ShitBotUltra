//go:build !windows && !linux && !darwin

package telemetry

import "time"

func processCPUTime() (time.Duration, bool) { return 0, false }

func processRSSBytes() (uint64, bool) { return 0, false }
