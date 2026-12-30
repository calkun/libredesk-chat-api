package service

import (
	"encoding/json"
	"testing"
	"time"

	"libredesk-chat-api/internal/clients"
)

func TestChatMessage(t *testing.T) {
	attachment := json.RawMessage(`{"name":"a.png"}`)
	tests := []struct {
		name     string
		source   clients.LibredeskMessage
		text     string
		from     string
		authorAs clients.LibredeskAuthor
	}{
		{name: "customer text keeps markup-like characters", source: clients.LibredeskMessage{Content: "1 < 2 <b>", TextContent: "1 < 2 <b>", ContentType: "text"}, authorAs: clients.LibredeskAuthor{Type: "contact"}, text: "1 < 2 <b>", from: "customer"},
		{name: "visitor is the customer", source: clients.LibredeskMessage{TextContent: "Hi"}, authorAs: clients.LibredeskAuthor{Type: "visitor"}, text: "Hi", from: "customer"},
		{name: "html uses the text version", source: clients.LibredeskMessage{Content: "<p>Hi &amp; <b>bye</b></p>", TextContent: "Hi & bye", ContentType: "html"}, authorAs: clients.LibredeskAuthor{Type: "agent"}, text: "Hi & bye", from: "agent"},
		{name: "html without a text version", source: clients.LibredeskMessage{Content: "<style>p{}</style><p>Hi &amp; <b>bye</b></p><p>Line<br>two</p><script>x()</script>", ContentType: "html"}, authorAs: clients.LibredeskAuthor{Type: "ai_agent"}, text: "Hi & bye\nLine\ntwo", from: "agent"},
		{name: "text and attachments", source: clients.LibredeskMessage{TextContent: "See", ContentType: "html", Attachments: []json.RawMessage{attachment, attachment}}, authorAs: clients.LibredeskAuthor{Type: "agent"}, text: "See\n[attachment]\n[attachment]", from: "agent"},
		{name: "only an attachment", source: clients.LibredeskMessage{ContentType: "html", Attachments: []json.RawMessage{attachment}}, authorAs: clients.LibredeskAuthor{Type: "agent"}, text: "[attachment]", from: "agent"},
		{name: "only a pasted picture", source: clients.LibredeskMessage{Content: `<p><img src="x"></p>`, ContentType: "html"}, authorAs: clients.LibredeskAuthor{Type: "agent"}, text: "[attachment]", from: "agent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.source.Author = tt.authorAs
			if got := chatMessage(tt.source); got.Text != tt.text || got.From != tt.from {
				t.Errorf("got %q from %q, want %q from %q", got.Text, got.From, tt.text, tt.from)
			}
		})
	}
}

func TestChatMessageIdentity(t *testing.T) {
	created := time.Date(2026, 12, 30, 10, 0, 0, 0, time.FixedZone("WIB", 7*3600))
	got := chatMessage(clients.LibredeskMessage{UUID: "u", TextContent: "Hi", CreatedAt: created, Author: clients.LibredeskAuthor{Type: "agent", FirstName: "Sam", LastName: ""}})
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"id":"u","text":"Hi","from":"agent","author_name":"Sam","created_at":"2026-12-30T03:00:00Z"}`; string(encoded) != want {
		t.Errorf("got %s, want %s", encoded, want)
	}
}
