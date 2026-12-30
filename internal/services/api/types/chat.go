package types

import "time"

const (
	ChatFromCustomer = "customer"
	ChatFromAgent    = "agent"
)

type ChatMessage struct {
	ID         string    `json:"id"`
	Text       string    `json:"text"`
	From       string    `json:"from" enums:"customer,agent"`
	AuthorName string    `json:"author_name"`
	CreatedAt  time.Time `json:"created_at"`
}

type SendChatMessageRequest struct {
	Text string `json:"text"`
}

type ChatMessagesResponse struct {
	Messages []ChatMessage `json:"messages"`
}

type ChatMessageResponse struct {
	Message ChatMessage `json:"message"`
}
