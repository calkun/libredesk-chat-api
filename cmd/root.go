package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var (
	logLevel    string
	environment string
)

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:   "libredesk-chat-api",
	Short: "Libredesk chat trial backend",
	Long: `
    Backend of the Libredesk chat trial app. It owns customer accounts and
    relays chat between the mobile app and a self-hosted Libredesk.

    Settings come from environment variables or a .env file; see .env.example.
    Run with --help on subcommands for more details.`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "[FATAL] %v\n", err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.PersistentFlags().StringVar(
		&logLevel, "log-level", "",
		"Log level: debug, info, warn, error (default: LOG_LEVEL or info)",
	)
	rootCmd.PersistentFlags().StringVar(
		&environment, "env", "",
		"Deployment environment (default: ENVIRONMENT or development)",
	)
}
