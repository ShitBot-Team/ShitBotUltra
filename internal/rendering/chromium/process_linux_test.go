//go:build linux

package chromium

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestLinuxProcessSetsPdeathsig(t *testing.T) {
	cmd := exec.Command("echo")
	applyPlatformProcessOptions(cmd)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL {
		t.Fatal("expected Linux Pdeathsig=SIGKILL sysproc option")
	}
}
