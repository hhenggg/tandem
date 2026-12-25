package main

import (
	"errors"
	"fmt"
	"slices"

	"github.com/hhenggg/tandem/internal/config"
	"github.com/hhenggg/tandem/internal/server"
	"github.com/spf13/cobra"
)

// onlyRelease is the only release until Tandem can switch between versions.
const onlyRelease = "1"

func newDeployCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Run your app on the server (it cannot switch versions yet)",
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
			files, err := config.Split(path, cfg.App, onlyRelease)
			if err != nil {
				return err
			}
			if files.Data == nil && files.Release == nil {
				return errors.New("no services found, there is nothing to deploy")
			}

			app := server.App{
				Name:        cfg.App,
				Release:     onlyRelease,
				Data:        files.Data,
				ReleaseFile: files.Release,
				Links:       files.Links,
			}
			var urls []string
			for _, name := range files.Routed {
				service := cfg.Services[name]
				app.Routes = append(app.Routes, server.Route{
					Service:    name,
					Domain:     service.Route,
					Port:       service.Port,
					HealthPath: service.HealthPath,
				})
				urls = append(urls, "https://"+service.Route)
			}
			slices.Sort(urls)

			out := cmd.OutOrStdout()
			if _, err := fmt.Fprintf(out, "Connecting to %s...\nStarting release %s. This can take a few minutes...\n", cfg.Server, onlyRelease); err != nil {
				return err
			}
			if err := server.Deploy(cfg.Server, app); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(out, "Release %s of %s is running.\n", onlyRelease, cfg.App); err != nil {
				return err
			}
			for _, url := range urls {
				if _, err := fmt.Fprintln(out, url); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file to deploy")
	return cmd
}
