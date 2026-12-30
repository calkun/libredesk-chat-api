package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"libredesk-chat-api/internal/app"
	"libredesk-chat-api/internal/clients"
	"libredesk-chat-api/internal/services/api"

	"github.com/spf13/cobra"
)

// apiCmd represents the api command.
var apiCmd = &cobra.Command{
	Use:   "api",
	Short: "API service commands",
}

// apiStartCmd represents the command to start the API service.
var apiStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the API service",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		appCfg := app.LoadConfig(logLevel, environment)
		deps, err := app.Bootstrap(ctx, appCfg)
		if err != nil {
			return fmt.Errorf("bootstrap app: %w", err)
		}
		defer deps.DB.Close()

		var libredesk *clients.LibredeskClient
		if appCfg.LibredeskConfigured() {
			libredesk, err = clients.NewLibredeskClient(appCfg.LibredeskURL, appCfg.LibredeskInboxID, appCfg.LibredeskInboxSecret, nil)
			if err != nil {
				return fmt.Errorf("init libredesk client: %w", err)
			}
		} else {
			deps.Logger.Warn("LIBREDESK_INBOX_ID or LIBREDESK_INBOX_SECRET is not set; chat is unavailable")
		}

		svc, err := api.New(api.Deps{
			Logger:                   deps.Logger,
			Port:                     appCfg.APIPort,
			DB:                       deps.DB,
			SuperTokensConnectionURI: appCfg.SuperTokensConnectionURI,
			Libredesk:                libredesk,
		})
		if err != nil {
			return fmt.Errorf("init api service: %w", err)
		}

		runner := app.NewRunner(deps.Logger)
		defer app.GracefulShutdown(deps.Logger, svc)

		return runner.Run(ctx, svc)
	},
}

func init() {
	apiCmd.AddCommand(apiStartCmd)
	rootCmd.AddCommand(apiCmd)
}
