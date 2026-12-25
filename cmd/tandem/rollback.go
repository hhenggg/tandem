package main

import (
	"fmt"

	"github.com/hhenggg/tandem/internal/server"
	"github.com/spf13/cobra"
)

func newRollbackCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "rollback",
		Short: "Go back to the release before the live one",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig(path)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if _, err := fmt.Fprintf(out, "Connecting to %s...\n", cfg.Server); err != nil {
				return err
			}
			return server.Rollback(cfg.Server, cfg.App, out)
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file of the app")
	return cmd
}
