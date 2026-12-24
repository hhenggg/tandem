// Package config reads Tandem's settings from a Docker Compose file.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"go.yaml.in/yaml/v3"
)

// Config holds the settings in the top-level x-tandem block.
type Config struct {
	App    string `yaml:"app"`
	Server string `yaml:"server"`
}

// composeFile lists the parts of a compose file that Tandem reads.
type composeFile struct {
	Tandem *Config `yaml:"x-tandem"`
	// Other accepts Docker's own top-level keys (services, volumes, ...), so
	// strict decoding only rejects unknown settings inside x-tandem.
	Other map[string]any `yaml:",inline"`
}

// Load reads the compose file at path and returns its x-tandem settings.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read compose file: %w", err)
	}

	// We can't continue after these two, so return right away.
	var file composeFile
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	// io.EOF means the file is empty, which the next check reports.
	if err := decoder.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if file.Tandem == nil {
		return nil, fmt.Errorf("no x-tandem block found in %s", path)
	}

	// These don't depend on each other, so collect them all.
	var problems error
	if file.Tandem.Server == "" {
		problems = errors.Join(problems, fmt.Errorf("no server config found in x-tandem block in %s", path))
	}
	if file.Tandem.App == "" {
		problems = errors.Join(problems, fmt.Errorf("no app config found in x-tandem block in %s", path))
	}
	if problems != nil {
		return nil, problems
	}

	return file.Tandem, nil
}
