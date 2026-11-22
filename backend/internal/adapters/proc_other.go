//go:build !windows

package adapters

import "os/exec"

func configureHiddenProc(cmd *exec.Cmd) {}
