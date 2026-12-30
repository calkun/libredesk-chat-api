package app

import "testing"

func TestLoadConfigDefaults(t *testing.T) {
	for _, key := range []string{"LOG_LEVEL", "ENVIRONMENT", "API_PORT", "LIBREDESK_URL", "LIBREDESK_INBOX_ID", "LIBREDESK_INBOX_SECRET"} {
		t.Setenv(key, "")
	}
	cfg := LoadConfig("", "")
	if cfg.LogLevel != "info" || cfg.Environment != "development" || cfg.APIPort != "8071" {
		t.Errorf("unexpected app defaults: %q %q %q", cfg.LogLevel, cfg.Environment, cfg.APIPort)
	}
	if cfg.LibredeskConfigured() {
		t.Error("LibredeskConfigured() = true without inbox settings")
	}
}

func TestLoadConfigFromEnvironment(t *testing.T) {
	t.Setenv("LOG_LEVEL", "warn")
	t.Setenv("POSTGRES_USER", "user")
	t.Setenv("POSTGRES_PASSWORD", "p@ss/word")
	t.Setenv("POSTGRES_HOST", "db")
	t.Setenv("POSTGRES_PORT", "1234")
	t.Setenv("POSTGRES_DB", "chat")
	t.Setenv("LIBREDESK_INBOX_ID", "inbox")
	t.Setenv("LIBREDESK_INBOX_SECRET", " ")

	cfg := LoadConfig("debug", "")
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want the command-line value", cfg.LogLevel)
	}
	if want := "postgres://user:p%40ss%2Fword@db:1234/chat?sslmode=disable"; cfg.PostgresDBDSN != want {
		t.Errorf("PostgresDBDSN = %q, want %q", cfg.PostgresDBDSN, want)
	}
	if cfg.LibredeskConfigured() {
		t.Error("LibredeskConfigured() = true with a blank secret")
	}
	t.Setenv("LIBREDESK_INBOX_SECRET", "secret")
	if !LoadConfig("", "").LibredeskConfigured() {
		t.Error("LibredeskConfigured() = false with both settings")
	}
}
