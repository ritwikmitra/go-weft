package casbin_test

import (
	"context"
	"strings"
	"testing"

	"github.com/casbin/casbin/v3"
	"github.com/casbin/casbin/v3/model"

	"github.com/ritwikmitra/go-weft/authz"
	weftcasbin "github.com/ritwikmitra/go-weft/authz/casbin"
)

func enforcer(t *testing.T, text string) *casbin.SyncedEnforcer {
	t.Helper()
	m, err := model.NewModelFromString(text)
	if err != nil {
		t.Fatal(err)
	}
	e, err := casbin.NewSyncedEnforcer(m)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestRBAC(t *testing.T) {
	e := enforcer(t, weftcasbin.RBACModel)
	for _, p := range [][]string{{"admin", "/shop.v1.ShopService/*"}, {"reader", "/shop.v1.ShopService/Get*"}} {
		if _, err := e.AddPolicy(p[0], p[1]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.AddGroupingPolicy("alice", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddGroupingPolicy("bob", "reader"); err != nil {
		t.Fatal(err)
	}
	a, err := weftcasbin.New(e)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		sub, op string
		want    bool
	}{
		{"alice", "/shop.v1.ShopService/DeleteItem", true},
		{"bob", "/shop.v1.ShopService/GetItem", true},
		{"bob", "/shop.v1.ShopService/DeleteItem", false},
		{"", "/shop.v1.ShopService/GetItem", false},
	}
	for _, c := range cases {
		if got, err := a.Allow(context.Background(), authz.Request{Subject: c.sub, Operation: c.op}); got != c.want || err != nil {
			t.Errorf("%s %s: %v %v, want %v", c.sub, c.op, got, err, c.want)
		}
	}
}

func TestRequestFromMessage(t *testing.T) {
	// Owners may act on their own tenant's resources (ABAC).
	e := enforcer(t, `[request_definition]
r = sub, tenant
[policy_definition]
p = sub, tenant
[policy_effect]
e = some(where (p.eft == allow))
[matchers]
m = r.sub == r.tenant
`)
	type order struct{ Tenant string }
	a, err := weftcasbin.New(e, weftcasbin.Request(func(r authz.Request) []any {
		tenant := ""
		if o, ok := r.Message.(*order); ok {
			tenant = o.Tenant
		}
		return []any{r.Subject, tenant}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.Allow(context.Background(), authz.Request{Subject: "acme", Message: &order{Tenant: "acme"}}); !ok {
		t.Fatal("own tenant refused")
	}
	if ok, _ := a.Allow(context.Background(), authz.Request{Subject: "acme", Message: &order{Tenant: "globex"}}); ok {
		t.Fatal("other tenant allowed")
	}
}

func TestModelMismatchFailsAtStartup(t *testing.T) {
	e := enforcer(t, strings.Replace(weftcasbin.RBACModel, "r = sub, op", "r = sub, op, act", 1))
	if _, err := weftcasbin.New(e); err == nil || !strings.Contains(err.Error(), "WEFT2003") {
		t.Fatalf("err = %v", err)
	}
}
