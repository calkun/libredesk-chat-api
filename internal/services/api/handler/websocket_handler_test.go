package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"libredesk-chat-api/internal/clients"
	"libredesk-chat-api/internal/services/api/middleware"
	"libredesk-chat-api/internal/services/api/service"
	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/testutil/fakelibredesk"

	"github.com/gofiber/fiber/v3"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// fakeAccounts accepts the tokens "customer-1" and "customer-2".
type fakeAccounts struct{ service.UserStore }

func (fakeAccounts) Verify(token string) (types.Session, error) {
	var id int64
	if _, err := fmt.Sscanf(token, "customer-%d", &id); err != nil {
		return types.Session{}, service.ErrInvalidSession
	}
	return types.Session{UserID: id}, nil
}

func (fakeAccounts) GetUserByID(_ context.Context, id int64) (types.User, error) {
	return types.User{ID: id, Name: "Customer", Email: "c@example.com", LibredeskExternalID: fmt.Sprintf("ext-%d", id)}, nil
}

type webSocketTest struct {
	fake    *fakelibredesk.Server
	chat    *service.ChatService
	handler *WebSocketHandler
	url     string
}

func newWebSocketTest(t *testing.T, configured bool) *webSocketTest {
	t.Helper()
	test := &webSocketTest{fake: fakelibredesk.New(t)}
	var libredesk *clients.LibredeskClient
	if configured {
		var err error
		if libredesk, err = clients.NewLibredeskClient(test.fake.URL, fakelibredesk.InboxID, fakelibredesk.InboxSecret, nil); err != nil {
			t.Fatal(err)
		}
	}
	test.chat = service.NewChatService(libredesk, fakeAccounts{}, zap.NewNop())
	test.handler = NewWebSocketHandler(test.chat, zap.NewNop())

	app := fiber.New()
	app.Get("/ws", middleware.NewAuthMiddleware(fakeAccounts{}, zap.NewNop()).VerifySession, test.handler.Connect)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	test.url = "ws://" + listener.Addr().String() + "/ws"
	go func() { _ = app.Listener(listener, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() {
		test.handler.Stop()
		if err := app.ShutdownWithTimeout(5 * time.Second); err != nil {
			t.Errorf("shutdown: %v", err)
		}
		test.handler.Wait()
	})
	return test
}

func (w *webSocketTest) dial(t *testing.T, token string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(w.url, http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func (w *webSocketTest) subscribe(t *testing.T, token string) *websocket.Conn {
	t.Helper()
	conn := w.dial(t, token)
	write(t, conn, `{"action":"subscribe","topic":"chat-messages"}`)
	wantRaw(t, conn, `{"type":"event","topic":"chat-messages","data":{"refresh":true}}`)
	return conn
}

func write(t *testing.T, conn *websocket.Conn, raw string) {
	t.Helper()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(raw)); err != nil {
		t.Fatal(err)
	}
}

func readRaw(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

func wantRaw(t *testing.T, conn *websocket.Conn, want string) {
	t.Helper()
	if got := readRaw(t, conn); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func wantReply(t *testing.T, conn *websocket.Conn, sent fakelibredesk.Message) {
	t.Helper()
	var got types.WebSocketMessage
	if err := json.Unmarshal([]byte(readRaw(t, conn)), &got); err != nil {
		t.Fatal(err)
	}
	if got.Type != "event" || got.Data == nil || got.Data.Message == nil || got.Data.Message.ID != sent.UUID {
		t.Fatalf("got %+v, want message %s", got, sent.UUID)
	}
}

func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (w *webSocketTest) startChat(t *testing.T, userID int64) {
	t.Helper()
	if _, err := w.chat.Send(t.Context(), userID, "Hello"); err != nil {
		t.Fatal(err)
	}
}

func TestWebSocketHandshake(t *testing.T) {
	test := newWebSocketTest(t, true)
	for name, header := range map[string]http.Header{"bad token": {"Authorization": {"Bearer nonsense"}}, "no token": {}} {
		_, resp, err := websocket.DefaultDialer.Dial(test.url, header)
		if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: err = %v, resp = %v, want 401 before the upgrade", name, err, resp)
		}
	}

	req, _ := http.NewRequestWithContext(t.Context(), "GET", strings.Replace(test.url, "ws", "http", 1), nil)
	req.Header.Set("Authorization", "Bearer customer-1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Errorf("plain GET = %d, want 426", resp.StatusCode)
	}
}

func TestWebSocketDeliversToEveryDeviceOfOneCustomer(t *testing.T) {
	test := newWebSocketTest(t, true)
	test.startChat(t, 1)
	test.startChat(t, 2)
	phone, tablet := test.subscribe(t, "customer-1"), test.subscribe(t, "customer-1")
	other := test.subscribe(t, "customer-2")

	reply := test.fake.AgentReply(t, "ext-1", "<p>Hi</p>", "Hi")
	wantReply(t, phone, reply)
	wantReply(t, tablet, reply)
	// The other customer's first message is their own.
	wantReply(t, other, test.fake.AgentReply(t, "ext-2", "<p>Yours</p>", "Yours"))

	_ = phone.Close()
	eventually(t, "the phone's Libredesk socket to close", func() bool { return test.fake.OpenSockets() == 2 })
	wantReply(t, tablet, test.fake.AgentReply(t, "ext-1", "<p>Still here</p>", "Still here"))
}

func TestWebSocketReportsDropAndRecovery(t *testing.T) {
	test := newWebSocketTest(t, true)
	test.startChat(t, 1)
	conn := test.subscribe(t, "customer-1")
	test.fake.DropSockets()
	wantRaw(t, conn, `{"type":"event","topic":"chat-messages","data":{"live":false}}`)
	wantRaw(t, conn, `{"type":"event","topic":"chat-messages","data":{"refresh":true}}`)
	wantReply(t, conn, test.fake.AgentReply(t, "ext-1", "<p>Back</p>", "Back"))
}

func TestWebSocketCommands(t *testing.T) {
	test := newWebSocketTest(t, true)
	test.startChat(t, 1)
	conn := test.dial(t, "customer-1")
	write(t, conn, `nonsense`)
	wantRaw(t, conn, `{"type":"error","message":"message must be a JSON object"}`)
	write(t, conn, `{"action":"subscribe","topic":"other"}`)
	wantRaw(t, conn, `{"type":"error","topic":"other","message":"unknown topic"}`)
	write(t, conn, `{"action":"dance","topic":"chat-messages"}`)
	wantRaw(t, conn, `{"type":"error","topic":"chat-messages","message":"action must be subscribe or unsubscribe"}`)

	// Subscribing twice opens one Libredesk socket.
	write(t, conn, `{"action":"subscribe","topic":"chat-messages"}`)
	write(t, conn, `{"action":"subscribe","topic":"chat-messages"}`)
	wantRaw(t, conn, `{"type":"event","topic":"chat-messages","data":{"refresh":true}}`)
	wantReply(t, conn, test.fake.AgentReply(t, "ext-1", "<p>Hi</p>", "Hi"))
	if open := test.fake.OpenSockets(); open != 1 {
		t.Errorf("Libredesk sockets = %d, want 1", open)
	}

	write(t, conn, `{"action":"unsubscribe","topic":"chat-messages"}`)
	eventually(t, "the Libredesk socket to close", func() bool { return test.fake.OpenSockets() == 0 })
	write(t, conn, `{"action":"subscribe","topic":"chat-messages"}`)
	wantRaw(t, conn, `{"type":"event","topic":"chat-messages","data":{"refresh":true}}`)
}

func TestWebSocketChatUnavailable(t *testing.T) {
	test := newWebSocketTest(t, false)
	conn := test.dial(t, "customer-1")
	for range 2 {
		write(t, conn, `{"action":"subscribe","topic":"chat-messages"}`)
		wantRaw(t, conn, `{"type":"error","topic":"chat-messages","message":"chat_unavailable"}`)
	}
}

func TestWebSocketDisconnectsSlowClient(t *testing.T) {
	test := newWebSocketTest(t, true)
	test.startChat(t, 1)
	test.startChat(t, 2)
	test.subscribe(t, "customer-1") // never reads again
	healthy := test.subscribe(t, "customer-2")

	big := strings.Repeat("x", 512<<10)
	for range 100 {
		test.fake.AgentReply(t, "ext-1", big, big)
		if test.fake.OpenSockets() == 1 {
			break
		}
	}
	eventually(t, "the slow client's sockets to close", func() bool { return test.fake.OpenSockets() == 1 })
	wantReply(t, healthy, test.fake.AgentReply(t, "ext-2", "<p>Hi</p>", "Hi"))
}

func TestWebSocketLeavesNothingBehind(t *testing.T) {
	test := newWebSocketTest(t, true)
	test.startChat(t, 1)
	_ = test.subscribe(t, "customer-1").Close()
	eventually(t, "the first socket to close", func() bool { return test.fake.OpenSockets() == 0 })
	http.DefaultClient.CloseIdleConnections()
	before := runtime.NumGoroutine()

	conns := []*websocket.Conn{}
	for range 5 {
		conns = append(conns, test.subscribe(t, "customer-1"))
	}
	if open := test.fake.OpenSockets(); open != 5 {
		t.Fatalf("Libredesk sockets = %d, want 5", open)
	}
	for i, conn := range conns {
		if i%2 == 0 {
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		}
		_ = conn.Close()
	}
	eventually(t, "every Libredesk socket to close", func() bool { return test.fake.OpenSockets() == 0 })
	// Each open connection used at least 5 goroutines, so 25 would remain.
	eventually(t, "goroutines to end", func() bool { return runtime.NumGoroutine() <= before+2 })
}

func TestWebSocketStop(t *testing.T) {
	test := newWebSocketTest(t, true)
	conn := test.subscribe(t, "customer-1")
	test.handler.Stop()
	test.handler.Wait()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Errorf("read after Stop = %v, want a going-away close", err)
	}
	eventually(t, "the Libredesk socket to close", func() bool { return test.fake.OpenSockets() == 0 })
}
