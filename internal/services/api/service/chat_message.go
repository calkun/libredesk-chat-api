package service

import (
	"slices"
	"strings"

	"libredesk-chat-api/internal/clients"
	"libredesk-chat-api/internal/services/api/types"

	"golang.org/x/net/html"
)

const attachmentText = "[attachment]"

// chatMessages converts a history, oldest first.
func chatMessages(source []clients.LibredeskMessage) []types.ChatMessage {
	messages := make([]types.ChatMessage, 0, len(source))
	for _, message := range source {
		messages = append(messages, chatMessage(message))
	}
	slices.SortStableFunc(messages, func(a, b types.ChatMessage) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return messages
}

func chatMessage(source clients.LibredeskMessage) types.ChatMessage {
	text := source.TextContent
	if strings.TrimSpace(text) == "" {
		text = source.Content
		if source.ContentType == "html" {
			text = htmlToText(text)
		}
	}
	lines := []string{}
	if text = strings.TrimSpace(text); text != "" {
		lines = append(lines, text)
	}
	for range source.Attachments {
		lines = append(lines, attachmentText)
	}
	if len(lines) == 0 {
		// For example a pasted picture that is not listed as an attachment.
		lines = append(lines, attachmentText)
	}

	from := types.ChatFromAgent
	if source.FromCustomer() {
		from = types.ChatFromCustomer
	}
	return types.ChatMessage{
		ID:         source.UUID,
		Text:       strings.Join(lines, "\n"),
		From:       from,
		AuthorName: strings.TrimSpace(source.Author.FirstName + " " + source.Author.LastName),
		CreatedAt:  source.CreatedAt.UTC(),
	}
}

// htmlToText keeps the text of an HTML fragment, with a line break for each
// block. It is a fallback: Libredesk normally sends the text as well.
func htmlToText(source string) string {
	var text strings.Builder
	tokenizer := html.NewTokenizer(strings.NewReader(source))
	hidden := ""
	for {
		kind := tokenizer.Next()
		if kind == html.ErrorToken {
			break
		}
		token := tokenizer.Token()
		switch {
		case hidden != "":
			if kind == html.EndTagToken && token.Data == hidden {
				hidden = ""
			}
		case kind == html.TextToken:
			text.WriteString(token.Data)
		case kind == html.StartTagToken && (token.Data == "script" || token.Data == "style"):
			hidden = token.Data
		case token.Data == "br", kind == html.EndTagToken && isBlockTag(token.Data):
			text.WriteByte('\n')
		}
	}
	return text.String()
}

func isBlockTag(tag string) bool {
	switch tag {
	case "p", "div", "li", "tr", "blockquote", "pre", "h1", "h2", "h3", "h4", "h5", "h6":
		return true
	}
	return false
}
