package main

import (
	"bufio"
	"os"
	"strings"
)

func readLine(f *os.File) (string, error) {
	line, err := bufio.NewReaderSize(f, 8192).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
