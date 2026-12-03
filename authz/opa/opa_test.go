package opa_test

import (
	"context"
	"strings"
	"testing"

	"github.com/open-policy-agent/opa/v1/rego"

	"github.com/ritwikmitra/go-weft/authz"
	"github.com/ritwikmitra/go-weft/authz/opa"
)

const policy = `package weft.authz

default allow := false

allow if input.subject == "admin"

allow if startswith(input.operation, "/shop.v1.ShopService/Get")

allow if input.tenant == input.subject
`

func TestPolicy(t *testing.T) {
	ctx := context.Background()
	a, err := opa.New(ctx, "data.weft.authz.allow", rego.Module("authz.rego", policy))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		sub, op string
		want    bool
	}{
		{"admin", "/shop.v1.ShopService/DeleteItem", true},
		{"bob", "/shop.v1.ShopService/GetItem", true},
		{"bob", "/shop.v1.ShopService/DeleteItem", false},
	}
	for _, c := range cases {
		if got, err := a.Allow(ctx, authz.Request{Subject: c.sub, Operation: c.op}); got != c.want || err != nil {
			t.Errorf("%s %s: %v %v, want %v", c.sub, c.op, got, err, c.want)
		}
	}
}

func TestInputFromMessage(t *testing.T) {
	ctx := context.Background()
	type order struct{ Tenant string }
	a, err := opa.New(ctx, "data.weft.authz.allow", rego.Module("authz.rego", policy))
	if err != nil {
		t.Fatal(err)
	}
	a.WithInput(func(r authz.Request) any {
		return map[string]any{"subject": r.Subject, "operation": r.Operation, "tenant": r.Message.(*order).Tenant}
	})
	if ok, _ := a.Allow(ctx, authz.Request{Subject: "acme", Operation: "/shop.v1.ShopService/Delete", Message: &order{Tenant: "acme"}}); !ok {
		t.Fatal("own tenant refused")
	}
	if ok, _ := a.Allow(ctx, authz.Request{Subject: "acme", Operation: "/shop.v1.ShopService/Delete", Message: &order{Tenant: "globex"}}); ok {
		t.Fatal("other tenant allowed")
	}
}

func TestSetupErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := opa.New(ctx, ""); err == nil || !strings.Contains(err.Error(), "WEFT2003") {
		t.Fatalf("empty query: %v", err)
	}
	if _, err := opa.New(ctx, "data.weft.authz.allow", rego.Module("bad.rego", "package weft.authz\nallow if {")); err == nil || !strings.Contains(err.Error(), "WEFT2003") {
		t.Fatalf("broken policy: %v", err)
	}
}

func TestUndefinedDenies(t *testing.T) {
	a, err := opa.New(context.Background(), "data.weft.authz.missing", rego.Module("authz.rego", policy))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := a.Allow(context.Background(), authz.Request{Subject: "admin"}); ok || err != nil {
		t.Fatalf("undefined rule allowed: %v %v", ok, err)
	}
}

func BenchmarkAllow(b *testing.B) {
	a, err := opa.New(context.Background(), "data.weft.authz.allow", rego.Module("authz.rego", policy))
	if err != nil {
		b.Fatal(err)
	}
	r := authz.Request{Subject: "bob", Operation: "/shop.v1.ShopService/GetItem"}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = a.Allow(context.Background(), r)
	}
}
