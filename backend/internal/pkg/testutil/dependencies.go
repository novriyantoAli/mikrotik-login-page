package testutil

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
	"github.com/redis/go-redis/v9"
)

// Dependencies are the real servers integration tests run against. Postgres and
// Redis are started automatically when no external instance is configured;
// FreeRADIUS's MySQL is external only, because a clean machine is not expected
// to have a MySQL server.
type Dependencies struct {
	PostgresDSN string
	RedisAddr   string
	// RedisPassword is the AUTH secret of an external Redis. It is empty for the
	// redis-server this package starts, which is why the local spawn needs no
	// secret: a test Redis reachable on the network is a shared one, and the
	// deployment's own compose Redis requires AUTH (REDIS_PASSWORD).
	RedisPassword string
	// RedisDB is the selected database of an external Redis (TEST_REDIS_DB,
	// default 0). Tests assume an empty keyspace — rate-limit windows and queue
	// bookkeeping live there and nothing namespaces them per run — so the test
	// binary flushes this index before it starts. Naming the index is how an
	// operator keeps that flush off whatever else lives in the same server.
	RedisDB            int
	FreeRADIUSMySQLDSN string

	stopPostgres func() error
	stopRedis    func() error
}

var (
	dependenciesMu sync.Mutex
	dependencies   *Dependencies
)

// RunWithDependencies starts the real dependencies for a test binary, installs
// them for the harness and stops them afterwards. Call it from TestMain:
//
//	func TestMain(m *testing.M) { os.Exit(testutil.RunWithDependencies(m)) }
func RunWithDependencies(m *testing.M) int {
	deps, err := StartDependencies()
	if err != nil {
		fmt.Fprintf(os.Stderr, "integration dependencies: %v\n", err)
		return 1
	}
	defer deps.Stop()

	dependenciesMu.Lock()
	dependencies = deps
	dependenciesMu.Unlock()

	return m.Run()
}

// StartDependencies resolves each dependency from the environment, starting a
// real Postgres and Redis when TEST_POSTGRES_DSN / TEST_REDIS_ADDR are unset.
func StartDependencies() (*Dependencies, error) {
	redisDB, err := testRedisDB()
	if err != nil {
		return nil, err
	}

	deps := &Dependencies{
		PostgresDSN:        os.Getenv("TEST_POSTGRES_DSN"),
		RedisAddr:          os.Getenv("TEST_REDIS_ADDR"),
		RedisPassword:      os.Getenv("TEST_REDIS_PASSWORD"),
		RedisDB:            redisDB,
		FreeRADIUSMySQLDSN: os.Getenv("TEST_FREERADIUS_MYSQL_DSN"),
	}

	// A secret or an index without an address names nothing to authenticate
	// against: the redis-server started below is passwordless and on index 0, so
	// silently dropping the value would leave the operator believing the tests can
	// reach their Redis.
	if deps.RedisAddr == "" {
		switch {
		case deps.RedisPassword != "":
			return nil, fmt.Errorf(
				"TEST_REDIS_PASSWORD is set but TEST_REDIS_ADDR is empty: set the address too, " +
					"or unset the password to use the local redis-server")
		case deps.RedisDB != 0:
			return nil, fmt.Errorf(
				"TEST_REDIS_DB is set but TEST_REDIS_ADDR is empty: set the address too, " +
					"or unset the index to use the local redis-server")
		}
	}

	if deps.PostgresDSN == "" {
		dsn, stop, err := startEmbeddedPostgres()
		if err != nil {
			return nil, err
		}
		deps.PostgresDSN, deps.stopPostgres = dsn, stop
	}

	if deps.RedisAddr == "" {
		addr, stop, err := startRedis()
		if err != nil {
			deps.Stop()
			return nil, err
		}
		deps.RedisAddr, deps.stopRedis = addr, stop
	} else if err := flushExternalRedis(deps); err != nil {
		// A leftover rate-limit window or queue entry from an earlier run makes a
		// green suite fail later for no reason in the code; the assumption the whole
		// suite rests on is an empty keyspace, so the binary establishes it.
		deps.Stop()
		return nil, err
	}

	return deps, nil
}

// testRedisDB reads TEST_REDIS_DB, defaulting to the redis-server's own index 0.
func testRedisDB() (int, error) {
	raw := strings.TrimSpace(os.Getenv("TEST_REDIS_DB"))
	if raw == "" {
		return 0, nil
	}

	index, err := strconv.Atoi(raw)
	if err != nil || index < 0 {
		return 0, fmt.Errorf("TEST_REDIS_DB must be a non-negative integer, got %q", raw)
	}
	return index, nil
}

// flushExternalRedis empties the database the tests were given. It is deliberately
// loud about what it acts on: TEST_REDIS_ADDR must name a Redis that exists for
// these tests, and TEST_REDIS_DB confines the flush to one index of it.
func flushExternalRedis(deps *Dependencies) error {
	client := redis.NewClient(&redis.Options{
		Addr:     deps.RedisAddr,
		Password: deps.RedisPassword,
		DB:       deps.RedisDB,
	})
	defer func() { _ = client.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := client.FlushDB(ctx).Err(); err != nil {
		return fmt.Errorf(
			"flush TEST_REDIS_DB %d on %s: %w (TEST_REDIS_ADDR must name a Redis dedicated to these tests)",
			deps.RedisDB, deps.RedisAddr, err)
	}
	return nil
}

// Stop shuts every started dependency down; safe to call more than once.
func (d *Dependencies) Stop() {
	if d.stopRedis != nil {
		_ = d.stopRedis()
		d.stopRedis = nil
	}
	if d.stopPostgres != nil {
		_ = d.stopPostgres()
		d.stopPostgres = nil
	}
}

// RequireDependencies returns the dependencies installed by
// RunWithDependencies, failing the test with an actionable message otherwise.
func RequireDependencies(t *testing.T) *Dependencies {
	t.Helper()

	dependenciesMu.Lock()
	defer dependenciesMu.Unlock()
	if dependencies == nil {
		t.Fatal("integration dependencies are not running: call testutil.RunWithDependencies from TestMain")
	}
	return dependencies
}

func startEmbeddedPostgres() (string, func() error, error) {
	port, err := freePort()
	if err != nil {
		return "", nil, err
	}

	workDir, err := os.MkdirTemp("", "mikrotik-login-page-postgres-*")
	if err != nil {
		return "", nil, err
	}

	// Binaries are cached across runs; only the data directory is per run.
	cacheRoot, err := os.UserCacheDir()
	if err != nil {
		cacheRoot = os.TempDir()
	}
	binariesPath := filepath.Join(cacheRoot, "mikrotik-login-page", "embedded-postgres")

	pg := embeddedpostgres.NewDatabase(
		embeddedpostgres.DefaultConfig().
			Version(embeddedpostgres.V16).
			Port(uint32(port)). //nolint:gosec // freePort returns a valid 1-65535 port
			Username("hotspot").
			Password("hotspot").
			Database("hotspot").
			RuntimePath(filepath.Join(workDir, "run")).
			DataPath(filepath.Join(workDir, "data")).
			BinariesPath(binariesPath).
			Logger(io.Discard).
			StartTimeout(90 * time.Second),
	)

	if err := pg.Start(); err != nil {
		_ = os.RemoveAll(workDir)
		return "", nil, fmt.Errorf("start embedded postgres: %w", err)
	}

	dsn := fmt.Sprintf(
		"host=127.0.0.1 port=%d user=hotspot password=hotspot dbname=hotspot sslmode=disable",
		port,
	)

	stop := func() error {
		err := pg.Stop()
		_ = os.RemoveAll(workDir)
		return err
	}

	return dsn, stop, nil
}

func startRedis() (string, func() error, error) {
	binary, err := exec.LookPath("redis-server")
	if err != nil {
		return "", nil, fmt.Errorf(
			"redis-server not found in PATH: install Redis or set TEST_REDIS_ADDR to a running instance",
		)
	}

	port, err := freePort()
	if err != nil {
		return "", nil, err
	}

	var output bytes.Buffer
	// binary comes from exec.LookPath("redis-server"), not from user input.
	cmd := exec.Command(binary, //nolint:gosec // binary is resolved via exec.LookPath
		"--port", strconv.Itoa(port),
		"--bind", "127.0.0.1",
		"--save", "",
		"--appendonly", "no",
	)
	cmd.Stdout = &output
	cmd.Stderr = &output

	if err := cmd.Start(); err != nil {
		return "", nil, fmt.Errorf("start redis-server: %w", err)
	}

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if err := waitForTCP(addr, 15*time.Second); err != nil {
		_ = cmd.Process.Kill()
		return "", nil, fmt.Errorf("redis did not accept connections on %s: %w (%s)", addr, err, output.String())
	}

	stop := func() error {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			return err
		}

		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()

		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			return cmd.Process.Kill()
		}
	}

	return addr, stop, nil
}

// FreePort reserves a TCP port for a test that starts a real process.
func FreePort(t *testing.T) int {
	t.Helper()

	port, err := freePort()
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	return port
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("reserve port: %w", err)
	}
	defer func() { _ = listener.Close() }()

	return listener.Addr().(*net.TCPAddr).Port, nil
}

func waitForTCP(addr string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	for {
		dialer := net.Dialer{Timeout: 500 * time.Millisecond}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
