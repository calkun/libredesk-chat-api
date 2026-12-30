package clients

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"libredesk-chat-api/internal/testutil/fakelibredesk"
)

var testCustomer = LibredeskCustomer{ExternalUserID: "ext-1", Email: "ada@example.com", FirstName: "Ada"}

func newTestClient(t *testing.T, fake *fakelibredesk.Server) *LibredeskClient {
	t.Helper()
	client, err := NewLibredeskClient(fake.URL+"/", fakelibredesk.InboxID, fakelibredesk.InboxSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func signIn(t *testing.T, client *LibredeskClient) string {
	t.Helper()
	token, err := client.SignIn(t.Context(), testCustomer)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestNewLibredeskClientRejectsBadSettings(t *testing.T) {
	for _, args := range [][3]string{
		{"http://localhost", "", "secret"},
		{"http://localhost", "inbox", ""},
		{"localhost:9000", "inbox", "secret"},
		{"", "inbox", "secret"},
	} {
		if _, err := NewLibredeskClient(args[0], args[1], args[2], nil); err == nil {
			t.Errorf("NewLibredeskClient(%q, %q, ...) succeeded", args[0], args[1])
		}
	}
}

func TestLibredeskConversationCalls(t *testing.T) {
	fake := fakelibredesk.New(t)
	client := newTestClient(t, fake)
	ctx := t.Context()
	token := signIn(t, client)

	claims := fake.Claims()
	if claims["external_user_id"] != "ext-1" || claims["email"] != "ada@example.com" || claims["first_name"] != "Ada" {
		t.Errorf("claims = %v", claims)
	}
	expires, err := claims.GetExpirationTime()
	if err != nil || expires == nil {
		t.Fatalf("exp claim: %v, %v", expires, err)
	}
	if left := time.Until(expires.Time); left <= 0 || left > 5*time.Minute {
		t.Errorf("JWT expires in %v, want within 5 minutes", left)
	}

	conversations, err := client.ListConversations(ctx, token)
	if err != nil || len(conversations) != 0 {
		t.Fatalf("ListConversations = %v, %v, want none", conversations, err)
	}
	conversation, messages, err := client.StartConversation(ctx, token, "Hello")
	if err != nil {
		t.Fatal(err)
	}
	if conversation.UUID == "" || len(messages) != 1 || messages[0].Content != "Hello" || !messages[0].FromCustomer() {
		t.Fatalf("StartConversation = %+v, %+v", conversation, messages)
	}
	sent, err := client.SendMessage(ctx, token, conversation.UUID, "Again")
	if err != nil || sent.UUID == "" || sent.TextContent != "Again" || sent.CreatedAt.IsZero() {
		t.Fatalf("SendMessage = %+v, %v", sent, err)
	}
	messages, err = client.GetMessages(ctx, token, conversation.UUID)
	if err != nil || len(messages) != 2 {
		t.Fatalf("GetMessages = %+v, %v", messages, err)
	}
	conversations, err = client.ListConversations(ctx, token)
	if err != nil || len(conversations) != 1 || conversations[0].UUID != conversation.UUID {
		t.Fatalf("ListConversations = %+v, %v", conversations, err)
	}
}

func TestLibredeskErrorsAreTypedAndHideCredentials(t *testing.T) {
	fake := fakelibredesk.New(t)
	client := newTestClient(t, fake)
	const token = "super-private-session-token"

	// Answers with everything it was sent, as a careless upstream might.
	echo := func(status int) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, r *http.Request) bool {
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error_type":"` + r.Header.Get("Authorization") + `","message":`))
			_, _ = w.Write(append(body, '}'))
			return true
		}
	}

	tests := []struct {
		name   string
		status int
		is     error
	}{
		{name: "unauthorized", status: 401, is: ErrLibredeskUnauthorized},
		{name: "rate limited", status: 429, is: ErrLibredeskRateLimited},
		{name: "server error", status: 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake.SetHook(echo(tt.status))
			_, listErr := client.ListConversations(t.Context(), token)
			_, signInErr := client.SignIn(t.Context(), testCustomer)
			for _, err := range []error{listErr, signInErr} {
				var libredeskErr *LibredeskError
				if !errors.As(err, &libredeskErr) || libredeskErr.StatusCode != tt.status {
					t.Fatalf("error = %v, want LibredeskError %d", err, tt.status)
				}
				for _, sentinel := range []error{ErrLibredeskUnauthorized, ErrLibredeskRateLimited} {
					if errors.Is(err, sentinel) != (sentinel == tt.is) {
						t.Errorf("errors.Is(%v, %v) is wrong", err, sentinel)
					}
				}
				if libredeskErr.RetryAfter != 7*time.Second {
					t.Errorf("RetryAfter = %v", libredeskErr.RetryAfter)
				}
				for _, private := range []string{token, fakelibredesk.InboxSecret, "eyJ"} {
					if strings.Contains(err.Error(), private) {
						t.Errorf("error contains a credential: %v", err)
					}
				}
			}
		})
	}
}

func TestLibredeskTimeout(t *testing.T) {
	fake := fakelibredesk.New(t)
	fake.SetHook(func(_ http.ResponseWriter, r *http.Request) bool {
		<-r.Context().Done()
		return true
	})
	client, err := NewLibredeskClient(fake.URL, fakelibredesk.InboxID, fakelibredesk.InboxSecret, &http.Client{Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ListConversations(t.Context(), "token")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want a deadline error", err)
	}
}
