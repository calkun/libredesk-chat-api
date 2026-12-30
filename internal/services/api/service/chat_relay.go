package service

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"libredesk-chat-api/internal/clients"
	"libredesk-chat-api/internal/services/api/types"

	"go.uber.org/zap"
)

// relayTiming is how long to wait between attempts to reach Libredesk. All
// customers share this server's limit of 100 requests a minute.
type relayTiming struct {
	min time.Duration
	max time.Duration
	// stable is how long a connection must last before the wait starts again
	// from min, so that a flapping connection still slows down.
	stable time.Duration
}

var defaultRelayTiming = relayTiming{min: time.Second, max: 30 * time.Second, stable: 30 * time.Second}

// Relay passes the customer's live messages to emit until ctx ends, and
// reconnects when Libredesk drops. emit must not block. It returns
// ErrChatUnavailable at once when no inbox is configured, otherwise nil.
func (s *ChatService) Relay(ctx context.Context, userID int64, emit func(types.ChatEvent)) error {
	if s.libredesk == nil {
		return ErrChatUnavailable
	}

	delay := s.relay.min
	reportedDown := false
	for {
		lasted, err := s.relayOnce(ctx, userID, emit)
		if ctx.Err() != nil {
			return nil
		}
		if lasted > 0 {
			reportedDown = false
		}
		if lasted >= s.relay.stable {
			delay = s.relay.min
		}
		s.logger.Warn("chat relay lost libredesk", zap.Int64("user_id", userID), zap.Duration("retry_in", delay), zap.Error(err))
		if !reportedDown {
			emit(types.ChatEvent{Live: new(false)})
			reportedDown = true
		}

		// Up to half as much again, so customers do not all return together.
		wait := delay + rand.N(delay/2+1)
		var refused *clients.LibredeskError
		if errors.As(err, &refused) && refused.RetryAfter > 0 {
			wait += refused.RetryAfter
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		delay = min(delay*2, s.relay.max)
	}
}

// relayOnce relays over one connection until it ends. It returns how long live
// delivery worked, zero if it never did.
func (s *ChatService) relayOnce(ctx context.Context, userID int64, emit func(types.ChatEvent)) (time.Duration, error) {
	socket, err := s.connect(ctx, userID)
	if err != nil {
		return 0, err
	}
	defer socket.Close()

	joined := time.Now()
	emit(types.ChatEvent{Refresh: true})
	for {
		select {
		case <-ctx.Done():
			return time.Since(joined), ctx.Err()
		case message, open := <-socket.Messages():
			if !open {
				return max(time.Since(joined), 1), socket.Err()
			}
			converted := chatMessage(message)
			emit(types.ChatEvent{Message: &converted})
		}
	}
}

// connect joins the customer's live connection, signing in again once when
// Libredesk refuses the session.
func (s *ChatService) connect(ctx context.Context, userID int64) (*clients.LibredeskSocket, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	account, err := s.account(ctx, userID)
	if err != nil {
		return nil, err
	}
	token, err := s.sessionToken(ctx, account, "")
	if err != nil {
		return nil, fmt.Errorf("chat relay: %w", err)
	}
	socket, err := s.libredesk.Connect(ctx, token)
	if !errors.Is(err, clients.ErrLibredeskJoinRejected) {
		return socket, err
	}
	if token, err = s.sessionToken(ctx, account, token); err != nil {
		return nil, fmt.Errorf("chat relay: %w", err)
	}
	return s.libredesk.Connect(ctx, token)
}
