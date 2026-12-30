package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"libredesk-chat-api/internal/services/api/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"go.uber.org/zap"
)

const shutdownTimeout = 30 * time.Second

type Deps struct {
	Logger *zap.Logger
	Port   string
}

type Service struct {
	deps       Deps
	app        *fiber.App
	listenAddr string

	shutdownOnce sync.Once
	shutdownErr  error
}

func New(deps Deps) (*Service, error) {
	if deps.Logger == nil {
		return nil, errors.New("logger is required")
	}

	app := fiber.New(fiber.Config{ErrorHandler: errorHandler(deps.Logger)})
	app.Use(recover.New())

	app.Get("/health", func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	return &Service{
		deps: deps,
		app:  app,
		// Loopback only: the emulator reaches it through 10.0.2.2.
		listenAddr: net.JoinHostPort("127.0.0.1", deps.Port),
	}, nil
}

func (s *Service) Name() string { return "api" }

func (s *Service) Start(ctx context.Context) error {
	s.deps.Logger.Info("api service starting", zap.String("addr", s.listenAddr))

	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-stopped:
			return
		case <-ctx.Done():
		}
		s.deps.Logger.Info("api shutdown signal received")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := s.shutdown(shutdownCtx); err != nil {
			s.deps.Logger.Error("api shutdown error", zap.Error(err))
		}
	}()

	err := s.app.Listen(s.listenAddr, fiber.ListenConfig{DisableStartupMessage: true})
	if err != nil && ctx.Err() == nil {
		return fmt.Errorf("listen fiber on %s: %w", s.listenAddr, err)
	}
	return nil
}

func (s *Service) Stop(ctx context.Context) error {
	s.deps.Logger.Info("api draining connections")
	if err := s.shutdown(ctx); err != nil {
		return fmt.Errorf("shutdown fiber app: %w", err)
	}

	s.deps.Logger.Info("api service stopped")
	return nil
}

func (s *Service) shutdown(ctx context.Context) error {
	s.shutdownOnce.Do(func() {
		s.shutdownErr = s.app.ShutdownWithContext(ctx)
	})

	return s.shutdownErr
}

// errorHandler answers errors that no handler dealt with, such as unknown
// routes and panics, in the same envelope as every other error.
func errorHandler(logger *zap.Logger) fiber.ErrorHandler {
	return func(c fiber.Ctx, err error) error {
		var fiberErr *fiber.Error
		if errors.As(err, &fiberErr) && fiberErr.Code < fiber.StatusInternalServerError {
			return c.Status(fiberErr.Code).JSON(utils.NewErrorResponse(fiberErr.Code, "request_failed", fiberErr.Message))
		}

		logger.Error("unhandled request error", zap.String("method", c.Method()), zap.String("path", c.Path()), zap.Error(err))
		return c.Status(fiber.StatusInternalServerError).JSON(utils.NewErrorResponse(fiber.StatusInternalServerError, "internal_server_error", "internal server error"))
	}
}
