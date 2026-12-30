package handler

import (
	"errors"
	"net/mail"
	"strings"

	"libredesk-chat-api/internal/services/api/middleware"
	"libredesk-chat-api/internal/services/api/service"
	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/services/api/utils"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// Libredesk accepts names and emails up to these sizes, in bytes.
const (
	maxNameLength  = 128
	maxEmailLength = 254
)

type AuthHandler struct {
	authService *service.AuthService
	logger      *zap.Logger
}

func NewAuthHandler(authService *service.AuthService, logger *zap.Logger) *AuthHandler {
	return &AuthHandler{authService: authService, logger: logger}
}

// Register creates a customer account and logs in.
//
//	@Summary		Register
//	@Description	Creates an account and returns session tokens in the St-Access-Token and St-Refresh-Token response headers. Passwords must be 8 to 99 characters with at least one letter and one number.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		types.RegisterRequest	true	"Registration payload"
//	@Success		201		{object}	types.SuccessResponse{data=types.UserResponse}
//	@Failure		400		{object}	types.ErrorResponse	"invalid_request_body: missing or malformed fields; invalid_email_format: email is not valid; invalid_password: password violates policy"
//	@Failure		409		{object}	types.ErrorResponse	"email_already_registered: email is in use"
//	@Failure		500		{object}	types.ErrorResponse	"internal_server_error: registration failed unexpectedly"
//	@Router			/auth/register [post]
func (h *AuthHandler) Register(c fiber.Ctx) error {
	var req types.RegisterRequest
	if err := c.Bind().Body(&req); err != nil {
		return badRequest(c, "invalid_request_body", "invalid request body")
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = normalizeEmail(req.Email)

	if req.Name == "" || req.Email == "" || req.Password == "" {
		return badRequest(c, "invalid_request_body", "name, email and password are required")
	}
	if len(req.Name) > maxNameLength || !isStorableText(req.Name) {
		return badRequest(c, "invalid_request_body", "name must be at most 128 bytes of plain text")
	}
	if !isValidEmail(req.Email) {
		return badRequest(c, "invalid_email_format", "invalid email format")
	}

	user, tokens, err := h.authService.Register(c.Context(), req)
	switch {
	case errors.Is(err, service.ErrPasswordPolicyViolated):
		return badRequest(c, "invalid_password", err.Error())
	case errors.Is(err, service.ErrEmailAlreadyExists):
		return c.Status(fiber.StatusConflict).JSON(utils.NewErrorResponse(fiber.StatusConflict, "email_already_registered", "email is already registered"))
	case err != nil:
		return internalError(c, h.logger, "register failed", err)
	}

	setSessionTokens(c, tokens)
	return c.Status(fiber.StatusCreated).JSON(utils.NewSuccessResponse(fiber.StatusCreated, "user registered successfully", types.UserResponse{User: user}))
}

// Login starts a session.
//
//	@Summary		Login
//	@Description	Returns session tokens in the St-Access-Token and St-Refresh-Token response headers.
//	@Tags			Auth
//	@Accept			json
//	@Produce		json
//	@Param			body	body		types.LoginRequest	true	"Login payload"
//	@Success		200		{object}	types.SuccessResponse{data=types.UserResponse}
//	@Failure		400		{object}	types.ErrorResponse	"invalid_request_body: missing or malformed fields"
//	@Failure		401		{object}	types.ErrorResponse	"invalid_credentials: email or password is incorrect"
//	@Failure		500		{object}	types.ErrorResponse	"internal_server_error: login failed unexpectedly"
//	@Router			/auth/login [post]
func (h *AuthHandler) Login(c fiber.Ctx) error {
	var req types.LoginRequest
	if err := c.Bind().Body(&req); err != nil {
		return badRequest(c, "invalid_request_body", "invalid request body")
	}
	req.Email = normalizeEmail(req.Email)
	if req.Email == "" || req.Password == "" {
		return badRequest(c, "invalid_request_body", "email and password are required")
	}

	user, tokens, err := h.authService.Login(c.Context(), req)
	switch {
	case errors.Is(err, service.ErrInvalidCredentials):
		return c.Status(fiber.StatusUnauthorized).JSON(utils.NewErrorResponse(fiber.StatusUnauthorized, "invalid_credentials", "invalid email or password"))
	case err != nil:
		return internalError(c, h.logger, "login failed", err)
	}

	setSessionTokens(c, tokens)
	return c.Status(fiber.StatusOK).JSON(utils.NewSuccessResponse(fiber.StatusOK, "login successful", types.UserResponse{User: user}))
}

// Refresh exchanges a refresh token for a new access token.
//
//	@Summary		Refresh session
//	@Description	Send the refresh token as the bearer token. New tokens are returned in the response headers; St-Refresh-Token may be missing, in which case keep the old one.
//	@Tags			Auth
//	@Produce		json
//	@Success		200	{object}	types.SuccessResponse
//	@Failure		401	{object}	types.ErrorResponse	"invalid_session: refresh token is missing, invalid or expired"
//	@Failure		500	{object}	types.ErrorResponse	"internal_server_error: the session could not be checked"
//	@Security		Bearer
//	@Router			/auth/refresh [post]
func (h *AuthHandler) Refresh(c fiber.Ctx) error {
	err := service.ErrInvalidSession
	var tokens types.SessionTokens
	if token := middleware.BearerToken(c); token != "" {
		tokens, err = h.authService.Refresh(token)
	}
	switch {
	case errors.Is(err, service.ErrInvalidSession):
		return c.Status(fiber.StatusUnauthorized).JSON(utils.NewErrorResponse(fiber.StatusUnauthorized, "invalid_session", "invalid or expired session"))
	case err != nil:
		return internalError(c, h.logger, "refresh session failed", err)
	}

	setSessionTokens(c, tokens)
	return c.Status(fiber.StatusOK).JSON(utils.NewSuccessResponse(fiber.StatusOK, "session refreshed", nil))
}

// Logout revokes the session.
//
//	@Summary	Logout
//	@Tags		Auth
//	@Produce	json
//	@Success	200	{object}	types.SuccessResponse
//	@Failure	401	{object}	types.ErrorResponse	"unauthorized: access token is missing, invalid or expired"
//	@Failure	500	{object}	types.ErrorResponse	"internal_server_error: logout failed unexpectedly"
//	@Security	Bearer
//	@Router		/auth/logout [post]
func (h *AuthHandler) Logout(c fiber.Ctx) error {
	if err := h.authService.Logout(middleware.SessionFromContext(c).Handle); err != nil {
		return internalError(c, h.logger, "logout failed", err)
	}
	// A renewed token for the session that just ended would be useless.
	c.Response().Header.Del(middleware.AccessTokenHeader)
	return c.Status(fiber.StatusOK).JSON(utils.NewSuccessResponse(fiber.StatusOK, "logout successful", nil))
}

func setSessionTokens(c fiber.Ctx, tokens types.SessionTokens) {
	c.Set(middleware.AccessTokenHeader, tokens.AccessToken)
	if tokens.RefreshToken != "" {
		c.Set(middleware.RefreshTokenHeader, tokens.RefreshToken)
	}
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func isValidEmail(email string) bool {
	if len(email) > maxEmailLength || !isStorableText(email) {
		return false
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return false
	}
	domain := email[strings.LastIndex(email, "@")+1:]
	return strings.Contains(strings.Trim(domain, "."), ".")
}
