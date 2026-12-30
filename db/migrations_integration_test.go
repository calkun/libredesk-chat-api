package postgres_test

import (
	"context"
	"testing"

	postgres "libredesk-chat-api/db"
	"libredesk-chat-api/internal/testutil/pgtest"
)

func TestMigrationsUpDownUp(t *testing.T) {
	dsn := pgtest.NewDatabase(t)
	migrator, err := postgres.NewMigrator(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer migrator.Close()
	pool, err := postgres.NewPool(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	objects := func() (users, auth bool) {
		t.Helper()
		if err := pool.QueryRow(context.Background(),
			"SELECT to_regclass('public.users') IS NOT NULL, to_regnamespace('auth') IS NOT NULL").Scan(&users, &auth); err != nil {
			t.Fatal(err)
		}
		return users, auth
	}

	for _, step := range []struct {
		name string
		run  func() error
		want bool
	}{
		{name: "up", run: migrator.Up, want: true},
		{name: "down", run: migrator.Down, want: false},
		{name: "up again", run: migrator.Up, want: true},
	} {
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if users, auth := objects(); users != step.want || auth != step.want {
			t.Fatalf("after %s: users=%v auth=%v, want %v", step.name, users, auth, step.want)
		}
	}
}
