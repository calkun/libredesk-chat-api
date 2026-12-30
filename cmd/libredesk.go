package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"libredesk-chat-api/internal/app"
	"libredesk-chat-api/internal/clients"

	"github.com/spf13/cobra"
)

var libredeskProbeWait time.Duration

// probeCustomer is a fixed test customer, so repeated runs reuse one
// conversation.
var probeCustomer = clients.LibredeskCustomer{
	ExternalUserID: "libredesk-chat-api-probe",
	Email:          "probe@libredesk-chat-api.test",
	FirstName:      "Probe Test Customer",
}

var libredeskCmd = &cobra.Command{
	Use:   "libredesk",
	Short: "Libredesk commands",
}

var libredeskProbeCmd = &cobra.Command{
	Use:   "probe",
	Short: "Send a test message and time an agent's reply",
	Long: `
    Sends one message as a test customer, then waits for an agent to reply from
    the Libredesk dashboard and prints how long the reply took to arrive.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()

		cfg := app.LoadConfig(logLevel, environment)
		if !cfg.LibredeskConfigured() {
			return errors.New("LIBREDESK_INBOX_ID and LIBREDESK_INBOX_SECRET must be set in .env")
		}
		client, err := clients.NewLibredeskClient(cfg.LibredeskURL, cfg.LibredeskInboxID, cfg.LibredeskInboxSecret, nil)
		if err != nil {
			return err
		}
		return probeLibredesk(ctx, client, cmd.OutOrStdout(), libredeskProbeWait)
	},
}

func probeLibredesk(ctx context.Context, client *clients.LibredeskClient, out io.Writer, wait time.Duration) error {
	token, err := client.SignIn(ctx, probeCustomer)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Signed in as %q\n", probeCustomer.FirstName)

	socket, err := client.Connect(ctx, token)
	if err != nil {
		return err
	}
	defer socket.Close()
	fmt.Fprintln(out, "Live connection joined")

	text := "Probe message sent at " + time.Now().Format(time.TimeOnly) + ". Please reply to this."
	before := time.Now()
	conversationUUID, sent, err := sendProbeMessage(ctx, client, token, text)
	if err != nil {
		return err
	}
	after := time.Now()
	fmt.Fprintf(out, "Message stored in conversation %s\n", conversationUUID)
	// Libredesk stamped the message between before and after on this clock.
	fmt.Fprintf(out, "Libredesk's clock is between %d and %d ms ahead of this one\n",
		sent.CreatedAt.Sub(after).Milliseconds(), sent.CreatedAt.Sub(before).Milliseconds())
	fmt.Fprintf(out, "Waiting up to %s for a reply from the dashboard...\n", wait)

	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	var reply clients.LibredeskMessage
	for reply.UUID == "" {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return fmt.Errorf("no agent reply within %s", wait)
		case message, open := <-socket.Messages():
			if !open {
				return socket.Err()
			}
			if !message.FromCustomer() {
				reply = message
			}
		}
	}
	fmt.Fprintf(out, "Reply from %s: %q\n", reply.Author.FirstName, reply.TextContent)
	fmt.Fprintf(out, "Arrived %d ms after Libredesk created it\n", time.Since(reply.CreatedAt).Milliseconds())

	messages, err := client.GetMessages(ctx, token, conversationUUID)
	if err != nil {
		return err
	}
	stored := map[string]bool{}
	for _, message := range messages {
		stored[message.UUID] = true
	}
	if !stored[sent.UUID] || !stored[reply.UUID] {
		return errors.New("the stored conversation does not hold both messages")
	}
	fmt.Fprintln(out, "Fetching the conversation again returned both messages")
	return nil
}

func sendProbeMessage(ctx context.Context, client *clients.LibredeskClient, token, text string) (string, clients.LibredeskMessage, error) {
	conversations, err := client.ListConversations(ctx, token)
	if err != nil {
		return "", clients.LibredeskMessage{}, err
	}
	if len(conversations) > 0 {
		message, err := client.SendMessage(ctx, token, conversations[0].UUID, text)
		return conversations[0].UUID, message, err
	}

	conversation, messages, err := client.StartConversation(ctx, token, text)
	if err != nil {
		return "", clients.LibredeskMessage{}, err
	}
	for _, message := range messages {
		if message.FromCustomer() {
			return conversation.UUID, message, nil
		}
	}
	return "", clients.LibredeskMessage{}, errors.New("the started conversation does not hold the message")
}

func init() {
	libredeskProbeCmd.Flags().DurationVar(&libredeskProbeWait, "wait", 5*time.Minute, "how long to wait for the reply")
	libredeskCmd.AddCommand(libredeskProbeCmd)
	rootCmd.AddCommand(libredeskCmd)
}
