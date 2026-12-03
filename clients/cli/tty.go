//go:build linux || darwin

package main

import (
	"os"
	"syscall"
	"unsafe"
)

func termios(fd uintptr, req uintptr, t *syscall.Termios) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(t))); e != 0 {
		return e
	}
	return nil
}

func isTerminal(f *os.File) bool {
	var t syscall.Termios
	return termios(f.Fd(), ioctlGetTermios, &t) == nil
}

// readHidden reads a line from the terminal without showing it.
func readHidden(tty *os.File) (string, error) {
	var old syscall.Termios
	if err := termios(tty.Fd(), ioctlGetTermios, &old); err != nil {
		return readLine(tty)
	}
	quiet := old
	quiet.Lflag &^= syscall.ECHO
	quiet.Lflag |= syscall.ICANON | syscall.ECHONL
	if err := termios(tty.Fd(), ioctlSetTermios, &quiet); err != nil {
		return readLine(tty)
	}
	defer termios(tty.Fd(), ioctlSetTermios, &old) //nolint:errcheck // best effort
	return readLine(tty)
}
