package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"libredesk-chat-api/internal/services/api/types"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"go.uber.org/zap"
)

func TestErrorHandlerUsesEnvelope(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler(zap.NewNop())})
	app.Use(recover.New())
	app.Get("/panic", func(fiber.Ctx) error { panic("secret detail") })

	tests := []struct {
		path    string
		status  int
		code    string
		message string
	}{
		{path: "/missing", status: 404, code: "request_failed", message: "Not Found"},
		{path: "/panic", status: 500, code: "internal_server_error", message: "internal server error"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			resp, err := app.Test(httptest.NewRequest("GET", tt.path, nil))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var body types.ErrorResponse
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			want := types.ErrorResponse{StatusCode: tt.status, ErrorCode: tt.code, Message: tt.message}
			if resp.StatusCode != tt.status || body != want {
				t.Errorf("got %d %+v, want %+v", resp.StatusCode, body, want)
			}
		})
	}
}
