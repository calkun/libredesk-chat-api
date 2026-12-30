package router

import (
	"libredesk-chat-api/internal/services/api/handler"
	"libredesk-chat-api/internal/services/api/middleware"

	"github.com/gofiber/fiber/v3"
)

const BasePath = "/api/v1"

// Handlers are the handlers behind the v1 routes.
type Handlers struct {
	Auth *handler.AuthHandler
	User *handler.UserHandler
}

func RegisterV1Routes(app *fiber.App, handlers Handlers, auth *middleware.AuthMiddleware) {
	apiRoute := app.Group(BasePath)

	authRoute := apiRoute.Group("/auth")
	authRoute.Post("/register", handlers.Auth.Register)
	authRoute.Post("/login", handlers.Auth.Login)
	authRoute.Post("/refresh", handlers.Auth.Refresh)
	authRoute.Post("/logout", auth.VerifySession, handlers.Auth.Logout)

	apiRoute.Get("/user/profile", auth.VerifySession, handlers.User.Profile)
}
