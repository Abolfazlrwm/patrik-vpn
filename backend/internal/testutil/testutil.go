// Package testutil provisions isolated PostgreSQL databases and configuration
// for integration tests. Set PATRIK_TEST_DATABASE_URL (or create .env.test in
// the repository root, see scripts/test-env.ps1). With PATRIK_REQUIRE_INTEGRATION=1
// (CI) a missing database fails the test instead of skipping it.
package testutil

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/config"
)

// Env returns a test setting from the environment or .env.test.
func Env(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	dir, _ := os.Getwd()
	for i := 0; i < 8 && dir != ""; i++ {
		if f, err := os.Open(filepath.Join(dir, ".env.test")); err == nil {
			defer f.Close()
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
				if ok && k == key {
					return v
				}
			}
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func requireOrSkip(t testing.TB, what string) {
	t.Helper()
	if os.Getenv("PATRIK_REQUIRE_INTEGRATION") == "1" {
		t.Fatalf("%s is required (PATRIK_REQUIRE_INTEGRATION=1)", what)
	}
	t.Skipf("integration test skipped: %s not configured", what)
}

// NewDatabase creates an empty database dropped at test cleanup and returns its URL.
func NewDatabase(t testing.TB) string {
	t.Helper()
	base := Env("PATRIK_TEST_DATABASE_URL")
	if base == "" {
		requireOrSkip(t, "PATRIK_TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	defer conn.Close(ctx)
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	name := "patrik_test_" + hex.EncodeToString(suffix)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c, err := pgx.Connect(ctx, base)
		if err != nil {
			return
		}
		defer c.Close(ctx)
		_, _ = c.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	u.Path = "/" + name
	return u.String()
}

// RedisURL returns the test Redis URL or skips.
func RedisURL(t testing.TB) string {
	t.Helper()
	u := Env("PATRIK_TEST_REDIS_URL")
	if u == "" {
		requireOrSkip(t, "PATRIK_TEST_REDIS_URL")
	}
	return u
}

func randomKey(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// Config returns a validated test configuration for dbURL with fresh keys.
func Config(t testing.TB, dbURL string, overrides map[string]string) *config.Config {
	t.Helper()
	env := map[string]string{
		"PATRIK_ENV":                        config.EnvTest,
		"PATRIK_DATABASE_URL":               dbURL,
		"PATRIK_JWT_KEYS":                   "k1:" + randomKey(32),
		"PATRIK_DATA_KEYS":                  "d1:" + randomKey(32),
		"PATRIK_RUN_WORKERS":                "false",
		"PATRIK_AUTO_MIGRATE":               "true",
		"PATRIK_REQUIRE_EMAIL_VERIFICATION": "true",
		"PATRIK_WEB_BASE_URL":               "https://web.test",
		"PATRIK_CORS_ORIGINS":               "https://web.test",
		"PATRIK_NODE_OFFLINE_AFTER":         "90s",
	}
	for k, v := range overrides {
		env[k] = v
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	return cfg
}
