package cmd

import (
	"errors"
	"fmt"

	postgres "libredesk-chat-api/db"
	"libredesk-chat-api/internal/app"

	gmigrate "github.com/golang-migrate/migrate/v4"
	"github.com/spf13/cobra"
)

var migrateSteps int

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Database migration commands",
}

var migrateUpCmd = &cobra.Command{
	Use:   "up",
	Short: "Run all database migrations",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		migrator, err := postgres.NewMigrator(app.LoadConfig(logLevel, environment).PostgresDBDSN)
		if err != nil {
			return err
		}
		defer migrator.Close()

		if err := migrator.Up(); err != nil && !errors.Is(err, gmigrate.ErrNoChange) {
			return fmt.Errorf("migrate up: %w", err)
		}
		cmd.Println("migrations applied successfully")
		return nil
	},
}

var migrateDownCmd = &cobra.Command{
	Use:   "down",
	Short: "Roll back database migrations (deletes the data they hold)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if migrateSteps <= 0 {
			return errors.New("steps must be greater than 0")
		}
		migrator, err := postgres.NewMigrator(app.LoadConfig(logLevel, environment).PostgresDBDSN)
		if err != nil {
			return err
		}
		defer migrator.Close()

		if err := migrator.Steps(-migrateSteps); err != nil {
			return fmt.Errorf("migrate down: %w", err)
		}
		cmd.Printf("rolled back %d migration(s)\n", migrateSteps)
		return nil
	},
}

func init() {
	migrateDownCmd.Flags().IntVarP(&migrateSteps, "steps", "s", 1, "number of migrations to roll back")
	migrateCmd.AddCommand(migrateUpCmd, migrateDownCmd)
	rootCmd.AddCommand(migrateCmd)
}
