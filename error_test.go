package weft_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/ritwikmitra/go-weft"
)

func TestFromError(t *testing.T) {
	cases := []struct {
		err  error
		code weft.Code
		http int
	}{
		{weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "no order"), weft.CodeNotFound, 404},
		{fmt.Errorf("wrapped: %w", weft.NewError(weft.CodeInvalidArgument, "", "bad")), weft.CodeInvalidArgument, 400},
		{context.DeadlineExceeded, weft.CodeDeadlineExceeded, 504},
		{context.Canceled, weft.CodeCanceled, 499},
		{errors.New("db exploded"), weft.CodeInternal, 500},
	}
	for _, c := range cases {
		e := weft.FromError(c.err)
		if e.Code != c.code || e.HTTPStatus() != c.http {
			t.Errorf("%v: got %s/%d, want %s/%d", c.err, e.Code, e.HTTPStatus(), c.code, c.http)
		}
	}
	if m := weft.FromError(errors.New("secret dsn")).Message; m != "internal error" {
		t.Errorf("internal error leaked message %q", m)
	}
}

func TestErrorJSONRoundTrip(t *testing.T) {
	in := weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "no order").WithMetadata("id", "42")
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"code":"NOT_FOUND","reason":"ORDER_NOT_FOUND","message":"no order","metadata":{"id":"42"}}`
	if string(b) != want {
		t.Fatalf("json = %s\nwant  %s", b, want)
	}
	var out weft.Error
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(&out, weft.NewError(weft.CodeNotFound, "ORDER_NOT_FOUND", "")) {
		t.Fatalf("round trip lost code/reason: %+v", out)
	}
}

func TestServerFault(t *testing.T) {
	faults := map[weft.Code]bool{
		weft.CodeUnknown: true, weft.CodeDeadlineExceeded: true, weft.CodeUnimplemented: true,
		weft.CodeInternal: true, weft.CodeUnavailable: true, weft.CodeDataLoss: true,
	}
	for c := weft.CodeOK; c <= weft.CodeUnauthenticated; c++ {
		if got := c.ServerFault(); got != faults[c] {
			t.Errorf("%s.ServerFault() = %v", c, got)
		}
	}
}
