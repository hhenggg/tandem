package main

import (
	"fmt"

	"github.com/hhenggg/tandem/internal/config"
	"github.com/hhenggg/tandem/internal/server"
	"github.com/spf13/cobra"
)

func newInitCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Get your server ready (only connects to it for now)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := findComposeFile(path)
			if err != nil {
				return err
			}
			cfg, err := config.Load(path)
			if err != nil {
				return err
			}
			// Reports what Docker rejects, before the server is touched.
			if _, err := config.Split(path, cfg.App, "1"); err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			if _, err := fmt.Fprintf(out, "Connecting to %s...\n", cfg.Server); err != nil {
				return err
			}
			// true does nothing, so this only tests the connection.
			if _, err := server.Run(cfg.Server, "true"); err != nil {
				return err
			}
			_, err = fmt.Fprintln(out, "Connected.")
			return err
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file to check")
	return cmd
}
