//go:build windows

package adapters

import (
	"os/exec"
	"syscall"
)

func configureHiddenProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
