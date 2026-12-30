package clients

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	libredeskWidgetPath  = "/api/v1/widget/chat"
	libredeskInboxHeader = "X-Libredesk-Inbox-ID"
	libredeskJWTLifetime = 5 * time.Minute
)

var (
	// ErrLibredeskUnauthorized means Libredesk refused the session token, or
	// the JWT when signing in.
	ErrLibredeskUnauthorized = errors.New("libredesk: unauthorized")
	// ErrLibredeskRateLimited means the backend's IP sent too many requests.
	ErrLibredeskRateLimited = errors.New("libredesk: rate limited")
)

// LibredeskError is any refusal by Libredesk. Match ErrLibredeskUnauthorized
// and ErrLibredeskRateLimited with errors.Is.
type LibredeskError struct {
	Op         string
	StatusCode int
	// Type is Libredesk's own error category, for example PermissionException.
	Type string
	// RetryAfter is how long to wait after a rate limit, zero when unknown.
	RetryAfter time.Duration
}

func (e *LibredeskError) Error() string {
	if e.Type == "" {
		return fmt.Sprintf("libredesk %s: status %d", e.Op, e.StatusCode)
	}
	return fmt.Sprintf("libredesk %s: status %d (%s)", e.Op, e.StatusCode, e.Type)
}

func (e *LibredeskError) Is(target error) bool {
	switch target {
	case ErrLibredeskUnauthorized:
		return e.StatusCode == http.StatusUnauthorized
	case ErrLibredeskRateLimited:
		return e.StatusCode == http.StatusTooManyRequests
	}
	return false
}

// LibredeskCustomer identifies a customer to Libredesk.
type LibredeskCustomer struct {
	ExternalUserID string
	Email          string
	FirstName      string
}

type LibredeskConversation struct {
	UUID   string `json:"uuid"`
	Status string `json:"status"`
}

type LibredeskMessage struct {
	UUID             string            `json:"uuid"`
	ConversationUUID string            `json:"conversation_uuid"`
	Content          string            `json:"content"`
	TextContent      string            `json:"text_content"`
	ContentType      string            `json:"content_type"`
	CreatedAt        time.Time         `json:"created_at"`
	Author           LibredeskAuthor   `json:"author"`
	Attachments      []json.RawMessage `json:"attachments"`
}

type LibredeskAuthor struct {
	Type      string `json:"type"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

// FromCustomer reports whether the customer, not an agent, wrote the message.
func (m LibredeskMessage) FromCustomer() bool {
	return m.Author.Type == "contact" || m.Author.Type == "visitor"
}

// LibredeskClient calls Libredesk's Widget API for one live chat inbox.
type LibredeskClient struct {
	http        *Client
	socketURL   string
	inboxID     string
	inboxSecret string

	// Socket timings, shortened by tests.
	joinTimeout  time.Duration
	pingInterval time.Duration
	pongTimeout  time.Duration
}

// NewLibredeskClient builds a client for the inbox. httpClient may be nil.
func NewLibredeskClient(baseURL, inboxID, inboxSecret string, httpClient *http.Client) (*LibredeskClient, error) {
	if inboxID == "" || inboxSecret == "" {
		return nil, errors.New("libredesk inbox id and secret are required")
	}
	parsed, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("libredesk url must be an http or https url")
	}
	client, err := NewClient(parsed.String(), map[string]string{libredeskInboxHeader: inboxID}, httpClient)
	if err != nil {
		return nil, err
	}

	// http becomes ws, https becomes wss.
	parsed.Scheme = strings.Replace(parsed.Scheme, "http", "ws", 1)
	return &LibredeskClient{
		http:         client,
		socketURL:    parsed.JoinPath("widget", "ws").String(),
		inboxID:      inboxID,
		inboxSecret:  inboxSecret,
		joinTimeout:  10 * time.Second,
		pingInterval: 10 * time.Second,
		pongTimeout:  30 * time.Second,
	}, nil
}

// SignIn exchanges a short-lived JWT for the customer's session token.
func (c *LibredeskClient) SignIn(ctx context.Context, customer LibredeskCustomer) (string, error) {
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"external_user_id": customer.ExternalUserID,
		"email":            customer.Email,
		"first_name":       customer.FirstName,
		"exp":              time.Now().Add(libredeskJWTLifetime).Unix(),
	}).SignedString([]byte(c.inboxSecret))
	if err != nil {
		return "", fmt.Errorf("sign libredesk jwt: %w", err)
	}

	var data struct {
		SessionToken string `json:"session_token"`
	}
	if err := c.call(ctx, "sign in", http.MethodPost, "/auth/exchange", "", map[string]string{"jwt": signed}, &data); err != nil {
		return "", err
	}
	if data.SessionToken == "" {
		return "", errors.New("libredesk sign in: response has no session token")
	}
	return data.SessionToken, nil
}

// ListConversations returns the customer's conversations, newest first.
func (c *LibredeskClient) ListConversations(ctx context.Context, token string) ([]LibredeskConversation, error) {
	var data []LibredeskConversation
	err := c.call(ctx, "list conversations", http.MethodGet, "/conversations", token, nil, &data)
	return data, err
}

// StartConversation opens a conversation with its first message and returns
// the conversation and its messages.
func (c *LibredeskClient) StartConversation(ctx context.Context, token, message string) (LibredeskConversation, []LibredeskMessage, error) {
	var data struct {
		Conversation LibredeskConversation `json:"conversation"`
		Messages     []LibredeskMessage    `json:"messages"`
	}
	err := c.call(ctx, "start conversation", http.MethodPost, "/conversations/init", token, map[string]string{"message": message}, &data)
	return data.Conversation, data.Messages, err
}

// GetMessages returns the conversation's last 400 messages in no set order.
func (c *LibredeskClient) GetMessages(ctx context.Context, token, conversationUUID string) ([]LibredeskMessage, error) {
	var data struct {
		Messages []LibredeskMessage `json:"messages"`
	}
	err := c.call(ctx, "get messages", http.MethodGet, "/conversations/"+url.PathEscape(conversationUUID), token, nil, &data)
	return data.Messages, err
}

// SendMessage adds a customer message and returns it as stored. Libredesk has
// no duplicate protection, so never repeat a call that may have arrived.
func (c *LibredeskClient) SendMessage(ctx context.Context, token, conversationUUID, message string) (LibredeskMessage, error) {
	var data LibredeskMessage
	err := c.call(ctx, "send message", http.MethodPost, "/conversations/"+url.PathEscape(conversationUUID)+"/message", token, map[string]string{"message": message}, &data)
	return data, err
}

func (c *LibredeskClient) call(ctx context.Context, op, method, path, token string, body, out any) error {
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := c.http.Do(ctx, method, libredeskWidgetPath+path, token, body, &envelope); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			return newLibredeskError(op, apiErr.StatusCode, apiErr.Header, apiErr.Body)
		}
		return fmt.Errorf("libredesk %s: %w", op, err)
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("libredesk %s: decode data: %w", op, err)
	}
	return nil
}

func newLibredeskError(op string, status int, header http.Header, body []byte) *LibredeskError {
	result := &LibredeskError{Op: op, StatusCode: status}
	var envelope struct {
		ErrorType string `json:"error_type"`
	}
	// Only a plain word is kept, so nothing echoed from the request gets out.
	if json.Unmarshal(body, &envelope) == nil && isPlainWord(envelope.ErrorType) {
		result.Type = envelope.ErrorType
	}
	if seconds, err := strconv.Atoi(header.Get("Retry-After")); err == nil && seconds > 0 {
		result.RetryAfter = time.Duration(seconds) * time.Second
	}
	return result
}

func isPlainWord(value string) bool {
	if value == "" || len(value) > 40 {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '_' {
			return false
		}
	}
	return true
}
