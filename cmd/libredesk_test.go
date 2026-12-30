package cmd

import (
	"strings"
	"testing"
	"time"

	"libredesk-chat-api/internal/clients"
	"libredesk-chat-api/internal/testutil/fakelibredesk"
)

func TestProbeLibredesk(t *testing.T) {
	fake := fakelibredesk.New(t)
	client, err := clients.NewLibredeskClient(fake.URL, fakelibredesk.InboxID, fakelibredesk.InboxSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The second run continues the first run's conversation.
	for run := 1; run <= 2; run++ {
		var out strings.Builder
		result := make(chan error, 1)
		go func() { result <- probeLibredesk(t.Context(), client, &out, 5*time.Second) }()
		for deadline := time.Now().Add(5 * time.Second); fake.MessageCount() < run*2-1; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the probe did not send a message")
			}
		}
		fake.AgentReply(t, probeCustomer.ExternalUserID, "<p>Hello</p>", "Hello")
		if err := <-result; err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "returned both messages") {
			t.Errorf("output = %s", out.String())
		}
	}
	if fake.ConversationCount() != 1 {
		t.Errorf("conversations = %d, want 1", fake.ConversationCount())
	}
}
