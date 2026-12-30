package middleware

import (
	"errors"
	"strings"

	"libredesk-chat-api/internal/services/api/service"
	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/services/api/utils"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

const (
	AccessTokenHeader  = "St-Access-Token"
	RefreshTokenHeader = "St-Refresh-Token"
)

type sessionKey struct{}

// SessionVerifier checks an access token.
type SessionVerifier interface {
	Verify(accessToken string) (types.Session, error)
}

type AuthMiddleware struct {
	verifier SessionVerifier
	logger   *zap.Logger
}

func NewAuthMiddleware(verifier SessionVerifier, logger *zap.Logger) *AuthMiddleware {
	return &AuthMiddleware{verifier: verifier, logger: logger}
}

// VerifySession lets only requests with a live session through. It also works
// before a WebSocket upgrade.
func (m *AuthMiddleware) VerifySession(c fiber.Ctx) error {
	token := BearerToken(c)
	if token == "" {
		return unauthorized(c)
	}

	session, err := m.verifier.Verify(token)
	if errors.Is(err, service.ErrInvalidSession) {
		return unauthorized(c)
	}
	if err != nil {
		m.logger.Error("verify session failed", zap.Error(err))
		return c.Status(fiber.StatusInternalServerError).JSON(utils.NewErrorResponse(fiber.StatusInternalServerError, "internal_server_error", "internal server error"))
	}

	if session.NewAccessToken != "" {
		c.Set(AccessTokenHeader, session.NewAccessToken)
	}
	c.Locals(sessionKey{}, session)
	return c.Next()
}

// SessionFromContext returns the session that VerifySession stored.
func SessionFromContext(c fiber.Ctx) types.Session {
	session, _ := c.Locals(sessionKey{}).(types.Session)
	return session
}

// BearerToken returns the token of the Authorization header, or "".
func BearerToken(c fiber.Ctx) string {
	scheme, token, found := strings.Cut(c.Get(fiber.HeaderAuthorization), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	// Fiber reuses header memory after the request.
	return strings.Clone(strings.TrimSpace(token))
}

func unauthorized(c fiber.Ctx) error {
	c.Set(fiber.HeaderWWWAuthenticate, "Bearer")
	return c.Status(fiber.StatusUnauthorized).JSON(utils.NewErrorResponse(fiber.StatusUnauthorized, "unauthorized", "missing, invalid or expired access token"))
}
