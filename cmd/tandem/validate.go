package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/hhenggg/tandem/internal/config"
	"github.com/spf13/cobra"
)

// composeFiles are the default file names, in the order Docker Compose tries them.
var composeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

func newValidateCmd() *cobra.Command {
	var path string
	var show bool
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Check the x-tandem settings in a compose file",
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
			// Also run when nothing is shown, to report what Docker rejects.
			files, err := config.Split(path, cfg.App, "1")
			if err != nil {
				return err
			}
			if show {
				return printFiles(cmd.OutOrStdout(), files)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s is valid\n", path)
			return err
		},
	}
	cmd.Flags().StringVarP(&path, "file", "f", "", "compose file to check")
	cmd.Flags().BoolVar(&show, "show", false, "print the files Tandem would make, including secret values")
	return cmd
}

// printFiles writes the files as two YAML documents.
func printFiles(out io.Writer, files *config.Files) error {
	var documents []string
	if files.Data != nil {
		documents = append(documents, "# Data file: a release never replaces it\n"+string(files.Data))
	}
	if files.Release != nil {
		documents = append(documents, "# Release file: every release gets a new one\n"+string(files.Release))
	}
	_, err := io.WriteString(out, strings.Join(documents, "---\n"))
	return err
}

// findComposeFile returns path, or when it is empty the first default compose
// file in the current folder.
func findComposeFile(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	for _, name := range composeFiles {
		if _, err := os.Stat(name); err == nil {
			return name, nil
		}
	}
	return "", errors.New("no compose file found (looked for " +
		strings.Join(composeFiles, ", ") + "); use -f to choose one")
}

// loadConfig reads the settings of the compose file at path, or of the default
// one when path is empty.
func loadConfig(path string) (*config.Config, error) {
	path, err := findComposeFile(path)
	if err != nil {
		return nil, err
	}
	return config.Load(path)
}
