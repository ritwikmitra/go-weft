package protovalidate

import (
	"cmp"
	"slices"
	"testing"

	"github.com/ritwikmitra/go-weft/validate"
	"github.com/ritwikmitra/go-weft/validate/protovalidate/internal/testpb"
)

func sorted(vs []validate.Violation) []validate.Violation {
	return slices.SortedFunc(slices.Values(vs), func(a, b validate.Violation) int {
		return cmp.Or(cmp.Compare(a.RuleID, b.RuleID), cmp.Compare(a.Field, b.Field))
	})
}

var signUps = map[string]*testpb.SignUpRequest{
	"valid":     {Name: "ada", Age: 36, Tags: []string{"a", "b"}, Role: testpb.Role_ROLE_ADMIN, Id: "123e4567-e89b-12d3-a456-426614174000"},
	"empty":     {},
	"too old":   {Name: "ada", Age: 151, Id: "123e4567-e89b-12d3-a456-426614174000"},
	"bad tags":  {Name: "ada", Tags: []string{"a", "a", "", "b", "c", "d"}, Id: "x"},
	"bad role":  {Name: "ada", Role: 9, Id: "123e4567-e89b-12d3-a456-426614174000"},
	"long name": {Name: string(make([]rune, 65)), Id: "123e4567-e89b-12d3-a456-426614174000"},
}

// TestGeneratedMatchesProtovalidate checks that weft's generated checks
// report exactly what protovalidate reports.
func TestGeneratedMatchesProtovalidate(t *testing.T) {
	for name, msg := range signUps {
		t.Run(name, func(t *testing.T) {
			want, err := Engine().Check(msg)
			if err != nil {
				t.Fatal(err)
			}
			if got := msg.ValidateWeft(); !slices.Equal(sorted(got), sorted(want)) {
				t.Fatalf("generated %+v\nprotovalidate %+v", sorted(got), sorted(want))
			}
		})
	}
}

func BenchmarkValid(b *testing.B) {
	msg := signUps["valid"]
	b.Run("generated", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if vs := msg.ValidateWeft(); vs != nil {
				b.Fatal(vs)
			}
		}
	})
	b.Run("protovalidate", func(b *testing.B) {
		e := Engine()
		b.ReportAllocs()
		for b.Loop() {
			if vs, _ := e.Check(msg); vs != nil {
				b.Fatal(vs)
			}
		}
	})
}

func BenchmarkInvalid(b *testing.B) {
	msg := signUps["bad tags"]
	b.Run("generated", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = msg.ValidateWeft()
		}
	})
	b.Run("protovalidate", func(b *testing.B) {
		e := Engine()
		b.ReportAllocs()
		for b.Loop() {
			_, _ = e.Check(msg)
		}
	})
}
