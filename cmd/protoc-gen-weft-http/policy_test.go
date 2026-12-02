package main

import (
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func TestResolve(t *testing.T) {
	svc := &rawPolicy{timeout: "2s", rateLimit: 100, critical: ptr(true)}
	own := &rawPolicy{timeout: "300ms", idempotent: ptr(false), critical: ptr(false), maxConcurrency: 8}
	p, err := resolve(svc, own, true)
	if err != nil {
		t.Fatal(err)
	}
	want := policy{timeout: 300 * time.Millisecond, idempotent: false, rateLimit: 100, maxConcurrency: 8, critical: false}
	if p != want {
		t.Fatalf("got %+v, want %+v", p, want)
	}
	if p, _ := resolve(nil, nil, true); !p.idempotent {
		t.Fatal("GET method not idempotent by default")
	}
	for _, bad := range []*rawPolicy{{timeout: "soon"}, {timeout: "-1s"}, {rateLimit: -3}} {
		if _, err := resolve(nil, bad, false); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
