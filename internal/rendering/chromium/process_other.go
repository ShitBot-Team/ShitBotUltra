//go:build !windows && !linux

package chromium

import "os/exec"

func applyPlatformProcessOptions(*exec.Cmd) {}
