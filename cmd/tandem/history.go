package main

import (
	"github.com/hhenggg/tandem/internal/server"
	"github.com/spf13/cobra"
)

func newHistoryCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "history",
		Short: "Show the last releases and rollbacks, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig(path)
			if err != nil {
				return err
			}
			return server.History(cfg.Server, cfg.App, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file of the app")
	return cmd
}
