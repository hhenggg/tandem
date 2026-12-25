// Package config reads Tandem's settings from a Docker Compose file.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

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

// unknownSetting matches the YAML library's message for a key that Config lacks.
var unknownSetting = regexp.MustCompile(`^(line \d+): field (.+) not found in type config\.Config$`)

// Load reads the compose file at path and returns its x-tandem settings.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read compose file: %w", err)
	}

	var file composeFile
	var problems []error
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	err = decoder.Decode(&file)
	// An unknown setting leaves the rest of the file decoded, so we can carry
	// on. Other type errors may leave settings unread. io.EOF means the file is
	// empty, which the x-tandem check below reports.
	allRead := true
	if typeErr, ok := errors.AsType[*yaml.TypeError](err); ok {
		for _, msg := range typeErr.Errors {
			if !unknownSetting.MatchString(msg) {
				allRead = false
			}
			msg = unknownSetting.ReplaceAllString(msg, `$1: unknown setting "$2" in x-tandem`)
			problems = append(problems, errors.New(msg))
		}
	} else if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	// A value that could not be read would look missing, so skip these checks.
	if allRead {
		if file.Tandem == nil {
			return nil, fmt.Errorf("no x-tandem block found in %s", path)
		}
		if file.Tandem.Server == "" {
			problems = append(problems, errors.New("no server config found in x-tandem"))
		}
		if file.Tandem.App == "" {
			problems = append(problems, errors.New("no app config found in x-tandem"))
		}
	}
	if problems != nil {
		return nil, fmt.Errorf("problems in %s:\n%w", path, errors.Join(problems...))
	}

	return file.Tandem, nil
}
