// Package pgtest creates throwaway Postgres databases for integration tests.
package pgtest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"

	postgres "libredesk-chat-api/db"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DatabaseURLEnv names the connection string the tests use, for a user that may
// create databases. Tests skip when it is not set.
const DatabaseURLEnv = "TEST_DATABASE_URL"

// NewMigratedPool creates a database with every migration applied and drops it
// when the test ends, leaving the supplied database untouched.
func NewMigratedPool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	dsn := NewDatabase(t)
	migrator, err := postgres.NewMigrator(dsn)
	if err != nil {
		t.Fatal(err)
	}
	upErr := migrator.Up()
	if sourceErr, dbErr := migrator.Close(); upErr != nil || sourceErr != nil || dbErr != nil {
		t.Fatal(upErr, sourceErr, dbErr)
	}

	pool, err := postgres.NewPool(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	// Registered after the drop, so it runs first.
	t.Cleanup(pool.Close)
	return pool
}

// NewDatabase creates an empty database, dropped when the test ends, and
// returns its connection string.
func NewDatabase(t testing.TB) string {
	t.Helper()
	dsn := os.Getenv(DatabaseURLEnv)
	if dsn == "" {
		t.Skip(DatabaseURLEnv + " is not set")
	}
	target, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(DatabaseURLEnv + " is not a valid URL")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	// Random, not clock-based: packages run as parallel processes and can read
	// the same time.
	database := "pgtest_" + strings.ToLower(rand.Text())
	identifier := pgx.Identifier{database}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+identifier); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+identifier+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		_ = admin.Close(ctx)
	})

	target.Path = "/" + database
	return target.String()
}
