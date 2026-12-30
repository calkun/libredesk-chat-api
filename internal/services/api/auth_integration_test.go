package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"libredesk-chat-api/internal/services/api/repository"
	"libredesk-chat-api/internal/services/api/service"
	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/testutil/pgtest"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// superTokensURIEnv names the SuperTokens core the tests use. They create
// logins with random emails there. Tests skip when it is not set.
const superTokensURIEnv = "TEST_SUPERTOKENS_CONNECTION_URI"

const testPassword = "Passw0rd-test"

// newTestService builds the whole API on a throwaway database.
func newTestService(t *testing.T, change func(*Deps)) *Service {
	t.Helper()
	uri := os.Getenv(superTokensURIEnv)
	if uri == "" {
		t.Skip(superTokensURIEnv + " is not set")
	}
	deps := Deps{Logger: zap.NewNop(), Port: "0", DB: pgtest.NewMigratedPool(t), SuperTokensConnectionURI: uri}
	if change != nil {
		change(&deps)
	}
	svc, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

type testResponse struct {
	Status       int
	Raw          string
	AccessToken  string
	RefreshToken string
	Body         struct {
		StatusCode int             `json:"status_code"`
		ErrorCode  string          `json:"error_code"`
		Data       json.RawMessage `json:"data"`
	}
}

func (r testResponse) user(t *testing.T) types.User {
	t.Helper()
	var data types.UserResponse
	if err := json.Unmarshal(r.Body.Data, &data); err != nil {
		t.Fatal(err)
	}
	return data.User
}

func call(t *testing.T, svc *Service, method, path, token string, body any) testResponse {
	t.Helper()
	payload := ""
	switch typed := body.(type) {
	case nil:
	case string:
		payload = typed
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			t.Fatal(err)
		}
		payload = string(encoded)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := svc.app.Test(req, fiber.TestConfig{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	result := testResponse{Status: resp.StatusCode, AccessToken: resp.Header.Get("St-Access-Token"), RefreshToken: resp.Header.Get("St-Refresh-Token")}
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatalf("%s %s: body is not JSON: %v", method, path, err)
	}
	result.Raw = string(raw)
	if err := json.Unmarshal(raw, &result.Body); err != nil {
		t.Fatal(err)
	}
	if result.Body.StatusCode != resp.StatusCode {
		t.Errorf("%s %s: status_code = %d, HTTP status = %d", method, path, result.Body.StatusCode, resp.StatusCode)
	}
	return result
}

func expect(t *testing.T, got testResponse, status int, errorCode string) {
	t.Helper()
	if got.Status != status || got.Body.ErrorCode != errorCode {
		t.Fatalf("got %d %q, want %d %q", got.Status, got.Body.ErrorCode, status, errorCode)
	}
}

func randomEmail() string { return "test-" + uuid.NewString() + "@example.com" }

func register(t *testing.T, svc *Service, name string) (testResponse, types.User) {
	t.Helper()
	resp := call(t, svc, "POST", "/auth/register", "", types.RegisterRequest{Name: name, Email: randomEmail(), Password: testPassword})
	expect(t, resp, http.StatusCreated, "")
	return resp, resp.user(t)
}

func TestAccountLifecycle(t *testing.T) {
	svc := newTestService(t, nil)
	email := randomEmail()

	registered := call(t, svc, "POST", "/auth/register", "", types.RegisterRequest{
		Name: "  Ada  ", Email: " " + strings.ToUpper(email) + " ", Password: testPassword,
	})
	expect(t, registered, http.StatusCreated, "")
	user := registered.user(t)
	if user.ID < 1 || user.Name != "Ada" || user.Email != email {
		t.Errorf("user = %+v", user)
	}
	if registered.AccessToken == "" || registered.RefreshToken == "" {
		t.Fatal("register returned no session tokens")
	}

	profile := call(t, svc, "GET", "/user/profile", registered.AccessToken, nil)
	expect(t, profile, http.StatusOK, "")
	if profile.user(t) != user {
		t.Errorf("profile = %s", profile.Raw)
	}

	refreshed := call(t, svc, "POST", "/auth/refresh", registered.RefreshToken, nil)
	expect(t, refreshed, http.StatusOK, "")
	if refreshed.AccessToken == "" {
		t.Fatal("refresh returned no access token")
	}
	expect(t, call(t, svc, "GET", "/user/profile", refreshed.AccessToken, nil), http.StatusOK, "")

	expect(t, call(t, svc, "GET", "/ws", refreshed.AccessToken, nil), http.StatusUpgradeRequired, "request_failed")

	loggedOut := call(t, svc, "POST", "/auth/logout", refreshed.AccessToken, nil)
	expect(t, loggedOut, http.StatusOK, "")
	for name, token := range map[string]string{"first": registered.AccessToken, "refreshed": refreshed.AccessToken} {
		if got := call(t, svc, "GET", "/user/profile", token, nil); got.Status != http.StatusUnauthorized {
			t.Errorf("%s access token still works after logout: %d", name, got.Status)
		}
		expect(t, call(t, svc, "GET", "/ws", token, nil), http.StatusUnauthorized, "unauthorized")
	}
	expect(t, call(t, svc, "POST", "/auth/refresh", refreshed.RefreshToken, nil), http.StatusUnauthorized, "invalid_session")

	again := call(t, svc, "POST", "/auth/login", "", types.LoginRequest{Email: strings.ToUpper(email), Password: testPassword})
	expect(t, again, http.StatusOK, "")
	if again.user(t) != user {
		t.Errorf("login user = %s", again.Raw)
	}
	expect(t, call(t, svc, "GET", "/user/profile", again.AccessToken, nil), http.StatusOK, "")
}

func TestAccountErrors(t *testing.T) {
	svc := newTestService(t, nil)
	session, user := register(t, svc, "Ada")
	valid := func(change func(*types.RegisterRequest)) types.RegisterRequest {
		req := types.RegisterRequest{Name: "Bob", Email: randomEmail(), Password: testPassword}
		change(&req)
		return req
	}

	tests := []struct {
		name, method, path, token string
		body                      any
		status                    int
		code                      string
	}{
		{name: "register malformed", method: "POST", path: "/auth/register", body: "{", status: 400, code: "invalid_request_body"},
		{name: "register blank name", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Name = " " }), status: 400, code: "invalid_request_body"},
		{name: "register long name", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Name = strings.Repeat("é", 65) }), status: 400, code: "invalid_request_body"},
		{name: "register NUL name", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Name = "a\x00b" }), status: 400, code: "invalid_request_body"},
		{name: "register no password", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Password = "" }), status: 400, code: "invalid_request_body"},
		{name: "register bad email", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Email = "ada@localhost" }), status: 400, code: "invalid_email_format"},
		{name: "register display-name email", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Email = "Ada <ada@example.com>" }), status: 400, code: "invalid_email_format"},
		{name: "register long email", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Email = strings.Repeat("a", 250) + "@example.com" }), status: 400, code: "invalid_email_format"},
		{name: "register short password", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Password = "abc123" }), status: 400, code: "invalid_password"},
		{name: "register password without number", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Password = "abcdefghij" }), status: 400, code: "invalid_password"},
		{name: "register password too long", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Password = strings.Repeat("a1", 50) }), status: 400, code: "invalid_password"},
		{name: "register taken email", method: "POST", path: "/auth/register", body: valid(func(r *types.RegisterRequest) { r.Email = user.Email }), status: 409, code: "email_already_registered"},
		{name: "login malformed", method: "POST", path: "/auth/login", body: "[]", status: 400, code: "invalid_request_body"},
		{name: "login no password", method: "POST", path: "/auth/login", body: types.LoginRequest{Email: user.Email}, status: 400, code: "invalid_request_body"},
		{name: "refresh no token", method: "POST", path: "/auth/refresh", status: 401, code: "invalid_session"},
		{name: "refresh bad token", method: "POST", path: "/auth/refresh", token: "nonsense", status: 401, code: "invalid_session"},
		{name: "refresh with access token", method: "POST", path: "/auth/refresh", token: session.AccessToken, status: 401, code: "invalid_session"},
		{name: "logout no token", method: "POST", path: "/auth/logout", status: 401, code: "unauthorized"},
		{name: "profile no token", method: "GET", path: "/user/profile", status: 401, code: "unauthorized"},
		{name: "profile bad token", method: "GET", path: "/user/profile", token: "nonsense", status: 401, code: "unauthorized"},
		{name: "profile forged token", method: "GET", path: "/user/profile", token: session.AccessToken[:len(session.AccessToken)-8] + "AAAAAAAA", status: 401, code: "unauthorized"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expect(t, call(t, svc, tt.method, tt.path, tt.token, tt.body), tt.status, tt.code)
		})
	}

	t.Run("wrong password and unknown email look the same", func(t *testing.T) {
		wrong := call(t, svc, "POST", "/auth/login", "", types.LoginRequest{Email: user.Email, Password: "Wrong-passw0rd"})
		unknown := call(t, svc, "POST", "/auth/login", "", types.LoginRequest{Email: randomEmail(), Password: "Wrong-passw0rd"})
		expect(t, wrong, http.StatusUnauthorized, "invalid_credentials")
		if wrong.Status != unknown.Status || wrong.Raw != unknown.Raw {
			t.Errorf("responses differ:\n%d %s\n%d %s", wrong.Status, wrong.Raw, unknown.Status, unknown.Raw)
		}
	})
}

type failingUserStore struct{ service.UserStore }

func (failingUserStore) CreateUser(context.Context, types.CreateUserParams) (types.User, error) {
	return types.User{}, errors.New("database is down")
}

func TestRegisterUndoesLoginWhenUserRowFails(t *testing.T) {
	svc := newTestService(t, nil)
	users := repository.NewUserRepository(svc.deps.DB)
	req := types.RegisterRequest{Name: "Ada", Email: randomEmail(), Password: testPassword}

	if _, _, err := service.NewAuthService(failingUserStore{users}, zap.NewNop()).Register(t.Context(), req); err == nil {
		t.Fatal("Register succeeded without a users row")
	}
	expect(t, call(t, svc, "POST", "/auth/login", "", types.LoginRequest{Email: req.Email, Password: req.Password}), http.StatusUnauthorized, "invalid_credentials")
	expect(t, call(t, svc, "POST", "/auth/register", "", req), http.StatusCreated, "")
}
