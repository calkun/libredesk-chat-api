package types

type RegisterRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type UserResponse struct {
	User User `json:"user"`
}

// SessionTokens travel only in response headers.
type SessionTokens struct {
	AccessToken string
	// RefreshToken is empty when the client should keep its current one.
	RefreshToken string
}

// Session is a verified access token.
type Session struct {
	Handle string
	UserID int64
	// NewAccessToken replaces the one just used. It is empty most of the time.
	NewAccessToken string
}
