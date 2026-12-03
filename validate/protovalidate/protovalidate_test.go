package protovalidate

import (
	"context"
	"errors"
	"strings"
	"testing"

	pv "buf.build/go/protovalidate"
	"google.golang.org/protobuf/proto"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/validate"
	"github.com/ritwikmitra/go-weft/validate/protovalidate/internal/testpb"
)

func reached(context.Context, any) (any, error) { return "ok", nil }

func call(e validate.Engine, req any) (any, error) {
	return validate.Middleware(validate.Plan{Engine: e})(reached)(context.Background(), req)
}

func TestValidRequestReachesHandler(t *testing.T) {
	got, err := call(Engine(), &testpb.CreateUserRequest{Name: "ada", Email: "ada@example.com", Age: 36})
	if err != nil || got != "ok" {
		t.Fatalf("got %v, %v; want the handler's reply", got, err)
	}
}

func TestViolations(t *testing.T) {
	vs, err := Engine().Check(&testpb.CreateUserRequest{Name: "", Email: "not-an-email", Age: 151})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]validate.Violation{}
	for _, v := range vs {
		ids[v.RuleID] = v
	}
	if ids["string.email"].Field != "email" || ids["string.min_len"].Rule != "string.min_len" || ids["int32.gte_lte"].Rule != "int32.gte" {
		t.Fatalf("violations = %+v", vs)
	}
}

func TestMessageRuleViolation(t *testing.T) {
	_, err := call(Engine(), &testpb.CreateUserRequest{Name: "a@example.com", Email: "a@example.com"})
	var werr *weft.Error
	if !errors.As(err, &werr) || werr.Metadata["(message)"] != "name must differ from email" {
		t.Fatalf("err = %v, want the message rule's violation", err)
	}
}

func TestNonProtoPasses(t *testing.T) {
	if vs, err := Engine().Check(struct{}{}); vs != nil || err != nil {
		t.Fatalf("got %v, %v", vs, err)
	}
}

// brokenValidator stands in for a rule that cannot be evaluated.
type brokenValidator struct{}

func (brokenValidator) Validate(proto.Message, ...pv.ValidationOption) error {
	return &pv.RuntimeError{}
}

func TestEvaluationFailureIsInternal(t *testing.T) {
	_, err := call(EngineWith(brokenValidator{}), &testpb.CreateUserRequest{})
	var werr *weft.Error
	if !errors.As(err, &werr) || werr.Code != weft.CodeInternal || !strings.Contains(werr.Message, "WEFT2302") {
		t.Fatalf("err = %v, want INTERNAL WEFT2302", err)
	}
}

func BenchmarkEngine(b *testing.B) {
	e := Engine()
	valid := &testpb.CreateUserRequest{Name: "ada", Email: "ada@example.com", Age: 36}
	b.ReportAllocs()
	for b.Loop() {
		if vs, err := e.Check(valid); err != nil || vs != nil {
			b.Fatal(vs, err)
		}
	}
}
