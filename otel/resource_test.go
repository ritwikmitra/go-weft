package otel

import (
	"context"
	"strings"
	"testing"

	"github.com/ritwikmitra/go-weft"
)

// attrs returns the resource newResource builds, as key=value pairs.
func attrs(t *testing.T, app weft.Config) map[string]string {
	t.Helper()
	res, err := newResource(context.Background(), Config{}, app)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, kv := range res.Attributes() {
		out[string(kv.Key)] = kv.Value.String()
	}
	return out
}

func TestResourcePrecedence(t *testing.T) {
	got := attrs(t, weft.Config{Name: "orders"})
	if id := got["service.instance.id"]; id == "" || !strings.Contains(id, "-") {
		t.Fatalf("default service.instance.id %q", id)
	}
	// The environment beats the defaults; app config beats the environment.
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id=orders-7d9f-x2k4,weft.revision=7d9f,host.name=node-a")
	t.Setenv("OTEL_SERVICE_NAME", "from-env")
	got = attrs(t, weft.Config{Name: "orders"})
	for k, want := range map[string]string{"service.instance.id": "orders-7d9f-x2k4", "weft.revision": "7d9f", "host.name": "node-a", "service.name": "orders"} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
}
