package main

import (
	"log"
	"runtime/debug"
	"strconv"
	"strings"
)

// fitMemory keeps the server under its container's memory limit (Docker's
// --memory, Compose's mem_limit): Go then collects garbage harder as it gets
// close, instead of being stopped by the system. The largest clips need the
// most: a 16 MiB one about 210 MB while it passes through. A GOMEMLIMIT
// that's set wins.
func fitMemory(gomemlimit string, readFile func(string) ([]byte, error)) int64 {
	if gomemlimit != "" {
		return 0
	}
	for _, f := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		b, err := readFile(f)
		if err != nil {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || n <= 0 || n >= 1<<50 { // "max", or cgroup v1's "no limit"
			return 0
		}
		limit := n / 10 * 9
		debug.SetMemoryLimit(limit)
		log.Printf("Memory: %d MB at most, so the server keeps under %d MB", limit>>20, n>>20)
		return limit
	}
	return 0
}
