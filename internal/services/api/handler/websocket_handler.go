package handler

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"libredesk-chat-api/internal/services/api/middleware"
	"libredesk-chat-api/internal/services/api/service"
	"libredesk-chat-api/internal/services/api/types"

	fastwebsocket "github.com/fasthttp/websocket"
	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

const (
	chatTopic = "chat-messages"

	webSocketQueueSize    = 32
	webSocketReadLimit    = 4096
	webSocketPingInterval = 30 * time.Second
	webSocketReadTimeout  = 60 * time.Second
	webSocketWriteTimeout = 10 * time.Second
	webSocketCloseTimeout = time.Second
)

type WebSocketHandler struct {
	chatService *service.ChatService
	logger      *zap.Logger

	// stopping ends every connection.
	stopping    context.Context
	stop        context.CancelFunc
	connections sync.WaitGroup
}

func NewWebSocketHandler(chatService *service.ChatService, logger *zap.Logger) *WebSocketHandler {
	stopping, stop := context.WithCancel(context.Background())
	return &WebSocketHandler{chatService: chatService, logger: logger, stopping: stopping, stop: stop}
}

// Stop tells every connection to close. New ones close at once.
func (h *WebSocketHandler) Stop() { h.stop() }

// Wait returns when every connection has closed. Call it after the server has
// stopped accepting requests.
func (h *WebSocketHandler) Wait() { h.connections.Wait() }

// Connect upgrades a request whose session was already verified.
//
//	@Summary		Live chat WebSocket
//	@Description	Send {"action":"subscribe","topic":"chat-messages"}. Events carry data.refresh (load history now), data.live=false (Libredesk was lost) or data.message. An error with the message chat_unavailable means no inbox is configured.
//	@Tags			WebSocket
//	@Success		101	{string}	string				"Switching Protocols"
//	@Failure		401	{object}	types.ErrorResponse	"unauthorized: access token is missing, invalid or expired"
//	@Failure		426	{object}	types.ErrorResponse	"request_failed: not a WebSocket request"
//	@Security		Bearer
//	@Router			/ws [get]
func (h *WebSocketHandler) Connect(c fiber.Ctx) error {
	userID := middleware.SessionFromContext(c).UserID
	return websocket.New(func(conn *websocket.Conn) {
		h.connections.Add(1)
		defer h.connections.Done()
		client := &webSocketClient{
			handler: h,
			conn:    conn.Conn,
			userID:  userID,
			queue:   make(chan types.WebSocketMessage, webSocketQueueSize),
		}
		client.serve()
	})(c)
}

// webSocketClient is one connected app.
type webSocketClient struct {
	handler *WebSocketHandler
	conn    *fastwebsocket.Conn
	userID  int64
	queue   chan types.WebSocketMessage

	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup

	// Only the reading goroutine uses these.
	stopRelay context.CancelFunc
	relayDone chan struct{}
}

// serve runs the connection and returns once all its goroutines have ended.
func (c *webSocketClient) serve() {
	c.ctx, c.cancel = context.WithCancel(c.handler.stopping)
	c.workers.Go(c.write)
	c.workers.Go(func() {
		<-c.ctx.Done()
		_ = c.conn.WriteControl(fastwebsocket.CloseMessage,
			fastwebsocket.FormatCloseMessage(fastwebsocket.CloseGoingAway, ""), time.Now().Add(webSocketCloseTimeout))
		_ = c.conn.Close()
	})

	c.read()
	c.cancel()
	c.unsubscribe()
	c.workers.Wait()
}

func (c *webSocketClient) read() {
	c.conn.SetReadLimit(webSocketReadLimit)
	_ = c.conn.SetReadDeadline(time.Now().Add(webSocketReadTimeout))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(webSocketReadTimeout))
	})

	for {
		_, raw, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var command types.WebSocketCommand
		switch {
		case json.Unmarshal(raw, &command) != nil:
			c.send(types.WebSocketMessage{Type: "error", Message: "message must be a JSON object"})
		case command.Topic != chatTopic:
			c.send(types.WebSocketMessage{Type: "error", Topic: command.Topic, Message: "unknown topic"})
		case command.Action == "subscribe":
			c.subscribe()
		case command.Action == "unsubscribe":
			c.unsubscribe()
		default:
			c.send(types.WebSocketMessage{Type: "error", Topic: command.Topic, Message: "action must be subscribe or unsubscribe"})
		}
	}
}

// subscribe starts relaying. Repeating it changes nothing.
func (c *webSocketClient) subscribe() {
	if c.stopRelay != nil {
		select {
		case <-c.relayDone: // chat was unavailable; try again
			c.unsubscribe()
		default:
			return
		}
	}

	ctx, cancel := context.WithCancel(c.ctx)
	done := make(chan struct{})
	c.stopRelay, c.relayDone = cancel, done
	go func() {
		defer close(done)
		err := c.handler.chatService.Relay(ctx, c.userID, func(event types.ChatEvent) {
			c.send(types.WebSocketMessage{Type: "event", Topic: chatTopic, Data: &event})
		})
		if err != nil {
			c.send(types.WebSocketMessage{Type: "error", Topic: chatTopic, Message: "chat_unavailable"})
		}
	}()
}

// unsubscribe stops relaying and waits, so that nothing is sent afterwards.
func (c *webSocketClient) unsubscribe() {
	if c.stopRelay == nil {
		return
	}
	c.stopRelay()
	<-c.relayDone
	c.stopRelay, c.relayDone = nil, nil
}

// send queues a message. An app too slow to keep up is disconnected; it loads
// the history again when it returns.
func (c *webSocketClient) send(message types.WebSocketMessage) {
	select {
	case c.queue <- message:
	default:
		c.handler.logger.Warn("websocket client is too slow; closing", zap.Int64("user_id", c.userID))
		c.cancel()
	}
}

func (c *webSocketClient) write() {
	defer c.cancel()
	ticker := time.NewTicker(webSocketPingInterval)
	defer ticker.Stop()
	for {
		var err error
		select {
		case <-c.ctx.Done():
			return
		case message := <-c.queue:
			_ = c.conn.SetWriteDeadline(time.Now().Add(webSocketWriteTimeout))
			err = c.conn.WriteJSON(message)
		case <-ticker.C:
			err = c.conn.WriteControl(fastwebsocket.PingMessage, nil, time.Now().Add(webSocketWriteTimeout))
		}
		if err != nil {
			c.handler.logger.Debug("websocket write failed", zap.Error(err))
			return
		}
	}
}
