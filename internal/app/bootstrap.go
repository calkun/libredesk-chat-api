package app

import (
	"context"
	"fmt"
	"time"

	postgres "libredesk-chat-api/db"
	"libredesk-chat-api/internal/observability"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

const databaseTimeout = 10 * time.Second

// Dependencies contains app-wide shared dependencies created during bootstrap.
type Dependencies struct {
	Logger *zap.Logger
	Config Config
	DB     *pgxpool.Pool
}

func Bootstrap(ctx context.Context, cfg Config) (*Dependencies, error) {
	logger, err := observability.NewLogger(cfg.LogLevel, cfg.Environment)
	if err != nil {
		return nil, fmt.Errorf("init logger: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	pool, err := postgres.NewPool(ctx, cfg.PostgresDBDSN)
	if err != nil {
		return nil, fmt.Errorf("init db pool: %w", err)
	}
	return &Dependencies{Logger: logger, Config: cfg, DB: pool}, nil
}
