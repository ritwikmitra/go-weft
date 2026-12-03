package main

import (
	"os"
	"slices"
	"testing"
)

// testdata/benchstat.csv compares synthetic runs: Same is unchanged,
// Slower is 30% slower, Allocs goes from 0 to 1 allocation (16 B), Bytes
// from 100 to 120 B/op, Faster is twice as fast, Gone and New exist on
// one side only.
func TestRegressions(t *testing.T) {
	f, err := os.Open("testdata/benchstat.csv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	rows, err := parse(f)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range regressions(rows, map[string]float64{"sec/op": 15, "B/op": 10, "allocs/op": 0}) {
		got = append(got, r.name+" "+r.unit)
	}
	want := []string{"Slower-4 sec/op", "Allocs-4 B/op", "Bytes-4 B/op", "Allocs-4 allocs/op"}
	if !slices.Equal(got, want) {
		t.Fatalf("regressions = %q, want %q", got, want)
	}
	loose := regressions(rows, map[string]float64{"sec/op": 50, "B/op": 50, "allocs/op": 0})
	if len(loose) != 2 || loose[0].name != "Allocs-4" || loose[1].name != "Allocs-4" {
		t.Fatalf("with loose limits = %v, want only the new allocation (B/op and allocs/op)", loose)
	}
}
