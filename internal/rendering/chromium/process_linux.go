//go:build linux

package chromium

import (
	"os/exec"
	"syscall"
)

func applyPlatformProcessOptions(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// Ensure the headless browser dies if the Core parent process exits unexpectedly.
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}
