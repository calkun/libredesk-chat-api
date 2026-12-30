package clients

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"libredesk-chat-api/internal/testutil/fakelibredesk"
)

func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// waitDropped waits for the socket to end on its own and returns the reason.
func waitDropped(t *testing.T, socket *LibredeskSocket) error {
	t.Helper()
	select {
	case message, open := <-socket.Messages():
		if open {
			t.Fatalf("unexpected message %+v", message)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("socket did not end")
	}
	return socket.Err()
}

func TestLibredeskSocketDeliversMessages(t *testing.T) {
	fake := fakelibredesk.New(t)
	client := newTestClient(t, fake)
	client.pingInterval = 10 * time.Millisecond
	client.pongTimeout = 250 * time.Millisecond
	token := signIn(t, client)
	if _, _, err := client.StartConversation(t.Context(), token, "Hello"); err != nil {
		t.Fatal(err)
	}
	socket, err := client.Connect(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()

	// Longer than pongTimeout: only pings and pongs keep it open.
	time.Sleep(500 * time.Millisecond)
	if fake.Pings() < 5 {
		t.Errorf("pings = %d", fake.Pings())
	}

	want := fake.AgentReply(t, "ext-1", "<p>Hi</p>", "Hi")
	select {
	case got, open := <-socket.Messages():
		if !open {
			t.Fatalf("socket dropped: %v", socket.Err())
		}
		if got.UUID != want.UUID || got.TextContent != "Hi" || got.FromCustomer() || got.Author.LastName != "Smith" {
			t.Errorf("message = %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message arrived")
	}

	socket.Close()
	if err := socket.Err(); !errors.Is(err, ErrLibredeskSocketClosed) {
		t.Errorf("Err() after Close = %v", err)
	}
	eventually(t, "the server to see the close", func() bool { return fake.OpenSockets() == 0 })
}

func TestLibredeskSocketJoinRejected(t *testing.T) {
	fake := fakelibredesk.New(t)
	client := newTestClient(t, fake)
	if _, err := client.Connect(t.Context(), "expired"); !errors.Is(err, ErrLibredeskJoinRejected) {
		t.Errorf("Connect error = %v, want join rejected", err)
	}
}

func TestLibredeskSocketHandshakeRefused(t *testing.T) {
	fake := fakelibredesk.New(t)
	fake.SetHook(func(w http.ResponseWriter, _ *http.Request) bool {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	})
	_, err := newTestClient(t, fake).Connect(t.Context(), "token")
	var libredeskErr *LibredeskError
	if !errors.As(err, &libredeskErr) || !errors.Is(err, ErrLibredeskRateLimited) || libredeskErr.RetryAfter != 3*time.Second {
		t.Errorf("Connect error = %#v, want a rate limit with RetryAfter", err)
	}
}

func TestLibredeskSocketConnectTimeout(t *testing.T) {
	fake := fakelibredesk.New(t)
	fake.SetHook(func(_ http.ResponseWriter, r *http.Request) bool {
		<-r.Context().Done()
		return true
	})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := newTestClient(t, fake).Connect(ctx, "token"); err == nil {
		t.Error("Connect succeeded without an answer")
	}
}

func TestLibredeskSocketReportsDrop(t *testing.T) {
	tests := []struct {
		name string
		drop func(*fakelibredesk.Server)
	}{
		{name: "connection closed", drop: (*fakelibredesk.Server).DropSockets},
		{name: "no more pongs", drop: func(s *fakelibredesk.Server) { s.SetSilent(true) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakelibredesk.New(t)
			client := newTestClient(t, fake)
			client.pingInterval = 20 * time.Millisecond
			client.pongTimeout = 200 * time.Millisecond
			socket, err := client.Connect(t.Context(), signIn(t, client))
			if err != nil {
				t.Fatal(err)
			}
			defer socket.Close()
			tt.drop(fake)
			if err := waitDropped(t, socket); err == nil || errors.Is(err, ErrLibredeskSocketClosed) {
				t.Errorf("Err() = %v, want the drop reason", err)
			}
		})
	}
}
