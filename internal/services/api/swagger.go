package api

//go:generate go run github.com/swaggo/swag/cmd/swag@v1.16.6 init --dir . --generalInfo swagger.go --output docs --outputTypes yaml --parseInternal

// @title						Libredesk Chat API
// @version					1.0
// @description				Accounts and chat for the Libredesk trial app.
// @BasePath					/api/v1
// @securityDefinitions.apiKey	Bearer
// @in							header
// @name						Authorization
// @description				The access token with the `Bearer ` prefix.
func swaggerInfo() {}
