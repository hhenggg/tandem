package main

import (
	"errors"
	"fmt"

	"github.com/hhenggg/tandem/internal/config"
	"github.com/hhenggg/tandem/internal/server"
	"github.com/spf13/cobra"
)

func newInitCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Get your server ready (checks it, installs Docker and starts Traefik)",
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

			// Every app on the server shares Traefik, so it always needs one.
			if cfg.TLSEmail == "" {
				return errors.New("no tls_email config found in x-tandem, it is needed for HTTPS certificates")
			}

			out := cmd.OutOrStdout()
			if _, err := fmt.Fprintf(out, "Connecting to %s...\n", cfg.Server); err != nil {
				return err
			}
			version, err := server.Check(cfg.Server)
			if err != nil {
				return err
			}
			if version == "" {
				if _, err := fmt.Fprintln(out, "Docker is not installed. Installing it, which can take a few minutes..."); err != nil {
					return err
				}
				if err := server.InstallDocker(cfg.Server); err != nil {
					return err
				}
				version, err = server.Check(cfg.Server)
				if err != nil {
					return err
				}
				if version == "" {
					return errors.New("docker is still not found after installing it")
				}
			}
			if _, err := fmt.Fprintln(out, "Making sure Traefik is running..."); err != nil {
				return err
			}
			if err := server.StartTraefik(cfg.Server, cfg.TLSEmail); err != nil {
				return err
			}
			_, err = fmt.Fprintf(out, "The server is ready: Docker %s and Traefik are running.\n", version)
			return err
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file to check")
	return cmd
}
