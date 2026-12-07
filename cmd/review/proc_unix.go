//go:build unix

package main

import (
	"os/exec"
	"syscall"
)

// killGroupOnCancel makes cancel kill the child and every process it started.
func killGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
