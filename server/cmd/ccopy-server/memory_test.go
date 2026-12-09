package main

import (
	"errors"
	"math"
	"runtime/debug"
	"testing"
)

func TestFitMemory(t *testing.T) {
	defer debug.SetMemoryLimit(math.MaxInt64)
	files := func(m map[string]string) func(string) ([]byte, error) {
		return func(f string) ([]byte, error) {
			if v, ok := m[f]; ok {
				return []byte(v), nil
			}
			return nil, errors.New("no such file")
		}
	}
	for _, c := range []struct {
		env   string
		files map[string]string
		want  int64
	}{
		{"", map[string]string{"/sys/fs/cgroup/memory.max": "268435456\n"}, 268435456 / 10 * 9},
		{"", map[string]string{"/sys/fs/cgroup/memory.max": "max\n"}, 0},
		{"", map[string]string{"/sys/fs/cgroup/memory/memory.limit_in_bytes": "268435456\n"}, 268435456 / 10 * 9},
		{"", map[string]string{"/sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712\n"}, 0},
		{"", nil, 0},
		{"200MiB", map[string]string{"/sys/fs/cgroup/memory.max": "268435456\n"}, 0},
	} {
		if got := fitMemory(c.env, files(c.files)); got != c.want {
			t.Errorf("%q %v: %d, want %d", c.env, c.files, got, c.want)
		}
	}
}
