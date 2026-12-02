//go:build unix

package shed

import (
	"runtime"
	"syscall"
	"time"
)

// processCPU returns the user+system CPU time of the process.
func processCPU() time.Duration {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func procs() int { return runtime.GOMAXPROCS(0) }
