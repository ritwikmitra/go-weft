// Command benchgate fails when benchstat reports a regression worth
// blocking a change for. It reads `benchstat -format csv old.txt new.txt`
// on stdin and exits 1 if, for any benchmark, benchstat found a
// statistically significant change (not "~") that is:
//
//   - sec/op slower by more than -time percent (default 15),
//   - B/op larger by more than -bytes percent (default 10), or
//   - allocs/op higher at all.
//
// Benchmarks only in one of the two files are ignored. It prints each
// regression and a line saying how many benchmarks it compared.
//
//	go run golang.org/x/perf/cmd/benchstat@<version> -format csv old.txt new.txt |
//		go run ./internal/benchgate -time 15
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	limits := map[string]float64{"allocs/op": 0}
	timePct := flag.Float64("time", 15, "largest sec/op increase in percent that passes")
	bytesPct := flag.Float64("bytes", 10, "largest B/op increase in percent that passes")
	flag.Parse()
	limits["sec/op"], limits["B/op"] = *timePct, *bytesPct

	rows, err := parse(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "benchgate:", err)
		os.Exit(2)
	}
	bad := regressions(rows, limits)
	for _, r := range bad {
		fmt.Println("REGRESSION", r)
	}
	fmt.Printf("benchgate: %d comparisons, %d regressions\n", len(rows), len(bad))
	if len(bad) > 0 {
		os.Exit(1)
	}
}
