package weft

import (
	"context"
	"log/slog"
	"os"
	"runtime/debug"

	"github.com/ritwikmitra/go-weft/internal/memlimit"
)

// cgroupRoot is where Linux mounts the process's cgroup.
const cgroupRoot = "/sys/fs/cgroup"

// setMemoryLimit sets the Go memory limit to MemoryLimitRatio of the
// container's memory limit and logs it. It does nothing when GOMEMLIMIT is
// set, the ratio is not positive or there is no container limit.
func (a *App) setMemoryLimit() {
	if os.Getenv("GOMEMLIMIT") != "" || a.cfg.MemoryLimitRatio <= 0 {
		return
	}
	limit, ok := memlimit.FromCgroup(cgroupRoot)
	if !ok {
		return
	}
	goLimit := int64(float64(limit) * min(a.cfg.MemoryLimitRatio, 1))
	debug.SetMemoryLimit(goLimit)
	a.logger.LogAttrs(context.Background(), slog.LevelInfo, "go memory limit set from the container limit",
		slog.Int64("container_bytes", limit), slog.Int64("go_bytes", goLimit))
}
