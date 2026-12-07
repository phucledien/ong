// Package pgtest gives each test an isolated PostgreSQL schema with all
// migrations applied. Tests skip when ONG_TEST_DATABASE_URL is unset, unless
// ONG_REQUIRE_DB=1, which turns the skip into a failure (used by make and CI).
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/phucledien/ong/internal/adapters/postgres"
)

// BaseURL returns the test database URL or skips the test.
func BaseURL(t testing.TB) string {
	t.Helper()
	u := os.Getenv("ONG_TEST_DATABASE_URL")
	if u == "" {
		if os.Getenv("ONG_REQUIRE_DB") == "1" {
			t.Fatal("ONG_TEST_DATABASE_URL is not set but ONG_REQUIRE_DB=1")
		}
		t.Skip("ONG_TEST_DATABASE_URL not set; skipping PostgreSQL test")
	}
	return u
}

// Schema creates a fresh schema, migrates it, and returns a pool and a URL
// whose search_path points at it. Both are cleaned up with the test.
func Schema(t testing.TB) (*pgxpool.Pool, string) {
	t.Helper()
	pool, u, _ := EmptySchema(t)
	if _, err := postgres.Migrate(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	return pool, u
}

// EmptySchema is Schema without migrations; it also returns the schema name.
func EmptySchema(t testing.TB) (*pgxpool.Pool, string, string) {
	t.Helper()
	ctx := context.Background()
	base := BaseURL(t)
	admin, err := postgres.Open(ctx, base, 2)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	pool, err := postgres.Open(ctx, u.String(), 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
		admin.Close()
	})
	return pool, u.String(), schema
}
