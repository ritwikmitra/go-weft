package validate_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/validate"
)

// checked stands in for a message with generated checks.
type checked struct{ vs []validate.Violation }

func (c checked) ValidateWeft() []validate.Violation { return c.vs }

// engine stands in for protovalidate.
type engine struct {
	vs    []validate.Violation
	err   error
	calls int
}

func (e *engine) Check(any) ([]validate.Violation, error) {
	e.calls++
	return e.vs, e.err
}

func reached(context.Context, any) (any, error) { return "ok", nil }

func call(p validate.Plan, req any) (any, error) {
	return validate.Middleware(p)(reached)(context.Background(), req)
}

func werror(t *testing.T, err error) *weft.Error {
	t.Helper()
	var werr *weft.Error
	if !errors.As(err, &werr) {
		t.Fatalf("err = %v, want a weft error", err)
	}
	return werr
}

func TestGeneratedChecks(t *testing.T) {
	if got, err := call(validate.Plan{}, checked{}); err != nil || got != "ok" {
		t.Fatalf("valid request: %v, %v", got, err)
	}
	vs := []validate.Violation{
		{Field: "name", RuleID: "string.min_len", Message: "must be at least 1 characters"},
		{RuleID: "message.oneof", Message: "only one of a, b can be set"},
	}
	werr := werror(t, func() error { _, err := call(validate.Plan{}, checked{vs}); return err }())
	if werr.Code != weft.CodeInvalidArgument || werr.Metadata["name"] != "must be at least 1 characters" ||
		werr.Metadata["(message)"] == "" || !strings.Contains(werr.Message, "WEFT2301") {
		t.Fatalf("error = %+v", werr)
	}
}

func TestEngineForMessagesWithoutChecks(t *testing.T) {
	e := &engine{vs: []validate.Violation{{Field: "email", RuleID: "string.email", Message: "must be a valid email address"}}}
	p := validate.Plan{Engine: e}
	if _, err := call(p, struct{}{}); werror(t, err).Metadata["email"] == "" {
		t.Fatalf("engine violation not reported: %v", err)
	}
	if _, err := call(p, checked{}); err != nil || e.calls != 1 {
		t.Fatalf("a message with generated checks went to the engine (calls %d, %v)", e.calls, err)
	}
}

func TestEngineFailureIsInternal(t *testing.T) {
	_, err := call(validate.Plan{Engine: &engine{err: errors.New("bad CEL")}}, struct{}{})
	if werr := werror(t, err); werr.Code != weft.CodeInternal || !strings.Contains(werr.Message, "WEFT2302") {
		t.Fatalf("error = %+v", werr)
	}
}

func TestNoChecksNoEnginePasses(t *testing.T) {
	if got, err := call(validate.Plan{}, struct{ Name string }{}); err != nil || got != "ok" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func BenchmarkGeneratedPath(b *testing.B) {
	next := validate.Middleware(validate.Plan{})(reached)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := next(ctx, checked{}); err != nil {
			b.Fatal(err)
		}
	}
}
