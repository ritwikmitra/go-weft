package shed

import (
	"math"
	"sync"
	"sync/atomic"
	"time"
)

var (
	cpuOnce  sync.Once
	cpuUsage atomic.Uint64 // math.Float64bits of the smoothed usage
)

// Usage returns the process's smoothed CPU usage as a fraction of the CPU
// it may use (GOMAXPROCS). The first call starts a background sampler that
// reads it every 250 ms; it returns 0 on platforms without a CPU clock.
func Usage() float64 {
	cpuOnce.Do(startSampler)
	return math.Float64frombits(cpuUsage.Load())
}

// startSampler updates cpuUsage every 250 ms, forever, with an
// exponentially smoothed share of GOMAXPROCS used since the last sample.
func startSampler() {
	go func() {
		const decay = 0.8 // weight of the previous value per sample
		prevCPU, prevWall := processCPU(), time.Now()
		var smooth float64
		for range time.Tick(250 * time.Millisecond) {
			c, w := processCPU(), time.Now()
			usage := float64(c-prevCPU) / (float64(w.Sub(prevWall)) * float64(procs()))
			prevCPU, prevWall = c, w
			smooth = smooth*decay + usage*(1-decay)
			cpuUsage.Store(math.Float64bits(smooth))
		}
	}()
}
