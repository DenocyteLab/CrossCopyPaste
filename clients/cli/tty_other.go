//go:build !linux && !darwin

package main

import "os"

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// readHidden can't hide input here; it reads it as typed.
func readHidden(tty *os.File) (string, error) { return readLine(tty) }
