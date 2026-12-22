// Package config reads Tandem's settings from a Docker Compose file.
package config

import (
	"fmt"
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
}

// Load reads the compose file at path and returns its x-tandem settings.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read compose file: %w", err)
	}

	var file composeFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if file.Tandem == nil {
		return nil, fmt.Errorf("no x-tandem block found in %s", path)
	}

	if file.Tandem.Server == "" {
		return nil, fmt.Errorf("no server config found in x-tandem block in %s", path)
	}

	if file.Tandem.App == "" {
		return nil, fmt.Errorf("no app config found in x-tandem block in %s", path)
	}
	return file.Tandem, nil
}
