package handler

import (
	"errors"

	"libredesk-chat-api/internal/services/api/middleware"
	"libredesk-chat-api/internal/services/api/repository"
	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/services/api/utils"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

type UserHandler struct {
	repo   *repository.UserRepository
	logger *zap.Logger
}

func NewUserHandler(repo *repository.UserRepository, logger *zap.Logger) *UserHandler {
	return &UserHandler{repo: repo, logger: logger}
}

// Profile returns the signed-in customer.
//
//	@Summary	Get profile
//	@Tags		User
//	@Produce	json
//	@Success	200	{object}	types.SuccessResponse{data=types.UserResponse}
//	@Failure	401	{object}	types.ErrorResponse	"unauthorized: access token is missing, invalid or expired"
//	@Failure	500	{object}	types.ErrorResponse	"internal_server_error: profile lookup failed"
//	@Security	Bearer
//	@Router		/user/profile [get]
func (h *UserHandler) Profile(c fiber.Ctx) error {
	user, err := h.repo.GetUserByID(c.Context(), middleware.SessionFromContext(c).UserID)
	switch {
	case errors.Is(err, repository.ErrUserNotFound):
		return c.Status(fiber.StatusUnauthorized).JSON(utils.NewErrorResponse(fiber.StatusUnauthorized, "unauthorized", "account no longer exists"))
	case err != nil:
		return internalError(c, h.logger, "get profile failed", err)
	}
	return c.Status(fiber.StatusOK).JSON(utils.NewSuccessResponse(fiber.StatusOK, "profile retrieved successfully", types.UserResponse{User: user}))
}
