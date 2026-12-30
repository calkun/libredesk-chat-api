package clients

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	libredeskSocketReadLimit    = 8 << 20
	libredeskSocketWriteTimeout = 10 * time.Second
	libredeskSocketQueueSize    = 32
)

var (
	// ErrLibredeskJoinRejected means Libredesk refused the join, most often
	// because the session token expired.
	ErrLibredeskJoinRejected = errors.New("libredesk socket: join rejected")
	// ErrLibredeskSocketClosed means Close was called.
	ErrLibredeskSocketClosed = errors.New("libredesk socket: closed")
)

// LibredeskSocket is a joined live connection for one customer. It keeps itself
// alive but does not reconnect.
type LibredeskSocket struct {
	conn         *websocket.Conn
	pingInterval time.Duration
	pongTimeout  time.Duration

	messages  chan LibredeskMessage
	closed    chan struct{}
	closeOnce sync.Once
	err       error
	workers   sync.WaitGroup
}

type libredeskFrame struct {
	Type  string          `json:"type"`
	Token string          `json:"token,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Connect opens a socket and returns once Libredesk confirms the join. ctx
// bounds only connecting; the caller must Close the socket.
func (c *LibredeskClient) Connect(ctx context.Context, token string) (*LibredeskSocket, error) {
	ctx, cancel := context.WithTimeout(ctx, c.joinTimeout)
	defer cancel()

	dialer := websocket.Dialer{HandshakeTimeout: c.joinTimeout}
	conn, resp, err := dialer.DialContext(ctx, c.socketURL, nil)
	if err != nil {
		if resp != nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			return nil, newLibredeskError("connect socket", resp.StatusCode, resp.Header, body)
		}
		return nil, fmt.Errorf("libredesk connect socket: %w", err)
	}
	conn.SetReadLimit(libredeskSocketReadLimit)

	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	err = c.join(conn, token)
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("libredesk join socket: %w", ctx.Err())
		}
		return nil, err
	}

	socket := &LibredeskSocket{
		conn:         conn,
		pingInterval: c.pingInterval,
		pongTimeout:  c.pongTimeout,
		messages:     make(chan LibredeskMessage, libredeskSocketQueueSize),
		closed:       make(chan struct{}),
	}
	socket.workers.Add(2)
	go socket.read()
	go socket.ping()
	return socket, nil
}

func (c *LibredeskClient) join(conn *websocket.Conn, token string) error {
	data, err := json.Marshal(map[string]string{"inbox_id": c.inboxID})
	if err != nil {
		return fmt.Errorf("libredesk join socket: %w", err)
	}
	if err := conn.WriteJSON(libredeskFrame{Type: "join", Token: token, Data: data}); err != nil {
		return fmt.Errorf("libredesk join socket: %w", err)
	}
	for {
		var frame libredeskFrame
		if err := conn.ReadJSON(&frame); err != nil {
			return fmt.Errorf("libredesk join socket: %w", err)
		}
		switch frame.Type {
		case "joined":
			return nil
		case "error":
			return ErrLibredeskJoinRejected
		}
	}
}

// Messages delivers new messages and is closed when the connection ends.
func (s *LibredeskSocket) Messages() <-chan LibredeskMessage { return s.messages }

// Err says why the connection ended. Call it after Messages is closed.
func (s *LibredeskSocket) Err() error {
	<-s.closed
	return s.err
}

// Close ends the connection and waits for its goroutines.
func (s *LibredeskSocket) Close() {
	s.end(ErrLibredeskSocketClosed)
	s.workers.Wait()
}

func (s *LibredeskSocket) end(err error) {
	s.closeOnce.Do(func() {
		s.err = err
		close(s.closed)
		_ = s.conn.Close()
	})
}

func (s *LibredeskSocket) read() {
	defer s.workers.Done()
	defer close(s.messages)
	for {
		// Any frame, not only a pong, proves the connection is alive.
		_ = s.conn.SetReadDeadline(time.Now().Add(s.pongTimeout))
		_, raw, err := s.conn.ReadMessage()
		if err != nil {
			s.end(fmt.Errorf("libredesk socket read: %w", err))
			return
		}
		var frame libredeskFrame
		if err := json.Unmarshal(raw, &frame); err != nil || frame.Type != "new_message" {
			continue
		}
		var message LibredeskMessage
		if err := json.Unmarshal(frame.Data, &message); err != nil {
			// Dropping the connection makes the caller reload history, so the
			// message is not silently lost.
			s.end(fmt.Errorf("libredesk socket: decode message: %w", err))
			return
		}
		select {
		case s.messages <- message:
		case <-s.closed:
			return
		}
	}
}

func (s *LibredeskSocket) ping() {
	defer s.workers.Done()
	ticker := time.NewTicker(s.pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.closed:
			return
		case <-ticker.C:
			_ = s.conn.SetWriteDeadline(time.Now().Add(libredeskSocketWriteTimeout))
			if err := s.conn.WriteJSON(libredeskFrame{Type: "ping"}); err != nil {
				s.end(fmt.Errorf("libredesk socket ping: %w", err))
				return
			}
		}
	}
}
