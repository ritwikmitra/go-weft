// Package containers gives tests a real Postgres, MySQL, Valkey, NATS or
// Kafka with testcontainers-go, so `go test` needs no setup beyond Docker:
//
//	func TestOrders(t *testing.T) {
//		url := containers.Postgres(t)
//		pool, err := pgxpool.New(ctx, url)
//		...
//
// Each function returns the address in its WEFT_TEST_* variable when that
// is set (CI services, `weft dev up`), and otherwise starts a container,
// once per test binary: tests of a package share it, so each test must
// clean up the data it creates. testcontainers' reaper removes the
// containers when the test binary exits. Without the variable and without
// a Docker daemon, the test is skipped.
package containers

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Images, pinned to the versions `weft dev up` runs.
const (
	PostgresImage = "postgres:17-alpine"
	MySQLImage    = "mysql:8.4"
	ValkeyImage   = "valkey/valkey:8-alpine"
	NATSImage     = "nats:2.12-alpine"
	KafkaImage    = "apache/kafka:4.1.1"
)

// startTimeout bounds pulling and starting one container.
const startTimeout = 3 * time.Minute

// Postgres returns a postgres:// URL (WEFT_TEST_POSTGRES_URL).
func Postgres(t *testing.T) string { return postgres.address(t) }

// MySQL returns a go-sql-driver DSN (WEFT_TEST_MYSQL_DSN).
func MySQL(t *testing.T) string { return mysql.address(t) }

// Redis returns a redis:// URL of a Valkey server (WEFT_TEST_REDIS_URL).
func Redis(t *testing.T) string { return valkey.address(t) }

// NATS returns a nats:// URL of a server with JetStream
// (WEFT_TEST_NATS_URL).
func NATS(t *testing.T) string { return nats.address(t) }

// Kafka returns a single broker address, host:port (WEFT_TEST_KAFKA_BROKERS).
func Kafka(t *testing.T) string { return kafkaBroker.address(t) }

// shared is one kind of server: the variable that overrides it and how to
// start it. The first test that needs it starts it; later tests reuse it.
type shared struct {
	env   string
	start func(ctx context.Context) (string, error)

	once sync.Once
	addr string
	err  error
}

// address returns the server's address for t, skipping t when there is
// neither an override nor a working Docker, and failing it when the
// container does not start.
func (s *shared) address(t *testing.T) string {
	t.Helper()
	if v := os.Getenv(s.env); v != "" {
		return v
	}
	testcontainers.SkipIfProviderIsNotHealthy(t)
	s.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
		defer cancel()
		s.addr, s.err = s.start(ctx)
	})
	if s.err != nil {
		t.Fatalf("containers: %s is not set and the container did not start: %v", s.env, s.err)
	}
	return s.addr
}

// image is a container image and the port it serves on.
type image struct{ name, port string }

// endpoint runs img with opts and returns host:port of its port.
func endpoint(ctx context.Context, img image, opts ...testcontainers.ContainerCustomizer) (string, error) {
	opts = append(opts, testcontainers.WithExposedPorts(img.port))
	c, err := testcontainers.Run(ctx, img.name, opts...)
	if err != nil {
		return "", err
	}
	return c.PortEndpoint(ctx, img.port, "")
}

var postgres = &shared{env: "WEFT_TEST_POSTGRES_URL", start: func(ctx context.Context) (string, error) {
	hp, err := endpoint(ctx, image{PostgresImage, "5432/tcp"},
		testcontainers.WithEnv(map[string]string{"POSTGRES_PASSWORD": "postgres"}),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2)))
	return fmt.Sprintf("postgres://postgres:postgres@%s/postgres?sslmode=disable", hp), err
}}

var mysql = &shared{env: "WEFT_TEST_MYSQL_DSN", start: func(ctx context.Context) (string, error) {
	hp, err := endpoint(ctx, image{MySQLImage, "3306/tcp"},
		testcontainers.WithEnv(map[string]string{"MYSQL_ROOT_PASSWORD": "root", "MYSQL_DATABASE": "weft"}),
		testcontainers.WithWaitStrategy(wait.ForLog("port: 3306  MySQL Community Server")))
	return fmt.Sprintf("root:root@tcp(%s)/weft?parseTime=true", hp), err
}}

var valkey = &shared{env: "WEFT_TEST_REDIS_URL", start: func(ctx context.Context) (string, error) {
	hp, err := endpoint(ctx, image{ValkeyImage, "6379/tcp"}, testcontainers.WithWaitStrategy(wait.ForLog("Ready to accept connections")))
	return "redis://" + hp + "/0", err
}}

var nats = &shared{env: "WEFT_TEST_NATS_URL", start: func(ctx context.Context) (string, error) {
	hp, err := endpoint(ctx, image{NATSImage, "4222/tcp"}, testcontainers.WithCmd("-js"),
		testcontainers.WithWaitStrategy(wait.ForLog("Server is ready")))
	return "nats://" + hp, err
}}
