package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// row is one benchmark's comparison in one unit.
type row struct {
	pkg, name, unit string
	delta           float64 // percent, + is an increase
	significant     bool    // benchstat printed a delta rather than "~"
}

func (r row) String() string {
	return fmt.Sprintf("%s %s %s %+.2f%%", r.pkg, r.name, r.unit, r.delta)
}

// parse reads benchstat's CSV: "pkg:" lines start a package, a header row
// (",unit,CI,unit,CI,vs base,P") starts a unit, and every other row with
// seven columns compares one benchmark. Geomean rows and benchmarks
// missing on one side are skipped.
func parse(in io.Reader) ([]row, error) {
	r := csv.NewReader(in)
	r.FieldsPerRecord = -1
	var rows []row
	pkg, unit := "", ""
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		switch {
		case len(rec) == 1 && strings.HasPrefix(rec[0], "pkg: "):
			pkg = strings.TrimPrefix(rec[0], "pkg: ")
		case len(rec) == 7 && rec[0] == "" && rec[5] == "vs base":
			unit = rec[1]
		case len(rec) == 7 && rec[0] != "" && rec[0] != "geomean" && unit != "":
			if c, ok := compared(rec); ok {
				rows = append(rows, row{pkg: pkg, name: rec[0], unit: unit, delta: c.delta, significant: c.significant})
			}
		}
	}
}

// compared reads the "vs base" column of a benchmark row: "~" (no
// significant change), a percent delta, or "?" when the base is zero (as
// for 0 → 1 allocs/op), which counts as an infinite increase if the P
// column is significant and the new value is higher.
func compared(rec []string) (row, bool) {
	vs := rec[5]
	switch {
	case rec[1] == "" || rec[3] == "" || vs == "":
		return row{}, false
	case vs == "~":
		return row{}, true
	case vs == "?":
		return fromZeroBase(rec)
	}
	d, err := strconv.ParseFloat(strings.TrimSuffix(vs, "%"), 64)
	if err != nil {
		return row{}, false
	}
	return row{delta: d, significant: true}, true
}

// significance is the p-value benchstat requires by default (-alpha).
const significance = 0.05

// fromZeroBase compares a row benchstat could not express as a percent.
func fromZeroBase(rec []string) (row, bool) {
	oldV, err1 := strconv.ParseFloat(rec[1], 64)
	newV, err2 := strconv.ParseFloat(rec[3], 64)
	var p float64
	_, err3 := fmt.Sscanf(rec[6], "p=%g", &p)
	if err1 != nil || err2 != nil || err3 != nil {
		return row{}, false
	}
	if p >= significance || newV <= oldV {
		return row{}, true
	}
	return row{delta: math.Inf(1), significant: true}, true
}

// regressions returns the significant rows whose increase exceeds the
// limit for their unit. Units without a limit (custom metrics) pass.
func regressions(rows []row, limits map[string]float64) []row {
	var bad []row
	for _, r := range rows {
		limit, gated := limits[r.unit]
		if gated && r.significant && r.delta > limit {
			bad = append(bad, r)
		}
	}
	return bad
}
