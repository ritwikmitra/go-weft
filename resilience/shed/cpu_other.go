//go:build !unix

package shed

import "time"

// processCPU is not available here; usage reads as 0 and only the
// cool-down path can shed.
func processCPU() time.Duration { return 0 }

func procs() int { return 1 }
