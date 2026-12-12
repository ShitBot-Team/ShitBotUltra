//go:build windows

package chromium

import (
	"os/exec"
	"syscall"
)

func applyPlatformProcessOptions(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}
