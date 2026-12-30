// Package fakelibredesk is an in-memory Libredesk for tests. It follows the
// Widget API of v2.10.0, including who may read which conversation.
package fakelibredesk

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const (
	InboxID     = "0b8f3a52-6f0e-4b0e-9d57-2f6f0a1c7e11"
	InboxSecret = "fake-inbox-secret"

	apiPath = "/api/v1/widget/chat"
)

type Message struct {
	UUID             string    `json:"uuid"`
	ConversationUUID string    `json:"conversation_uuid"`
	Content          string    `json:"content"`
	TextContent      string    `json:"text_content"`
	ContentType      string    `json:"content_type"`
	CreatedAt        time.Time `json:"created_at"`
	Author           Author    `json:"author"`
	Attachments      []any     `json:"attachments"`
}

type Author struct {
	Type      string `json:"type"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type conversation struct {
	uuid     string
	owner    string
	messages []Message
}

type socket struct {
	conn  *websocket.Conn
	owner string
	mu    sync.Mutex
}

func (s *socket) write(frameType string, data any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.conn.WriteJSON(map[string]any{"type": frameType, "data": data})
}

// Server is the fake. Change its behaviour with the methods, not the fields.
type Server struct {
	URL string

	mu            sync.Mutex
	hook          func(w http.ResponseWriter, r *http.Request) bool
	claims        jwt.MapClaims
	names         map[string]string // external user id -> first name
	sessions      map[string]string // token -> external user id
	conversations []*conversation
	sockets       map[*socket]struct{}
	rejectJoins   bool
	silent        bool
	pings         int
	lastCreated   time.Time
	requests      map[string]int
}

// New starts a fake that stops when the test ends.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{
		names:    map[string]string{},
		sessions: map[string]string{},
		sockets:  map[*socket]struct{}{},
		requests: map[string]int{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+apiPath+"/auth/exchange", s.signIn)
	mux.HandleFunc("GET "+apiPath+"/conversations", s.withSession(s.list))
	mux.HandleFunc("POST "+apiPath+"/conversations/init", s.withSession(s.start))
	mux.HandleFunc("GET "+apiPath+"/conversations/{uuid}", s.withSession(s.get))
	mux.HandleFunc("POST "+apiPath+"/conversations/{uuid}/message", s.withSession(s.send))
	mux.HandleFunc("GET /widget/ws", s.serveSocket)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests[r.Method+" "+strings.TrimPrefix(r.URL.Path, apiPath)]++
		hook := s.hook
		s.mu.Unlock()
		if hook != nil && hook(w, r) {
			return
		}
		if r.URL.Path != "/widget/ws" && r.Header.Get("X-Libredesk-Inbox-ID") != InboxID {
			fail(w, http.StatusBadRequest, "InputException")
			return
		}
		mux.ServeHTTP(w, r)
	}))
	s.URL = server.URL
	t.Cleanup(func() {
		s.DropSockets()
		server.Close()
	})
	return s
}

// SetHook runs hook before every request. Returning true means it answered.
func (s *Server) SetHook(hook func(w http.ResponseWriter, r *http.Request) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hook = hook
}

// Requests counts requests, for example "POST /conversations/init" or
// "GET /widget/ws".
func (s *Server) Requests(route string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[route]
}

// Claims returns the claims of the last accepted JWT.
func (s *Server) Claims() jwt.MapClaims {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.claims
}

// ExpireSessions makes every session token invalid.
func (s *Server) ExpireSessions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.sessions)
}

func (s *Server) RejectJoins(reject bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rejectJoins = reject
}

// SetSilent stops pongs, like a connection that died without closing.
func (s *Server) SetSilent(silent bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.silent = silent
}

func (s *Server) Pings() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pings
}

// OpenSockets counts joined sockets.
func (s *Server) OpenSockets() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sockets)
}

// DropSockets closes every joined socket without warning.
func (s *Server) DropSockets() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for open := range s.sockets {
		_ = open.conn.Close()
	}
}

// ConversationCount counts conversations of all customers.
func (s *Server) ConversationCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conversations)
}

// MessageCount counts stored messages of all customers.
func (s *Server) MessageCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, c := range s.conversations {
		count += len(c.messages)
	}
	return count
}

// AgentReply stores a reply in the customer's newest conversation and pushes it
// to their joined sockets, like an agent answering in the dashboard.
func (s *Server) AgentReply(t testing.TB, externalUserID, content, text string, attachments ...any) Message {
	t.Helper()
	s.mu.Lock()
	target := s.newest(externalUserID)
	if target == nil {
		s.mu.Unlock()
		t.Fatalf("fakelibredesk: no conversation for %s", externalUserID)
	}
	message := Message{
		UUID: uuid.NewString(), ConversationUUID: target.uuid,
		Content: content, TextContent: text, ContentType: "html",
		CreatedAt:   s.nextCreated(),
		Author:      Author{Type: "agent", FirstName: "Agent", LastName: "Smith"},
		Attachments: attachments,
	}
	target.messages = append(target.messages, message)
	var receivers []*socket
	for open := range s.sockets {
		if open.owner == externalUserID {
			receivers = append(receivers, open)
		}
	}
	s.mu.Unlock()
	for _, receiver := range receivers {
		receiver.write("typing", map[string]any{"is_typing": false})
		receiver.write("new_message", message)
	}
	return message
}

// nextCreated never repeats a time, which the coarse Windows clock would.
func (s *Server) nextCreated() time.Time {
	now := time.Now().UTC()
	if !now.After(s.lastCreated) {
		now = s.lastCreated.Add(time.Microsecond)
	}
	s.lastCreated = now
	return now
}

func (s *Server) newest(owner string) *conversation {
	for i := len(s.conversations) - 1; i >= 0; i-- {
		if s.conversations[i].owner == owner {
			return s.conversations[i]
		}
	}
	return nil
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JWT string `json:"jwt"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(req.JWT, claims, func(*jwt.Token) (any, error) { return []byte(InboxSecret), nil },
		jwt.WithExpirationRequired(), jwt.WithValidMethods([]string{"HS256"})); err != nil {
		fail(w, http.StatusUnauthorized, "UnauthorizedException")
		return
	}
	externalID, _ := claims["external_user_id"].(string)
	email, _ := claims["email"].(string)
	name, _ := claims["first_name"].(string)
	if externalID == "" || email == "" || name == "" {
		fail(w, http.StatusBadRequest, "InputException")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.claims = claims
	s.names[externalID] = name
	for token, owner := range s.sessions {
		if owner == externalID {
			succeed(w, map[string]any{"session_token": token})
			return
		}
	}
	token := uuid.NewString()
	s.sessions[token] = externalID
	succeed(w, map[string]any{"session_token": token})
}

func (s *Server) withSession(next func(w http.ResponseWriter, r *http.Request, owner string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		owner, ok := s.sessions[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		if !ok {
			fail(w, http.StatusUnauthorized, "UnauthorizedException")
			return
		}
		next(w, r, owner)
	}
}

func (s *Server) list(w http.ResponseWriter, _ *http.Request, owner string) {
	list := []map[string]string{}
	for i := len(s.conversations) - 1; i >= 0; i-- {
		if c := s.conversations[i]; c.owner == owner {
			list = append(list, map[string]string{"uuid": c.uuid, "status": "Open"})
		}
	}
	succeed(w, list)
}

func (s *Server) start(w http.ResponseWriter, r *http.Request, owner string) {
	if s.newest(owner) != nil {
		fail(w, http.StatusForbidden, "PermissionException")
		return
	}
	created := &conversation{uuid: uuid.NewString(), owner: owner}
	s.conversations = append(s.conversations, created)
	s.store(created, r)
	succeed(w, map[string]any{"conversation": map[string]string{"uuid": created.uuid, "status": "Open"}, "messages": created.messages})
}

func (s *Server) get(w http.ResponseWriter, r *http.Request, owner string) {
	found := s.owned(w, r, owner)
	if found == nil {
		return
	}
	// Newest first, so callers that forget to sort fail.
	messages := make([]Message, 0, len(found.messages))
	for i := len(found.messages) - 1; i >= 0; i-- {
		messages = append(messages, found.messages[i])
	}
	succeed(w, map[string]any{"conversation": map[string]string{"uuid": found.uuid, "status": "Open"}, "messages": messages})
}

func (s *Server) send(w http.ResponseWriter, r *http.Request, owner string) {
	if found := s.owned(w, r, owner); found != nil {
		succeed(w, s.store(found, r))
	}
}

func (s *Server) owned(w http.ResponseWriter, r *http.Request, owner string) *conversation {
	for _, c := range s.conversations {
		if c.uuid == r.PathValue("uuid") {
			if c.owner != owner {
				fail(w, http.StatusForbidden, "PermissionException")
				return nil
			}
			return c
		}
	}
	fail(w, http.StatusNotFound, "NotFoundException")
	return nil
}

func (s *Server) store(target *conversation, r *http.Request) Message {
	var req struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	message := Message{
		UUID: uuid.NewString(), ConversationUUID: target.uuid,
		Content: req.Message, TextContent: req.Message, ContentType: "text",
		CreatedAt:   s.nextCreated(),
		Author:      Author{Type: "contact", FirstName: s.names[target.owner]},
		Attachments: []any{},
	}
	target.messages = append(target.messages, message)
	return message
}

func (s *Server) serveSocket(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	client := &socket{conn: conn}
	defer func() {
		_ = conn.Close()
		s.mu.Lock()
		delete(s.sockets, client)
		s.mu.Unlock()
	}()

	for {
		var frame struct {
			Type  string `json:"type"`
			Token string `json:"token"`
			Data  struct {
				InboxID string `json:"inbox_id"`
			} `json:"data"`
		}
		_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
		if err := conn.ReadJSON(&frame); err != nil {
			return
		}
		s.mu.Lock()
		owner, known := s.sessions[frame.Token]
		rejected, silent := s.rejectJoins, s.silent
		switch {
		case frame.Type == "ping":
			s.pings++
		case frame.Type == "join" && known && !rejected && frame.Data.InboxID == InboxID:
			client.owner = owner
			s.sockets[client] = struct{}{}
		}
		s.mu.Unlock()

		switch frame.Type {
		case "ping":
			if !silent {
				client.write("pong", nil)
			}
		case "join":
			if known && !rejected && frame.Data.InboxID == InboxID {
				client.write("joined", map[string]string{"message": "namaste!"})
			} else {
				client.write("error", map[string]string{"message": "Failed to join conversation"})
			}
		}
	}
}

func succeed(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": data})
}

func fail(w http.ResponseWriter, status int, errorType string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "error", "message": "refused", "error_type": errorType})
}
