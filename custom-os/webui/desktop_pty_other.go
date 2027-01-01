//go:build !linux

package main

import (
	"fmt"
	"io"
	"os/exec"
)

type ptyHandle interface {
	io.ReadWriteCloser
	Resize(cols, rows uint16) error
}

func startPTYCommand(cmd *exec.Cmd, cols, rows uint16) (ptyHandle, error) {
	return nil, fmt.Errorf("PTY terminal is only supported on Linux")
}

func killProcessGroup(_ int) {}

func killProcessByPID(pid int, sigName string) error {
	return fmt.Errorf("process kill not supported on this OS")
}
