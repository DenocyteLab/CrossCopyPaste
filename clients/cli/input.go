package main

import (
	"os"
	"strings"
)

// readLine reads one line, a byte at a time, so it takes nothing after it: a
// next answer already typed or pasted stays for the next question.
func readLine(f *os.File) (string, error) {
	var line []byte
	one := make([]byte, 1)
	for {
		n, err := f.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				break
			}
			line = append(line, one[0])
		}
		if err != nil {
			if len(line) == 0 {
				return "", err
			}
			break
		}
	}
	return strings.TrimRight(string(line), "\r"), nil
}
