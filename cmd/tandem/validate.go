package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/hhenggg/tandem/internal/config"
	"github.com/spf13/cobra"
)

// composeFiles are the default file names, in the order Docker Compose tries them.
var composeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

func newValidateCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Check the x-tandem settings in a compose file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if path == "" {
				found, err := findComposeFile()
				if err != nil {
					return err
				}
				path = found
			}
			if _, err := config.Load(path); err != nil {
				return err
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s is valid\n", path)
			return err
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file to check")
	return cmd
}

// findComposeFile returns the first default compose file in the current folder.
func findComposeFile() (string, error) {
	for _, name := range composeFiles {
		if _, err := os.Stat(name); err == nil {
			return name, nil
		}
	}
	return "", errors.New("no compose file found (looked for " +
		strings.Join(composeFiles, ", ") + "); use -f to choose one")
}
