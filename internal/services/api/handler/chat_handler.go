package handler

import (
	"errors"
	"strings"

	"libredesk-chat-api/internal/services/api/middleware"
	"libredesk-chat-api/internal/services/api/service"
	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/services/api/utils"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// Libredesk's own limit, in bytes.
const maxChatTextLength = 10000

type ChatHandler struct {
	chatService *service.ChatService
	logger      *zap.Logger
}

func NewChatHandler(chatService *service.ChatService, logger *zap.Logger) *ChatHandler {
	return &ChatHandler{chatService: chatService, logger: logger}
}

// ListMessages returns the customer's chat history.
//
//	@Summary		List chat messages
//	@Description	The last 400 messages, oldest first. Empty when the customer has not chatted yet.
//	@Tags			Chat
//	@Produce		json
//	@Success		200	{object}	types.SuccessResponse{data=types.ChatMessagesResponse}
//	@Failure		401	{object}	types.ErrorResponse	"unauthorized: access token is missing, invalid or expired"
//	@Failure		500	{object}	types.ErrorResponse	"internal_server_error: unexpected failure"
//	@Failure		502	{object}	types.ErrorResponse	"chat_upstream_error: Libredesk failed or timed out"
//	@Failure		503	{object}	types.ErrorResponse	"chat_unavailable: no Libredesk inbox is configured"
//	@Security		Bearer
//	@Router			/chat/messages [get]
func (h *ChatHandler) ListMessages(c fiber.Ctx) error {
	messages, err := h.chatService.Messages(c.Context(), middleware.SessionFromContext(c).UserID)
	if err != nil {
		return h.chatError(c, "list chat messages failed", err)
	}
	return c.Status(fiber.StatusOK).JSON(utils.NewSuccessResponse(fiber.StatusOK, "chat messages retrieved successfully", types.ChatMessagesResponse{Messages: messages}))
}

// SendMessage sends a message to the support agents.
//
//	@Summary		Send chat message
//	@Description	The first message starts the conversation. After chat_upstream_error the message may still have arrived, so do not resend automatically.
//	@Tags			Chat
//	@Accept			json
//	@Produce		json
//	@Param			body	body		types.SendChatMessageRequest	true	"Message, at most 10,000 bytes"
//	@Success		201		{object}	types.SuccessResponse{data=types.ChatMessageResponse}
//	@Failure		400		{object}	types.ErrorResponse	"invalid_request_body: text is missing, blank or too long"
//	@Failure		401		{object}	types.ErrorResponse	"unauthorized: access token is missing, invalid or expired"
//	@Failure		500		{object}	types.ErrorResponse	"internal_server_error: unexpected failure"
//	@Failure		502		{object}	types.ErrorResponse	"chat_upstream_error: Libredesk failed or timed out"
//	@Failure		503		{object}	types.ErrorResponse	"chat_unavailable: no Libredesk inbox is configured"
//	@Security		Bearer
//	@Router			/chat/messages [post]
func (h *ChatHandler) SendMessage(c fiber.Ctx) error {
	var req types.SendChatMessageRequest
	if err := c.Bind().Body(&req); err != nil {
		return badRequest(c, "invalid_request_body", "invalid request body")
	}
	if strings.TrimSpace(req.Text) == "" || len(req.Text) > maxChatTextLength || !isStorableText(req.Text) {
		return badRequest(c, "invalid_request_body", "text must be plain text of 1 to 10,000 bytes")
	}

	message, err := h.chatService.Send(c.Context(), middleware.SessionFromContext(c).UserID, req.Text)
	if err != nil {
		return h.chatError(c, "send chat message failed", err)
	}
	return c.Status(fiber.StatusCreated).JSON(utils.NewSuccessResponse(fiber.StatusCreated, "chat message sent", types.ChatMessageResponse{Message: message}))
}

func (h *ChatHandler) chatError(c fiber.Ctx, what string, err error) error {
	switch {
	case errors.Is(err, service.ErrChatUnavailable):
		return c.Status(fiber.StatusServiceUnavailable).JSON(utils.NewErrorResponse(fiber.StatusServiceUnavailable, "chat_unavailable", "chat is not available"))
	case errors.Is(err, service.ErrChatUpstream):
		h.logger.Error(what, zap.Error(err))
		return c.Status(fiber.StatusBadGateway).JSON(utils.NewErrorResponse(fiber.StatusBadGateway, "chat_upstream_error", "chat service did not respond correctly"))
	default:
		return internalError(c, h.logger, what, err)
	}
}
