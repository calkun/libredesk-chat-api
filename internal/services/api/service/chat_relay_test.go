package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/testutil/fakelibredesk"

	"go.uber.org/zap"
)

// startRelay relays for customer 1 with short waits. The returned function
// stops it and fails the test if it does not end.
func startRelay(t *testing.T, chat *ChatService) (<-chan types.ChatEvent, func()) {
	t.Helper()
	chat.relay = relayTiming{min: 20 * time.Millisecond, max: 80 * time.Millisecond, stable: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan types.ChatEvent, 100)
	done := make(chan error, 1)
	go func() { done <- chat.Relay(ctx, 1, func(event types.ChatEvent) { events <- event }) }()
	stop := func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Relay = %v", err)
			}
			done <- nil
		case <-time.After(5 * time.Second):
			t.Error("Relay did not stop")
		}
	}
	t.Cleanup(stop)
	return events, stop
}

func nextEvent(t *testing.T, events <-chan types.ChatEvent) types.ChatEvent {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("no event arrived")
		return types.ChatEvent{}
	}
}

func wantRefresh(t *testing.T, events <-chan types.ChatEvent) {
	t.Helper()
	if event := nextEvent(t, events); !event.Refresh {
		t.Fatalf("event = %+v, want refresh", event)
	}
}

func wantDown(t *testing.T, events <-chan types.ChatEvent) {
	t.Helper()
	if event := nextEvent(t, events); event.Live == nil || *event.Live {
		t.Fatalf("event = %+v, want live false", event)
	}
}

func wantMessage(t *testing.T, events <-chan types.ChatEvent, sent fakelibredesk.Message) {
	t.Helper()
	event := nextEvent(t, events)
	if event.Message == nil || event.Message.ID != sent.UUID || event.Message.From != types.ChatFromAgent || event.Message.Text != sent.TextContent {
		t.Fatalf("event = %+v, want message %s", event, sent.UUID)
	}
}

func TestRelayRecoversFromDrops(t *testing.T) {
	chat, fake := newChatTest(t)
	mustSend(t, chat, 1, "Hello")
	events, stop := startRelay(t, chat)
	wantRefresh(t, events)
	wantMessage(t, events, fake.AgentReply(t, externalID(1), "<p>One</p>", "One"))

	// The session expires as well, so the relay has to sign in again.
	fake.ExpireSessions()
	fake.DropSockets()
	wantDown(t, events)
	wantRefresh(t, events)
	wantMessage(t, events, fake.AgentReply(t, externalID(1), "<p>Two</p>", "Two"))

	stop()
	for deadline := time.Now().Add(5 * time.Second); fake.OpenSockets() > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the Libredesk socket stayed open")
		}
	}
}

func TestRelayReportsAnOutageOnce(t *testing.T) {
	chat, fake := newChatTest(t)
	fake.RejectJoins(true)
	events, _ := startRelay(t, chat)
	wantDown(t, events)
	time.Sleep(300 * time.Millisecond)
	if len(events) != 0 {
		t.Errorf("%d more events while still down", len(events))
	}
	attempts := fake.Requests("GET /widget/ws")
	// Waits of 20, 40, 80, 80... ms, with two joins for each attempt.
	if attempts < 4 || attempts > 14 {
		t.Errorf("socket connects = %d in 300 ms", attempts)
	}
	fake.RejectJoins(false)
	wantRefresh(t, events)
}

func TestRelayWaitsForRateLimit(t *testing.T) {
	chat, fake := newChatTest(t)
	fake.SetHook(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/widget/ws" {
			return false
		}
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	})
	events, _ := startRelay(t, chat)
	wantDown(t, events)
	time.Sleep(700 * time.Millisecond)
	if connects := fake.Requests("GET /widget/ws"); connects != 1 {
		t.Errorf("connects = %d before Retry-After passed", connects)
	}
	fake.SetHook(nil)
	wantRefresh(t, events)
}

func TestRelayUnavailable(t *testing.T) {
	chat := NewChatService(nil, memoryUsers{}, zap.NewNop())
	if err := chat.Relay(t.Context(), 1, func(types.ChatEvent) {}); !errors.Is(err, ErrChatUnavailable) {
		t.Errorf("Relay = %v", err)
	}
}
