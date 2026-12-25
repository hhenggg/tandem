package main

import (
	"github.com/hhenggg/tandem/internal/server"
	"github.com/spf13/cobra"
)

func newStatusCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the live release and its services",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig(path)
			if err != nil {
				return err
			}
			return server.Status(cfg.Server, cfg.App, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file of the app")
	return cmd
}
