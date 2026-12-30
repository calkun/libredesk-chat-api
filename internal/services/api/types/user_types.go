package types

type User struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	// LibredeskExternalID identifies the customer to Libredesk. It never
	// reaches the app.
	LibredeskExternalID string `json:"-"`
}

type CreateUserParams struct {
	Name  string
	Email string
}
