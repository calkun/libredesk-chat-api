package handler

import (
	"strings"

	"libredesk-chat-api/internal/services/api/utils"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

func badRequest(c fiber.Ctx, errorCode, message string) error {
	return c.Status(fiber.StatusBadRequest).JSON(utils.NewErrorResponse(fiber.StatusBadRequest, errorCode, message))
}

// internalError logs the detail and answers without it.
func internalError(c fiber.Ctx, logger *zap.Logger, what string, err error) error {
	logger.Error(what, zap.Error(err))
	return c.Status(fiber.StatusInternalServerError).JSON(utils.NewErrorResponse(fiber.StatusInternalServerError, "internal_server_error", "internal server error"))
}

// isStorableText rejects NUL, which PostgreSQL text cannot hold.
func isStorableText(text string) bool {
	return !strings.ContainsRune(text, 0)
}
