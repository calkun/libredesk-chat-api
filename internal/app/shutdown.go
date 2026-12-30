package app

import (
	"context"
	"time"

	"go.uber.org/zap"
)

const shutdownTimeout = 30 * time.Second

func GracefulShutdown(logger *zap.Logger, svc Service) {
	logger.Info("Beginning graceful shutdown")

	// Fresh context — the signal context is already cancelled.
	shutCtx, cancel := context.WithTimeout(
		context.Background(), shutdownTimeout,
	)
	defer cancel()

	logger.Info("Stopping service", zap.String("service", svc.Name()))
	if err := svc.Stop(shutCtx); err != nil {
		logger.Error("Stop error",
			zap.String("service", svc.Name()),
			zap.Error(err))
	}

	_ = logger.Sync() // flush buffered log entries
}
