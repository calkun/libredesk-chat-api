package app

import (
	"errors"
	"io/fs"
	"log"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	LogLevel                 string
	Environment              string
	APIPort                  string
	PostgresDBDSN            string
	SuperTokensConnectionURI string
	LibredeskURL             string
	LibredeskInboxID         string
	LibredeskInboxSecret     string
}

// LoadConfig reads settings from the environment, after loading .env when there
// is one. Command-line values, when given, win over both.
func LoadConfig(logLevel, environment string) Config {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// The parse error can quote a line of the file, which may hold a secret.
		log.Println("could not read the .env file; check its syntax")
	}

	return Config{
		LogLevel:                 firstNonEmpty(logLevel, os.Getenv("LOG_LEVEL"), "info"),
		Environment:              firstNonEmpty(environment, os.Getenv("ENVIRONMENT"), "development"),
		APIPort:                  firstNonEmpty(os.Getenv("API_PORT"), "8071"),
		PostgresDBDSN:            postgresDSN(),
		SuperTokensConnectionURI: firstNonEmpty(os.Getenv("SUPERTOKENS_CONNECTION_URI"), "http://127.0.0.1:3568"),
		LibredeskURL:             firstNonEmpty(os.Getenv("LIBREDESK_URL"), "http://127.0.0.1:9000"),
		LibredeskInboxID:         firstNonEmpty(os.Getenv("LIBREDESK_INBOX_ID")),
		LibredeskInboxSecret:     firstNonEmpty(os.Getenv("LIBREDESK_INBOX_SECRET")),
	}
}

// LibredeskConfigured reports whether both inbox settings are present.
func (c Config) LibredeskConfigured() bool {
	return c.LibredeskInboxID != "" && c.LibredeskInboxSecret != ""
}

func postgresDSN() string {
	dsn := url.URL{
		Scheme: "postgres",
		User: url.UserPassword(
			firstNonEmpty(os.Getenv("POSTGRES_USER"), "postgres"),
			os.Getenv("POSTGRES_PASSWORD"),
		),
		Host: net.JoinHostPort(
			firstNonEmpty(os.Getenv("POSTGRES_HOST"), "127.0.0.1"),
			firstNonEmpty(os.Getenv("POSTGRES_PORT"), "5433"),
		),
		Path:     "/" + firstNonEmpty(os.Getenv("POSTGRES_DB"), "postgres"),
		RawQuery: "sslmode=disable",
	}
	return dsn.String()
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
