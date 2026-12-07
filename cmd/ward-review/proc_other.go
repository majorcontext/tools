//go:build !unix

package main

import "os/exec"

func stopGently(*exec.Cmd) {}
