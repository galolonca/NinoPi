//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"
)

const (
	ioctlTIOCGPTN   = 0x80045430
	ioctlTIOCSPTLCK = 0x40045431
	ioctlTIOCSWINSZ = 0x5414
)

type winsize struct {
	Rows uint16
	Cols uint16
	X    uint16
	Y    uint16
}

type ptyHandle interface {
	io.ReadWriteCloser
	Resize(cols, rows uint16) error
}

type linuxPTY struct {
	mu     sync.Mutex
	closed bool
	master *os.File
}

func (p *linuxPTY) Read(b []byte) (int, error)  { return p.master.Read(b) }
func (p *linuxPTY) Write(b []byte) (int, error) { return p.master.Write(b) }
func (p *linuxPTY) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	f := p.master
	p.mu.Unlock()
	return f.Close()
}

func (p *linuxPTY) Resize(cols, rows uint16) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	ws := winsize{Rows: rows, Cols: cols}
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, p.master.Fd(), ioctlTIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))
	if errno != 0 {
		return errno
	}
	return nil
}

func startPTYCommand(cmd *exec.Cmd, cols, rows uint16) (ptyHandle, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}

	var unlock int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), ioctlTIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		_ = master.Close()
		return nil, fmt.Errorf("unlock pty: %w", errno)
	}

	var ptyNum uint32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), ioctlTIOCGPTN, uintptr(unsafe.Pointer(&ptyNum))); errno != 0 {
		_ = master.Close()
		return nil, fmt.Errorf("query pty number: %w", errno)
	}

	slavePath := fmt.Sprintf("/dev/pts/%d", ptyNum)
	slave, err := os.OpenFile(slavePath, os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("open %s: %w", slavePath, err)
	}

	lp := &linuxPTY{master: master}
	_ = lp.Resize(cols, rows)

	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
	cmd.SysProcAttr.Setctty = true
	cmd.SysProcAttr.Ctty = 0

	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, err
	}
	_ = slave.Close()
	return lp, nil
}

func killProcessGroup(pid int) {
	if pid > 1 {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
}

func killProcessByPID(pid int, sigName string) error {
	sig := syscall.SIGTERM
	if sigName == "SIGKILL" || sigName == "KILL" {
		sig = syscall.SIGKILL
	}
	return syscall.Kill(pid, sig)
}
