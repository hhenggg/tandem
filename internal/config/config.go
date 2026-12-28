// Package config reads Tandem's settings from a Docker Compose file.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	defaultBake  = 5 * time.Minute
	defaultDrain = 30 * time.Second
)

// Config holds Tandem's settings: the top-level x-tandem block and the x-tandem
// block of each service.
type Config struct {
	App      string
	Server   string
	TLSEmail string
	Bake     time.Duration // how long to watch the new version before the old one is removed
	Drain    time.Duration // how long the old version gets to finish its open requests
	Canary   []int         // share of traffic in percent at each step before 100, nil without canary
	Rollback Rollback
	Notify   Notify
	Services map[string]Service // every service by name, with or without x-tandem
}

// settings is the x-tandem block as written. The values stay undecoded so that
// Load can decode them one at a time and name the bad one.
type settings struct {
	App      yaml.Node `yaml:"app"`
	Server   yaml.Node `yaml:"server"`
	TLSEmail yaml.Node `yaml:"tls_email"`
	Bake     yaml.Node `yaml:"bake"`
	Drain    yaml.Node `yaml:"drain"`
	Canary   yaml.Node `yaml:"canary"`
	Rollback yaml.Node `yaml:"rollback"`
	Notify   yaml.Node `yaml:"notify"`
}

// composeFile lists the parts of a compose file that Tandem reads.
type composeFile struct {
	Tandem   *settings `yaml:"x-tandem"`
	Services yaml.Node `yaml:"services"`
	Include  yaml.Node `yaml:"include"`
	Jobs     yaml.Node `yaml:"jobs"`
	// Other accepts Docker's other top-level keys (volumes, networks, ...), so
	// strict decoding only rejects unknown settings inside x-tandem.
	Other map[string]any `yaml:",inline"`
}

// appName matches the names Docker accepts for a project.
var appName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// emailAddress allows only plain characters, because tls_email is written into a
// YAML file and a shell script on the server.
var emailAddress = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)

// These match the YAML library's messages that name Go types.
var (
	unknownSetting = regexp.MustCompile(`(?s)^(line \d+): field (.+) not found in type config\.settings$`)
	notSettings    = regexp.MustCompile(`(?s)^(line \d+): cannot unmarshal .* into config\.(settings|serviceSettings)$`)
	notFile        = regexp.MustCompile(`(?s)^(line \d+): cannot unmarshal .* into config\.composeFile$`)
	notRollback    = regexp.MustCompile(`(?s)^(line \d+): cannot unmarshal .* into config\.rollbackSettings$`)
	notNotify      = regexp.MustCompile(`(?s)^(line \d+): cannot unmarshal .* into config\.notifySettings$`)
	notSlack       = regexp.MustCompile(`(?s)^(line \d+): cannot unmarshal .* into config\.slackSettings$`)
	notTelegram    = regexp.MustCompile(`(?s)^(line \d+): cannot unmarshal .* into config\.telegramSettings$`)
	notTextKey     = regexp.MustCompile(`(?s)^(line \d+): cannot unmarshal .* into string$`)
	notService     = regexp.MustCompile(`(?s)^(line \d+): cannot unmarshal .* into config\.serviceBlock$`)
	notServices    = regexp.MustCompile(`(?s)^(line \d+): cannot unmarshal .* into map\[string\]yaml\.Node$`)
	alreadySet     = regexp.MustCompile(`(?s)^(line \d+): field (.+) already set in type config\.\w+$`)
	// This one comes from an unquoted template such as {{ x }}.
	badMapKey = regexp.MustCompile(`(?s)^yaml: invalid map key: .*$`)
)

// plainMessage rewords a YAML library message for someone who does not know Go.
func plainMessage(msg string) string {
	msg = unknownSetting.ReplaceAllString(msg, `$1: unknown setting "$2" in x-tandem`)
	msg = alreadySet.ReplaceAllString(msg, `$1: setting "$2" is already set`)
	msg = notSettings.ReplaceAllString(msg, `$1: x-tandem must be a block of settings`)
	msg = notRollback.ReplaceAllString(msg, `$1: rollback must be a block of settings, such as auto: false`)
	msg = notNotify.ReplaceAllString(msg, `$1: notify must be a block of settings`)
	msg = notSlack.ReplaceAllString(msg, `$1: notify.slack must be a block of settings`)
	msg = notTelegram.ReplaceAllString(msg, `$1: notify.telegram must be a block of settings`)
	msg = notService.ReplaceAllString(msg, `$1: must be a block of settings, not a list or plain text`)
	msg = notServices.ReplaceAllString(msg, `$1: services must be a block of services`)
	msg = badMapKey.ReplaceAllString(msg, `a setting name must be text`)
	msg = notFile.ReplaceAllString(msg, `$1: the file must be a block of settings, not a list or plain text`)
	return notTextKey.ReplaceAllString(msg, `$1: a setting name must be text`)
}

// Load reads the compose file at path and returns Tandem's settings.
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
			problems = append(problems, errors.New(plainMessage(msg)))
		}
	} else if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	// Docker merges every YAML document, but Load reads settings only from the
	// first. A broken second one is left to Docker's library to report.
	var second yaml.Node
	if decoder.Decode(&second) == nil {
		problems = append(problems, fmt.Errorf("line %d: only one YAML document is supported", second.Line))
		allRead = false // its settings are unread
	}

	if file.Tandem == nil {
		if allRead {
			return nil, fmt.Errorf("no x-tandem block found in %s", path)
		}
		// The block could not be read. Empty settings let us carry on and
		// report the library's errors below.
		file.Tandem = &settings{}
	}

	// Docker reads .env from the compose file's folder too.
	env, err := readEnvFile(filepath.Join(filepath.Dir(path), ".env"))
	if err != nil {
		// Stop here: values after a bad line would wrongly be called not set.
		return nil, err
	}

	s := file.Tandem
	config := &Config{Bake: defaultBake, Drain: defaultDrain}
	appErr := readText(env, &s.App, "app", &config.App)
	if appErr == nil && config.App != "" && !appName.MatchString(config.App) {
		// The name is not shown, as it may come from a placeholder.
		appErr = fmt.Errorf("line %d: app must use only lower case letters, numbers, - and _, and start with a letter or number", s.App.Line)
	}
	serverErr := readText(env, &s.Server, "server", &config.Server)
	if serverErr == nil && strings.HasPrefix(config.Server, "-") {
		// ssh could read it as an option. It may come from a placeholder, so it is not shown.
		serverErr = fmt.Errorf("line %d: server must be an address such as deploy@203.0.113.10", s.Server.Line)
	}
	emailErr := readText(env, &s.TLSEmail, "tls_email", &config.TLSEmail)
	if emailErr == nil && config.TLSEmail != "" && !emailAddress.MatchString(config.TLSEmail) {
		// The value is not shown, as it may come from a placeholder.
		emailErr = fmt.Errorf("line %d: tls_email must be an email address such as you@example.com", s.TLSEmail.Line)
	}
	bakeErr := readDuration(env, &s.Bake, "bake", &config.Bake)
	// errors.Join below drops the nil ones.
	problems = append(problems, appErr, serverErr, emailErr,
		bakeErr,
		readDuration(env, &s.Drain, "drain", &config.Drain))
	canary, canaryProblems := readCanary(env, &s.Canary)
	config.Canary = canary
	problems = append(problems, canaryProblems...)
	bake := config.Bake
	if bakeErr != nil || !allRead {
		bake = 0 // a bake that could not be read is not called too short
	}
	rollback, rollbackProblems := readRollback(env, s, bake)
	config.Rollback = rollback
	problems = append(problems, rollbackProblems...)
	notify, notifyProblems := readNotify(env, &s.Notify)
	config.Notify = notify
	problems = append(problems, notifyProblems...)

	// A value that could not be read would look missing, so skip these checks.
	if allRead && serverErr == nil && config.Server == "" {
		problems = append(problems, errors.New("no server config found in x-tandem"))
	}
	if allRead && appErr == nil && config.App == "" {
		problems = append(problems, errors.New("no app config found in x-tandem"))
	}
	sectionProblems := checkSections(data, &file)
	problems = append(problems, sectionProblems...)
	services, serviceProblems := readServices(env, &file.Services)
	config.Services = services
	problems = append(problems, serviceProblems...)
	// A canary with a bad value still counts as a canary.
	if allRead && (len(canary) > 0 || len(canaryProblems) > 0) {
		if bakeErr == nil && config.Bake == 0 {
			problems = append(problems, fmt.Errorf("line %d: bake must be more than 0s with canary, as each step is watched for that long (default: 5m)", s.Bake.Line))
		}
		problems = append(problems, checkAutoForCanary(s, rollback))
		// A mistake in a service or an include may be why no route is seen.
		// errors.Join is nil when serviceProblems holds only nils.
		if len(sectionProblems) == 0 && errors.Join(serviceProblems...) == nil && !hasRoute(services) {
			problems = append(problems, fmt.Errorf("line %d: canary needs a service with a route, as there is no traffic to split without one", s.Canary.Line))
		}
	}
	problems = append(problems, env.checkPlaceholders(data)...)
	if err := errors.Join(problems...); err != nil {
		return nil, fmt.Errorf("problems in %s:\n%w", path, err)
	}

	return config, nil
}

// checkSections rejects the top-level sections that Tandem cannot split yet.
// Docker's library merges them away, so they are checked here.
func checkSections(data []byte, file *composeFile) []error {
	// The nodes show the line of each name. Load has already reported bad YAML.
	var document yaml.Node
	if yaml.Unmarshal(data, &document) != nil {
		return nil
	}
	var problems []error
	for _, section := range []struct {
		name  string
		value *yaml.Node
	}{{"include", &file.Include}, {"jobs", &file.Jobs}} {
		// A section that is left out counts as null too.
		if section.value.ShortTag() != "!!null" {
			line := keyLine(document.Content[0], section.name, section.value)
			problems = append(problems, fmt.Errorf("line %d: %s is not supported yet", line, section.name))
		}
	}
	return problems
}

// unknownSettings lists the settings in a block that Tandem does not know.
func unknownSettings(unknown map[string]yaml.Node, block string) []error {
	var problems []error
	// Sorted, because Go's map order is random.
	for _, name := range slices.Sorted(maps.Keys(unknown)) {
		line := unknown[name].Line
		// {webhook_url:https://...} is read as one name, which can hold a secret.
		if strings.Contains(name, ":") {
			problems = append(problems, fmt.Errorf(`line %d: a setting in %s needs a space after its ":"`, line, block))
			continue
		}
		problems = append(problems, fmt.Errorf("line %d: unknown setting %q in %s", line, name, block))
	}
	return problems
}

// readText fills in node's placeholders and decodes it into value. A setting
// that is left out or empty keeps the value it already has.
func readText(env environment, node *yaml.Node, name string, value *string) error {
	node, err := env.fill(node, name)
	if err != nil {
		return err
	}
	if err := node.Decode(value); err != nil {
		return fmt.Errorf("line %d: %s must be text", node.Line, name)
	}
	return nil
}

// readDuration is readText for durations, which must not be negative.
func readDuration(env environment, node *yaml.Node, name string, value *time.Duration) error {
	node, err := env.fill(node, name)
	if err != nil {
		return err
	}
	if err := node.Decode(value); err != nil {
		return fmt.Errorf("line %d: %s must be a duration such as 5m or 30s", node.Line, name)
	}
	if *value < 0 {
		return fmt.Errorf("line %d: %s must not be negative", node.Line, name)
	}
	return nil
}
