package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"libredesk-chat-api/internal/clients"
	"libredesk-chat-api/internal/services/api/types"
	"libredesk-chat-api/internal/testutil/fakelibredesk"
)

func newChatTestService(t *testing.T) (*Service, *fakelibredesk.Server) {
	t.Helper()
	fake := fakelibredesk.New(t)
	client, err := clients.NewLibredeskClient(fake.URL, fakelibredesk.InboxID, fakelibredesk.InboxSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	return newTestService(t, func(deps *Deps) { deps.Libredesk = client }), fake
}

func history(t *testing.T, svc *Service, token string) []types.ChatMessage {
	t.Helper()
	resp := call(t, svc, "GET", "/chat/messages", token, nil)
	expect(t, resp, http.StatusOK, "")
	var data types.ChatMessagesResponse
	if err := json.Unmarshal(resp.Body.Data, &data); err != nil {
		t.Fatal(err)
	}
	return data.Messages
}

func TestChatEndpoints(t *testing.T) {
	svc, fake := newChatTestService(t)
	ada, _ := register(t, svc, "Ada")
	bob, _ := register(t, svc, "Bob")

	empty := call(t, svc, "GET", "/chat/messages", ada.AccessToken, nil)
	expect(t, empty, http.StatusOK, "")
	if string(empty.Body.Data) != `{"messages":[]}` {
		t.Errorf("empty history = %s", empty.Body.Data)
	}

	sent := call(t, svc, "POST", "/chat/messages", ada.AccessToken, types.SendChatMessageRequest{Text: "Ada's secret"})
	expect(t, sent, http.StatusCreated, "")
	var message types.ChatMessageResponse
	if err := json.Unmarshal(sent.Body.Data, &message); err != nil {
		t.Fatal(err)
	}
	if messages := history(t, svc, ada.AccessToken); len(messages) != 1 || messages[0] != message.Message || messages[0].AuthorName != "Ada" {
		t.Errorf("history = %+v, sent %+v", messages, message.Message)
	}

	if messages := history(t, svc, bob.AccessToken); len(messages) != 0 {
		t.Errorf("Bob reads Ada's messages: %+v", messages)
	}
	expect(t, call(t, svc, "POST", "/chat/messages", bob.AccessToken, types.SendChatMessageRequest{Text: "Bob here"}), http.StatusCreated, "")
	if messages := history(t, svc, ada.AccessToken); len(messages) != 1 {
		t.Errorf("Ada reads Bob's messages: %+v", messages)
	}

	for name, body := range map[string]any{
		"malformed": "{", "blank": types.SendChatMessageRequest{Text: " \n "}, "NUL": types.SendChatMessageRequest{Text: "a\x00"},
		"too long": types.SendChatMessageRequest{Text: strings.Repeat("é", 5001)},
	} {
		t.Run(name, func(t *testing.T) {
			expect(t, call(t, svc, "POST", "/chat/messages", ada.AccessToken, body), http.StatusBadRequest, "invalid_request_body")
		})
	}
	expect(t, call(t, svc, "POST", "/chat/messages", ada.AccessToken, types.SendChatMessageRequest{Text: strings.Repeat("é", 5000)}), http.StatusCreated, "")
	expect(t, call(t, svc, "GET", "/chat/messages", "", nil), http.StatusUnauthorized, "unauthorized")
	expect(t, call(t, svc, "POST", "/chat/messages", "", nil), http.StatusUnauthorized, "unauthorized")

	fake.SetHook(func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusInternalServerError)
		return true
	})
	expect(t, call(t, svc, "GET", "/chat/messages", ada.AccessToken, nil), http.StatusBadGateway, "chat_upstream_error")
	expect(t, call(t, svc, "POST", "/chat/messages", ada.AccessToken, types.SendChatMessageRequest{Text: "Hi"}), http.StatusBadGateway, "chat_upstream_error")
}

func TestChatUnavailableWithoutInbox(t *testing.T) {
	svc := newTestService(t, nil)
	ada, _ := register(t, svc, "Ada")
	expect(t, call(t, svc, "GET", "/chat/messages", ada.AccessToken, nil), http.StatusServiceUnavailable, "chat_unavailable")
	expect(t, call(t, svc, "POST", "/chat/messages", ada.AccessToken, types.SendChatMessageRequest{Text: "Hi"}), http.StatusServiceUnavailable, "chat_unavailable")
}
