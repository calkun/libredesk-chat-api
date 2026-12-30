package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"libredesk-chat-api/internal/clients"
	"libredesk-chat-api/internal/services/api/repository"
	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/testutil/fakelibredesk"

	"go.uber.org/zap"
)

// memoryUsers holds customers 1 and 2.
type memoryUsers struct{ UserStore }

func (memoryUsers) GetUserByID(_ context.Context, id int64) (types.User, error) {
	if id != 1 && id != 2 {
		return types.User{}, repository.ErrUserNotFound
	}
	return types.User{ID: id, Name: fmt.Sprintf("Customer %d", id), Email: fmt.Sprintf("c%d@example.com", id), LibredeskExternalID: externalID(id)}, nil
}

func externalID(id int64) string { return fmt.Sprintf("ext-%d", id) }

func newChatTest(t *testing.T) (*ChatService, *fakelibredesk.Server) {
	t.Helper()
	fake := fakelibredesk.New(t)
	client, err := clients.NewLibredeskClient(fake.URL, fakelibredesk.InboxID, fakelibredesk.InboxSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewChatService(client, memoryUsers{}, zap.NewNop()), fake
}

func mustSend(t *testing.T, chat *ChatService, userID int64, text string) types.ChatMessage {
	t.Helper()
	message, err := chat.Send(t.Context(), userID, text)
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func mustTexts(t *testing.T, chat *ChatService, userID int64) string {
	t.Helper()
	messages, err := chat.Messages(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{}
	for _, message := range messages {
		texts = append(texts, message.From+":"+message.Text)
	}
	return strings.Join(texts, "|")
}

func TestChatConversation(t *testing.T) {
	chat, fake := newChatTest(t)

	messages, err := chat.Messages(t.Context(), 1)
	if err != nil || messages == nil || len(messages) != 0 {
		t.Fatalf("Messages before any chat = %v, %v, want an empty list", messages, err)
	}

	first := mustSend(t, chat, 1, "Hello")
	if first.ID == "" || first.Text != "Hello" || first.From != types.ChatFromCustomer || first.AuthorName != "Customer 1" {
		t.Errorf("first message = %+v", first)
	}
	fake.AgentReply(t, externalID(1), "<p>Hi</p>", "Hi")
	mustSend(t, chat, 1, "Thanks")

	if got := mustTexts(t, chat, 1); got != "customer:Hello|agent:Hi|customer:Thanks" {
		t.Errorf("history = %s", got)
	}
	if fake.ConversationCount() != 1 {
		t.Errorf("conversations = %d, want 1", fake.ConversationCount())
	}
	if signIns := fake.Requests("POST /auth/exchange"); signIns != 1 {
		t.Errorf("sign-ins = %d, want 1", signIns)
	}
}

func TestChatFindsConversationAfterRestart(t *testing.T) {
	chat, fake := newChatTest(t)
	mustSend(t, chat, 1, "Before")
	restarted := NewChatService(chat.libredesk, memoryUsers{}, zap.NewNop())
	mustSend(t, restarted, 1, "After")
	if got := mustTexts(t, restarted, 1); got != "customer:Before|customer:After" || fake.ConversationCount() != 1 {
		t.Errorf("history = %s in %d conversations", got, fake.ConversationCount())
	}
}

func TestChatSimultaneousFirstMessages(t *testing.T) {
	chat, fake := newChatTest(t)
	const senders = 5
	errs := make(chan error, senders)
	var start sync.WaitGroup
	start.Add(1)
	for i := range senders {
		go func() {
			start.Wait()
			_, err := chat.Send(t.Context(), 1, fmt.Sprintf("m%d", i))
			errs <- err
		}()
	}
	start.Done()
	for range senders {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if fake.ConversationCount() != 1 || fake.MessageCount() != senders || fake.Requests("POST /conversations/init") != 1 {
		t.Errorf("conversations = %d, messages = %d, starts = %d", fake.ConversationCount(), fake.MessageCount(), fake.Requests("POST /conversations/init"))
	}
}

func TestChatRenewsExpiredSession(t *testing.T) {
	chat, fake := newChatTest(t)
	mustSend(t, chat, 1, "One")
	fake.ExpireSessions()
	mustSend(t, chat, 1, "Two")
	fake.ExpireSessions()
	if got := mustTexts(t, chat, 1); got != "customer:One|customer:Two" {
		t.Errorf("history = %s", got)
	}
}

func TestChatRetriesUnauthorizedOnlyOnce(t *testing.T) {
	chat, fake := newChatTest(t)
	fake.SetHook(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/conversations") {
			w.WriteHeader(http.StatusUnauthorized)
			return true
		}
		return false
	})
	if _, err := chat.Messages(t.Context(), 1); !errors.Is(err, ErrChatUpstream) {
		t.Errorf("error = %v", err)
	}
	if lists := fake.Requests("GET /conversations"); lists != 2 {
		t.Errorf("attempts = %d, want 2", lists)
	}
}

func TestChatTimeoutIsNotResent(t *testing.T) {
	for _, tt := range []struct{ name, suffix string }{
		{name: "first message", suffix: "/init"},
		{name: "later message", suffix: "/message"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chat, fake := newChatTest(t)
			if tt.suffix == "/message" {
				mustSend(t, chat, 1, "Earlier")
			}
			chat.timeout = 200 * time.Millisecond
			var sends int
			var mu sync.Mutex
			fake.SetHook(func(_ http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, tt.suffix) {
					return false
				}
				mu.Lock()
				sends++
				mu.Unlock()
				time.Sleep(400 * time.Millisecond)
				return true
			})
			_, err := chat.Send(t.Context(), 1, "Slow")
			if !errors.Is(err, ErrChatUpstream) || !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("error = %v", err)
			}
			time.Sleep(300 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			if sends != 1 {
				t.Errorf("sends = %d, want 1", sends)
			}
		})
	}
}

func TestChatForgetsRefusedConversation(t *testing.T) {
	chat, fake := newChatTest(t)
	mustSend(t, chat, 1, "Hello")
	account, err := chat.account(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	account.setConversation("deleted-conversation")
	if _, err := chat.Messages(t.Context(), 1); !errors.Is(err, ErrChatUpstream) {
		t.Errorf("error = %v", err)
	}
	if got := mustTexts(t, chat, 1); got != "customer:Hello" {
		t.Errorf("history = %s in %d conversations", got, fake.ConversationCount())
	}
}

func TestChatCustomersAreSeparate(t *testing.T) {
	chat, fake := newChatTest(t)
	mustSend(t, chat, 1, "Private one")
	mustSend(t, chat, 2, "Private two")
	fake.AgentReply(t, externalID(1), "<p>For one</p>", "For one")
	if got := mustTexts(t, chat, 1); got != "customer:Private one|agent:For one" {
		t.Errorf("customer 1 sees %s", got)
	}
	if got := mustTexts(t, chat, 2); got != "customer:Private two" {
		t.Errorf("customer 2 sees %s", got)
	}
}

func TestChatUnavailable(t *testing.T) {
	chat := NewChatService(nil, memoryUsers{}, zap.NewNop())
	if _, err := chat.Messages(t.Context(), 1); !errors.Is(err, ErrChatUnavailable) {
		t.Errorf("Messages error = %v", err)
	}
	if _, err := chat.Send(t.Context(), 1, "Hi"); !errors.Is(err, ErrChatUnavailable) {
		t.Errorf("Send error = %v", err)
	}
}
