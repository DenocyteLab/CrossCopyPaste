//go:build linux || darwin

package main

import (
	"os"
	"os/signal"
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
	// Ctrl-C (or Ctrl-Z, Ctrl-\, a kill) would end ccopy without the deferred
	// restore below, and some shells leave the terminal as it is: not showing
	// what's typed. So they put it back first, then end ccopy with the status
	// the signal gives (130 for Ctrl-C).
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGTSTP, syscall.SIGQUIT)
	done := make(chan struct{})
	defer func() {
		signal.Stop(signals)
		close(done)
	}()
	go func() {
		select {
		case s := <-signals:
			termios(tty.Fd(), ioctlSetTermios, &old) //nolint:errcheck // best effort
			os.Stderr.WriteString("\n")              // after the prompt
			code := 1
			if n, ok := s.(syscall.Signal); ok {
				code = 128 + int(n)
			}
			os.Exit(code)
		case <-done:
		}
	}()
	if err := termios(tty.Fd(), ioctlSetTermios, &quiet); err != nil {
		return readLine(tty)
	}
	defer termios(tty.Fd(), ioctlSetTermios, &old) //nolint:errcheck // best effort
	return readLine(tty)
}
