// Package memlimit reads the memory limit of the process's container.
package memlimit

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// noLimit is cgroup v1's value for "unlimited" (rounded to the page size).
const noLimit = 1 << 62

// FromCgroup returns the memory limit in bytes set on the cgroup mounted
// at root (normally /sys/fs/cgroup): memory.max for cgroup v2, else
// memory/memory.limit_in_bytes for v1. It returns false when there is no
// limit or no cgroup (outside Linux containers).
func FromCgroup(root string) (int64, bool) {
	for _, file := range []string{"memory.max", "memory/memory.limit_in_bytes"} {
		b, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || v <= 0 || v >= noLimit { // "max" fails to parse
			return 0, false
		}
		return v, true
	}
	return 0, false
}
