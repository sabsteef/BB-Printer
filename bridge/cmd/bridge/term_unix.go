//go:build linux || darwin

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// isTerminal reports whether f is a terminal.
func isTerminal(f *os.File) bool {
	var t syscall.Termios
	return ioctl(f.Fd(), getTermios, &t) == nil
}

// withoutEcho runs fn with terminal echo disabled on f and restores the old mode afterwards.
func withoutEcho(f *os.File, fn func() error) error {
	var old syscall.Termios
	if err := ioctl(f.Fd(), getTermios, &old); err != nil {
		return err
	}
	quiet := old
	quiet.Lflag &^= syscall.ECHO
	if err := ioctl(f.Fd(), setTermios, &quiet); err != nil {
		return err
	}
	defer func() { _ = ioctl(f.Fd(), setTermios, &old) }()
	return fn()
}

func ioctl(fd, req uintptr, t *syscall.Termios) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(t))); errno != 0 {
		return errno
	}
	return nil
}
