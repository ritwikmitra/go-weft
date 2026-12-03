package validate

import (
	"math"
	"regexp"
	"testing"
)

func TestUnique(t *testing.T) {
	long := make([]int, 40)
	for i := range long {
		long[i] = i
	}
	for name, tc := range map[string]struct {
		ok   bool
		list func() bool
	}{
		"empty":          {true, func() bool { return Unique([]string{}) }},
		"distinct":       {true, func() bool { return Unique([]string{"a", "b"}) }},
		"duplicate":      {false, func() bool { return Unique([]string{"a", "b", "a"}) }},
		"NaN differs":    {true, func() bool { return Unique([]float64{math.NaN(), math.NaN()}) }},
		"zero equals -0": {false, func() bool { return Unique([]float64{0, math.Copysign(0, -1)}) }},
		"long distinct":  {true, func() bool { return Unique(long) }},
		"long duplicate": {false, func() bool { return Unique(append(long, 7)) }},
		"bytes":          {false, func() bool { return UniqueBytes([][]byte{[]byte("x"), []byte("x")}) }},
	} {
		if got := tc.list(); got != tc.ok {
			t.Errorf("%s: Unique = %v, want %v", name, got, tc.ok)
		}
	}
}

// The patterns protovalidate checks uuid and tuuid with.
var (
	uuidPattern  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	tuuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

func TestUUIDFormatsMatchProtovalidate(t *testing.T) {
	for _, s := range []string{
		"123e4567-e89b-12d3-a456-426614174000", "123E4567-E89B-12D3-A456-426614174000",
		"123e4567e89b12d3a456426614174000", "123e4567-e89b-12d3-a456-42661417400", "123e4567-e89b-12d3-a456_426614174000",
		"g23e4567-e89b-12d3-a456-426614174000", "", "123e4567-e89b-12d3-a456-4266141740000",
	} {
		if IsUUID(s) != uuidPattern.MatchString(s) || IsTUUID(s) != tuuidPattern.MatchString(s) {
			t.Errorf("%q: IsUUID %v IsTUUID %v, patterns %v %v", s, IsUUID(s), IsTUUID(s), uuidPattern.MatchString(s), tuuidPattern.MatchString(s))
		}
	}
}

func FuzzUUIDFormats(f *testing.F) {
	f.Add("123e4567-e89b-12d3-a456-426614174000")
	f.Add("123e4567e89b12d3a456426614174000")
	f.Fuzz(func(t *testing.T, s string) {
		if IsUUID(s) != uuidPattern.MatchString(s) || IsTUUID(s) != tuuidPattern.MatchString(s) {
			t.Fatalf("%q differs from protovalidate's pattern", s)
		}
	})
}
