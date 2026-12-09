package main

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Ctrl-C at a hidden prompt puts the terminal back as it was (showing what's
// typed), and ends ccopy as Ctrl-C does: 130.
func TestCtrlCAtAHiddenPrompt(t *testing.T) {
	if pts := os.Getenv("CCOPY_TEST_PTS"); pts != "" { // the ccopy that asks
		tty, err := os.OpenFile(pts, os.O_RDWR|syscall.O_NOCTTY, 0)
		if err != nil {
			os.Exit(2)
		}
		readHidden(tty)
		os.Exit(0)
	}

	// A terminal of its own: the pseudo-terminal's two ends.
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer ptmx.Close()
	var unlock int32
	var n uint32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, ptmx.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		t.Skip(e)
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, ptmx.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		t.Skip(e)
	}
	pts := "/dev/pts/" + strconv.Itoa(int(n))
	tty, err := os.OpenFile(pts, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer tty.Close()
	echo := func() bool {
		var st syscall.Termios
		termios(tty.Fd(), ioctlGetTermios, &st)
		return st.Lflag&syscall.ECHO != 0
	}
	if !echo() {
		t.Fatal("a new terminal that doesn't show what's typed")
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestCtrlCAtAHiddenPrompt$")
	cmd.Env = append(os.Environ(), "CCOPY_TEST_PTS="+pts)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); echo(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			t.Fatal("the prompt never hid what's typed")
		}
	}
	cmd.Process.Signal(os.Interrupt)
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 130 {
		t.Errorf("ended with %v, want exit 130", err)
	}
	if !echo() {
		t.Error("the terminal doesn't show what's typed any more")
	}
}
