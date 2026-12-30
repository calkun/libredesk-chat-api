package app

import (
	"context"
	"fmt"

	"go.uber.org/zap"
)

// Service defines the lifecycle contract for runnable services.
type Service interface {
	Name() string
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

type Runner struct {
	logger *zap.Logger
}

func NewRunner(logger *zap.Logger) *Runner {
	return &Runner{logger: logger}
}

func (r *Runner) Run(ctx context.Context, svc Service) error {
	r.logger.Info("Starting service", zap.String("service", svc.Name()))
	if err := svc.Start(ctx); err != nil {
		return fmt.Errorf("run %s: %w", svc.Name(), err)
	}
	r.logger.Info("Service exited cleanly", zap.String("service", svc.Name()))
	return nil
}
