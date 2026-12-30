package middleware

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"libredesk-chat-api/internal/services/api/service"
	"libredesk-chat-api/internal/services/api/types"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

type fakeVerifier struct {
	session types.Session
	err     error
}

func (f fakeVerifier) Verify(string) (types.Session, error) { return f.session, f.err }

func TestVerifySession(t *testing.T) {
	tests := []struct {
		name     string
		header   string
		verifier fakeVerifier
		status   int
		code     string
		newToken string
	}{
		{name: "valid", header: "Bearer token", verifier: fakeVerifier{session: types.Session{UserID: 7, NewAccessToken: "renewed"}}, status: 200, newToken: "renewed"},
		{name: "missing", status: 401, code: "unauthorized"},
		{name: "not bearer", header: "Basic token", status: 401, code: "unauthorized"},
		{name: "refused", header: "Bearer token", verifier: fakeVerifier{err: service.ErrInvalidSession}, status: 401, code: "unauthorized"},
		// The app logs out on 401, so an outage must not look like one.
		{name: "cannot check", header: "Bearer token", verifier: fakeVerifier{err: errors.New("supertokens is down")}, status: 500, code: "internal_server_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := fiber.New()
			app.Get("/", NewAuthMiddleware(tt.verifier, zap.NewNop()).VerifySession, func(c fiber.Ctx) error {
				if id := SessionFromContext(c).UserID; id != 7 {
					t.Errorf("UserID = %d", id)
				}
				return c.JSON(types.SuccessResponse{})
			})
			req := httptest.NewRequest("GET", "/", nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var body types.ErrorResponse
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tt.status || body.ErrorCode != tt.code || resp.Header.Get(AccessTokenHeader) != tt.newToken {
				t.Errorf("got %d %q token %q", resp.StatusCode, body.ErrorCode, resp.Header.Get(AccessTokenHeader))
			}
		})
	}
}
