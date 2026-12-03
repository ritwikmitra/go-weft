package containers

import (
	"net"
	"net/url"
	"strings"
	"testing"
	"time"
)

// hostPort extracts host:port from a URL, a DSN's tcp(...) part, or a
// bare broker address.
func hostPort(addr string) string {
	if i := strings.Index(addr, "tcp("); i >= 0 {
		return addr[i+4 : strings.Index(addr, ")")]
	}
	if u, err := url.Parse(addr); err == nil && u.Host != "" {
		return u.Host
	}
	return addr
}

func TestServersAcceptConnections(t *testing.T) {
	for name, start := range map[string]func(*testing.T) string{
		"postgres": Postgres, "mysql": MySQL, "valkey": Redis, "nats": NATS, "kafka": Kafka,
	} {
		t.Run(name, func(t *testing.T) {
			addr := start(t)
			conn, err := net.DialTimeout("tcp", hostPort(addr), 5*time.Second)
			if err != nil {
				t.Fatalf("%s at %s: %v", name, addr, err)
			}
			_ = conn.Close()
			if again := start(t); again != addr {
				t.Fatalf("second call started another server: %s, then %s", addr, again)
			}
		})
	}
}

func TestVariableOverrides(t *testing.T) {
	t.Setenv("WEFT_TEST_REDIS_URL", "redis://example:6379/0")
	if got := Redis(t); got != "redis://example:6379/0" {
		t.Fatalf("Redis = %q, want the variable's value", got)
	}
}
