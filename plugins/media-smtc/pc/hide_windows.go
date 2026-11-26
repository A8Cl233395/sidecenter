//go:build windows

package pc

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

func hideChildWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
