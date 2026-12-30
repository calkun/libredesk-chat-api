package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"libredesk-chat-api/internal/clients"
	"libredesk-chat-api/internal/services/api/types"

	"go.uber.org/zap"
)

// chatTimeout bounds one request from the app, however many calls to Libredesk
// it takes.
const chatTimeout = 15 * time.Second

var (
	// ErrChatUnavailable means no Libredesk inbox is configured.
	ErrChatUnavailable = errors.New("chat is not configured")
	// ErrChatUpstream means Libredesk failed or timed out. A message being sent
	// may still have arrived.
	ErrChatUpstream = errors.New("libredesk failed")
)

// ChatService runs one ongoing Libredesk conversation per customer. Libredesk
// session tokens stay in this process's memory.
type ChatService struct {
	libredesk *clients.LibredeskClient
	users     UserStore
	logger    *zap.Logger
	timeout   time.Duration
	relay     relayTiming

	mu sync.Mutex
	// accounts grows with the number of customers seen since the start, which
	// is fine for a trial.
	accounts map[int64]*chatAccount
}

// chatAccount is what is remembered about one customer.
type chatAccount struct {
	customer clients.LibredeskCustomer
	// signIn and start each allow one call to Libredesk at a time.
	signIn gate
	start  gate

	mu               sync.Mutex
	token            string
	conversationUUID string
}

// gate is a lock that gives up when the context ends.
type gate chan struct{}

func (g gate) enter(ctx context.Context) error {
	select {
	case g <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g gate) leave() { <-g }

// NewChatService accepts a nil client, in which case every call returns
// ErrChatUnavailable.
func NewChatService(libredesk *clients.LibredeskClient, users UserStore, logger *zap.Logger) *ChatService {
	return &ChatService{
		libredesk: libredesk,
		users:     users,
		logger:    logger,
		timeout:   chatTimeout,
		relay:     defaultRelayTiming,
		accounts:  map[int64]*chatAccount{},
	}
}

// Messages returns the customer's history, oldest first, and an empty list when
// they have no conversation yet.
func (s *ChatService) Messages(ctx context.Context, userID int64) ([]types.ChatMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	account, err := s.account(ctx, userID)
	if err != nil {
		return nil, err
	}

	var messages []clients.LibredeskMessage
	err = s.withSession(ctx, account, func(token string) error {
		conversationUUID, err := s.conversation(ctx, account, token)
		if err != nil || conversationUUID == "" {
			return err
		}
		messages, err = s.libredesk.GetMessages(ctx, token, conversationUUID)
		return account.checkConversation(err)
	})
	if err != nil {
		return nil, err
	}
	return chatMessages(messages), nil
}

// Send adds a message to the customer's conversation, starting it if there is
// none. It never repeats a send that may have arrived.
func (s *ChatService) Send(ctx context.Context, userID int64, text string) (types.ChatMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	account, err := s.account(ctx, userID)
	if err != nil {
		return types.ChatMessage{}, err
	}

	var sent clients.LibredeskMessage
	err = s.withSession(ctx, account, func(token string) error {
		conversationUUID, err := s.conversation(ctx, account, token)
		if err != nil {
			return err
		}
		if conversationUUID == "" {
			sent, err = s.startConversation(ctx, account, token, text)
			return err
		}
		sent, err = s.libredesk.SendMessage(ctx, token, conversationUUID, text)
		return account.checkConversation(err)
	})
	if err != nil {
		return types.ChatMessage{}, err
	}
	return chatMessage(sent), nil
}

// startConversation lets one caller start the conversation; callers that
// waited send into it instead.
func (s *ChatService) startConversation(ctx context.Context, account *chatAccount, token, text string) (clients.LibredeskMessage, error) {
	if err := account.start.enter(ctx); err != nil {
		return clients.LibredeskMessage{}, err
	}
	defer account.start.leave()

	conversationUUID, err := s.conversation(ctx, account, token)
	if err != nil {
		return clients.LibredeskMessage{}, err
	}
	if conversationUUID != "" {
		message, err := s.libredesk.SendMessage(ctx, token, conversationUUID, text)
		return message, account.checkConversation(err)
	}

	conversation, messages, err := s.libredesk.StartConversation(ctx, token, text)
	if err != nil {
		return clients.LibredeskMessage{}, err
	}
	account.setConversation(conversation.UUID)
	for _, message := range messages {
		// An automation may already have answered.
		if message.FromCustomer() {
			return message, nil
		}
	}
	return clients.LibredeskMessage{}, errors.New("started conversation does not hold the message")
}

// conversation returns the UUID of the customer's conversation, or "".
func (s *ChatService) conversation(ctx context.Context, account *chatAccount, token string) (string, error) {
	account.mu.Lock()
	known := account.conversationUUID
	account.mu.Unlock()
	if known != "" {
		return known, nil
	}

	conversations, err := s.libredesk.ListConversations(ctx, token)
	if err != nil || len(conversations) == 0 {
		return "", err
	}
	account.setConversation(conversations[0].UUID)
	return conversations[0].UUID, nil
}

// withSession runs call with a session token. If Libredesk refuses the token,
// it signs in again and repeats the call once, which is safe even for a send
// because the refused request did nothing.
func (s *ChatService) withSession(ctx context.Context, account *chatAccount, call func(token string) error) error {
	token, err := s.sessionToken(ctx, account, "")
	if err == nil {
		err = call(token)
		if errors.Is(err, clients.ErrLibredeskUnauthorized) {
			if token, err = s.sessionToken(ctx, account, token); err == nil {
				err = call(token)
			}
		}
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrChatUpstream, err)
	}
	return nil
}

// sessionToken returns the customer's Libredesk session, signing in when there
// is none or when it is still the refused one.
func (s *ChatService) sessionToken(ctx context.Context, account *chatAccount, refused string) (string, error) {
	if err := account.signIn.enter(ctx); err != nil {
		return "", err
	}
	defer account.signIn.leave()

	account.mu.Lock()
	token := account.token
	account.mu.Unlock()
	if token != "" && token != refused {
		return token, nil
	}

	token, err := s.libredesk.SignIn(ctx, account.customer)
	if err != nil {
		return "", err
	}
	account.mu.Lock()
	account.token = token
	account.mu.Unlock()
	return token, nil
}

func (s *ChatService) account(ctx context.Context, userID int64) (*chatAccount, error) {
	if s.libredesk == nil {
		return nil, ErrChatUnavailable
	}
	s.mu.Lock()
	account := s.accounts[userID]
	s.mu.Unlock()
	if account != nil {
		return account, nil
	}

	user, err := s.users.GetUserByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get chat user: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if account := s.accounts[userID]; account != nil {
		return account, nil
	}
	account = &chatAccount{
		customer: clients.LibredeskCustomer{ExternalUserID: user.LibredeskExternalID, Email: user.Email, FirstName: user.Name},
		signIn:   make(gate, 1),
		start:    make(gate, 1),
	}
	s.accounts[userID] = account
	return account, nil
}

func (a *chatAccount) setConversation(conversationUUID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.conversationUUID = conversationUUID
}

// checkConversation forgets the conversation when Libredesk refuses it, for
// example because it was deleted, so that the next call looks it up again.
func (a *chatAccount) checkConversation(err error) error {
	var refused *clients.LibredeskError
	if errors.As(err, &refused) && refused.StatusCode != http.StatusUnauthorized && refused.StatusCode != http.StatusTooManyRequests {
		a.setConversation("")
	}
	return err
}
