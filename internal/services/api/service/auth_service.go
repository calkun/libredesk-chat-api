package service

import (
	"context"
	"errors"
	"fmt"

	"libredesk-chat-api/internal/services/api/repository"
	"libredesk-chat-api/internal/services/api/types"

	"github.com/supertokens/supertokens-golang/recipe/emailpassword"
	"github.com/supertokens/supertokens-golang/recipe/session"
	sessionerrors "github.com/supertokens/supertokens-golang/recipe/session/errors"
	"github.com/supertokens/supertokens-golang/recipe/session/sessmodels"
	"github.com/supertokens/supertokens-golang/supertokens"
	"go.uber.org/zap"
)

var (
	ErrEmailAlreadyExists     = errors.New("email already exists")
	ErrInvalidCredentials     = errors.New("invalid credentials")
	ErrInvalidSession         = errors.New("invalid session")
	ErrPasswordPolicyViolated = errors.New("password policy violated")
)

const localUserIDClaim = "local_user_id"

// UserStore holds the profile that belongs to each SuperTokens login.
type UserStore interface {
	CreateUser(ctx context.Context, params types.CreateUserParams) (types.User, error)
	GetUserByID(ctx context.Context, id int64) (types.User, error)
	GetUserByEmail(ctx context.Context, email string) (types.User, error)
}

// AuthService keeps passwords and sessions in SuperTokens and profiles in the
// users table.
type AuthService struct {
	users  UserStore
	logger *zap.Logger
}

func NewAuthService(users UserStore, logger *zap.Logger) *AuthService {
	return &AuthService{users: users, logger: logger}
}

// Register creates the SuperTokens login and the users row, then logs in. If
// the row fails, the login is removed again so the email stays usable.
func (s *AuthService) Register(ctx context.Context, req types.RegisterRequest) (types.User, types.SessionTokens, error) {
	if err := validatePasswordWithSuperTokens(req.Password); err != nil {
		return types.User{}, types.SessionTokens{}, err
	}

	signUp, err := emailpassword.SignUp(supertokens.DefaultTenantId, req.Email, req.Password)
	if err != nil {
		return types.User{}, types.SessionTokens{}, fmt.Errorf("sign up: %w", err)
	}
	// SuperTokens returns duplicate email as a response variant, not as err.
	if signUp.EmailAlreadyExistsError != nil {
		return types.User{}, types.SessionTokens{}, ErrEmailAlreadyExists
	}
	if signUp.OK == nil {
		return types.User{}, types.SessionTokens{}, errors.New("sign up: unexpected response")
	}
	loginID := signUp.OK.User.ID

	user, err := s.users.CreateUser(ctx, types.CreateUserParams{Name: req.Name, Email: req.Email})
	if err != nil {
		if deleteErr := supertokens.DeleteUser(loginID); deleteErr != nil {
			s.logger.Error("register: undo failed, the email cannot register until this login is deleted",
				zap.String("supertokens_user_id", loginID), zap.Error(deleteErr))
		}
		if errors.Is(err, repository.ErrEmailAlreadyExists) {
			return types.User{}, types.SessionTokens{}, ErrEmailAlreadyExists
		}
		return types.User{}, types.SessionTokens{}, fmt.Errorf("create user: %w", err)
	}

	tokens, err := createSession(loginID, user.ID)
	return user, tokens, err
}

// Login checks the password and starts a session. An unknown email and a wrong
// password give the same error.
func (s *AuthService) Login(ctx context.Context, req types.LoginRequest) (types.User, types.SessionTokens, error) {
	signIn, err := emailpassword.SignIn(supertokens.DefaultTenantId, req.Email, req.Password)
	if err != nil {
		return types.User{}, types.SessionTokens{}, fmt.Errorf("sign in: %w", err)
	}
	if signIn.OK == nil {
		return types.User{}, types.SessionTokens{}, ErrInvalidCredentials
	}

	user, err := s.users.GetUserByEmail(ctx, req.Email)
	if errors.Is(err, repository.ErrUserNotFound) {
		// Registration is still running, or its undo failed.
		s.logger.Warn("login: account has no users row", zap.String("supertokens_user_id", signIn.OK.User.ID))
		return types.User{}, types.SessionTokens{}, ErrInvalidCredentials
	}
	if err != nil {
		return types.User{}, types.SessionTokens{}, fmt.Errorf("get user: %w", err)
	}

	tokens, err := createSession(signIn.OK.User.ID, user.ID)
	return user, tokens, err
}

// Refresh trades a refresh token for new tokens. ErrInvalidSession means the
// token was refused; any other error says nothing about the session.
func (s *AuthService) Refresh(refreshToken string) (types.SessionTokens, error) {
	container, err := session.RefreshSessionWithoutRequestResponse(refreshToken, new(true), nil)
	if err != nil {
		// Reusing an old refresh token suggests it was stolen, so SuperTokens
		// expects the whole session to end.
		var theft sessionerrors.TokenTheftDetectedError
		if errors.As(err, &theft) {
			if _, revokeErr := session.RevokeSession(theft.Payload.SessionHandle); revokeErr != nil {
				s.logger.Error("refresh: revoke reused session failed", zap.Error(revokeErr))
			}
		}
		return types.SessionTokens{}, sessionError("refresh session", err)
	}
	return sessionTokens(container), nil
}

// Verify checks an access token against SuperTokens, not only its signature,
// so a logged-out session is refused at once.
func (s *AuthService) Verify(accessToken string) (types.Session, error) {
	container, err := session.GetSessionWithoutRequestResponse(accessToken, nil, &sessmodels.VerifySessionOptions{
		// Tokens arrive in headers, which other sites cannot send.
		AntiCsrfCheck: new(false),
		CheckDatabase: new(true),
	})
	if err != nil {
		return types.Session{}, sessionError("verify session", err)
	}

	// JSON numbers arrive as float64.
	userID, ok := container.GetAccessTokenPayload()[localUserIDClaim].(float64)
	if !ok || userID < 1 {
		return types.Session{}, ErrInvalidSession
	}
	verified := types.Session{Handle: container.GetHandle(), UserID: int64(userID)}
	if tokens := container.GetAllSessionTokensDangerously(); tokens.AccessAndFrontendTokenUpdated {
		verified.NewAccessToken = tokens.AccessToken
	}
	return verified, nil
}

func (s *AuthService) Logout(sessionHandle string) error {
	if _, err := session.RevokeSession(sessionHandle); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

func createSession(loginID string, userID int64) (types.SessionTokens, error) {
	container, err := session.CreateNewSessionWithoutRequestResponse(supertokens.DefaultTenantId, loginID,
		map[string]any{localUserIDClaim: userID}, nil, new(true))
	if err != nil {
		return types.SessionTokens{}, fmt.Errorf("create session: %w", err)
	}
	return sessionTokens(container), nil
}

func sessionTokens(container sessmodels.SessionContainer) types.SessionTokens {
	all := container.GetAllSessionTokensDangerously()
	tokens := types.SessionTokens{AccessToken: all.AccessToken}
	if all.RefreshToken != nil {
		tokens.RefreshToken = *all.RefreshToken
	}
	return tokens
}

// sessionError separates a refused token from a failure to check it.
func sessionError(op string, err error) error {
	var (
		unauthorized sessionerrors.UnauthorizedError
		expired      sessionerrors.TryRefreshTokenError
		theft        sessionerrors.TokenTheftDetectedError
	)
	if errors.As(err, &unauthorized) || errors.As(err, &expired) || errors.As(err, &theft) {
		return ErrInvalidSession
	}
	return fmt.Errorf("%s: %w", op, err)
}
