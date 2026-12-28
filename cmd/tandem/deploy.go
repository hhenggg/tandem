package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hhenggg/tandem/internal/config"
	"github.com/hhenggg/tandem/internal/server"
	"github.com/spf13/cobra"
)

func newDeployCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Start a new release of your app and switch to it",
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
			// Only the server knows the number of the new release. We split with
			// any number first, so a bad file is reported before connecting.
			files, err := config.Split(path, cfg.App, "1")
			if err != nil {
				return err
			}
			if files.Data == nil && files.Release == nil {
				return errors.New("no services found, there is nothing to deploy")
			}

			out := cmd.OutOrStdout()
			if _, err := fmt.Fprintf(out, "Connecting to %s...\n", cfg.Server); err != nil {
				return err
			}
			previous, last, liveRoutes, err := server.LiveRelease(cfg.Server, cfg.App)
			if err != nil {
				return err
			}
			// Not previous+1: after a rollback the highest numbers are not live, and a
			// number is never used twice.
			release := last + 1
			files, err = config.Split(path, cfg.App, strconv.Itoa(release))
			if err != nil {
				return err
			}

			app := server.App{
				Name:        cfg.App,
				Release:     release,
				Previous:    previous,
				Drain:       cfg.Drain,
				Bake:        cfg.Bake,
				Rollback:    cfg.Rollback,
				Notify:      cfg.Notify,
				Data:        files.Data,
				ReleaseFile: files.Release,
				Links:       files.Links,
				Canary:      cfg.Canary,
				LiveRoutes:  liveRoutes,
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

			canary := app.HasCanary()
			if err := server.Deploy(cfg.Server, app, out); err != nil {
				return err
			}
			if files.Release == nil {
				_, err := fmt.Fprintf(out, "The data services of %s are running.\n", cfg.App)
				return err
			}
			ready := fmt.Sprintf("Release %d of %s is live.", release, cfg.App)
			if canary {
				ready = fmt.Sprintf("Release %d is ready. It gets the traffic in steps: %s, each watched for %s.", release, steps(cfg.Canary), cfg.Bake)
			}
			if _, err := fmt.Fprintln(out, ready); err != nil {
				return err
			}
			for _, url := range urls {
				if _, err := fmt.Fprintln(out, url); err != nil {
					return err
				}
			}
			// A first release has nothing to go back to, so it is not watched.
			if previous > 0 && cfg.Bake > 0 {
				wait := "Ctrl+C is safe, the server goes on by itself..."
				if !canary {
					wait = fmt.Sprintf("Watching it for %s. %s", cfg.Bake, wait)
				}
				if _, err := fmt.Fprintln(out, wait); err != nil {
					return err
				}
			}
			// The server still has work to do without a watch, such as removing the
			// old release, and may have something to say about it.
			return server.Follow(cfg.Server, cfg.App, release, out)
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file to deploy")
	return cmd
}

// steps lists the shares of a canary, such as "10%, 50%, 100%".
func steps(canary []int) string {
	var text strings.Builder
	for _, share := range canary {
		fmt.Fprintf(&text, "%d%%, ", share)
	}
	return text.String() + "100%"
}
