//go:build windows

package chromium

import (
	"os/exec"
	"testing"
)

func TestWindowsProcessHidesWindow(t *testing.T) {
	cmd := exec.Command("echo")
	applyPlatformProcessOptions(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow {
		t.Fatal("expected Windows HideWindow sysproc option")
	}
}
