package main

import (
	"errors"
	"fmt"

	"github.com/hhenggg/tandem/internal/server"
	"github.com/spf13/cobra"
)

func newLogsCmd() *cobra.Command {
	var path string
	var options server.LogOptions
	cmd := &cobra.Command{
		Use:   "logs [service]",
		Short: "Show the logs of your app, or of one service",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if options.Tail < 0 {
				return errors.New("--tail must be 0 or more")
			}
			cfg, err := loadConfig(path)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				service, found := cfg.Services[args[0]]
				if !found {
					return fmt.Errorf("there is no service %q in the compose file", args[0])
				}
				options.Service = args[0]
				// Stateful services run apart from the releases.
				options.Data = service.Role == "stateful"
			}
			if options.Canary && options.Data {
				return fmt.Errorf("--canary does not work with %s, as a data service is not part of a release", options.Service)
			}
			return server.Logs(cfg.Server, cfg.App, options, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file of the app")
	// No -f for --follow, as it means --file in every command.
	cmd.Flags().BoolVar(&options.Follow, "follow", false, "go on printing new lines, until Ctrl+C")
	cmd.Flags().BoolVar(&options.Canary, "canary", false, "show the new release of a canary, not the live one")
	cmd.Flags().IntVar(&options.Tail, "tail", 100, "how many of the last lines to show for each container")
	return cmd
}
