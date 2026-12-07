//go:build unix

package main

import (
	"os/exec"
	"syscall"
)

func stopGently(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
}
