package app

import (
	"fmt"

	"libredesk-chat-api/internal/observability"

	"go.uber.org/zap"
)

// Dependencies contains app-wide shared dependencies created during bootstrap.
type Dependencies struct {
	Logger *zap.Logger
	Config Config
}

func Bootstrap(cfg Config) (*Dependencies, error) {
	logger, err := observability.NewLogger(cfg.LogLevel, cfg.Environment)
	if err != nil {
		return nil, fmt.Errorf("init logger: %w", err)
	}
	return &Dependencies{Logger: logger, Config: cfg}, nil
}
