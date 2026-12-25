package config

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"time"

	"go.yaml.in/yaml/v3"
)

// checkInterval is the time between two checks of a new release.
const checkInterval = 30 * time.Second

// Rollback holds the settings that decide when a release is rolled back.
type Rollback struct {
	Auto               bool    // whether Tandem rolls back by itself
	FailErrorRate      float64 // in percent, 5 means 5%
	InstantErrorRate   float64 // in percent
	MaxLatencyIncrease float64 // 1.5 means 1.5 times as slow
	FailedChecks       int     // failed checks in a row before a rollback
	MinRequests        int     // with fewer requests a check does not judge errors or speed
}

var defaultRollback = Rollback{
	Auto:               true,
	FailErrorRate:      5,
	InstantErrorRate:   10,
	MaxLatencyIncrease: 1.5,
	FailedChecks:       3,
	MinRequests:        20,
}

// rollbackSettings is the rollback block as written.
type rollbackSettings struct {
	Auto               yaml.Node `yaml:"auto"`
	FailErrorRate      yaml.Node `yaml:"fail_error_rate"`
	InstantErrorRate   yaml.Node `yaml:"instant_error_rate"`
	MaxLatencyIncrease yaml.Node `yaml:"max_latency_increase"`
	FailedChecks       yaml.Node `yaml:"failed_checks"`
	MinRequests        yaml.Node `yaml:"min_requests"`
	// Node.Decode has no strict mode, so unknown settings are collected here.
	Unknown map[string]yaml.Node `yaml:",inline"`
}

// numberWithUnit matches values such as 5% and 1.5x.
var numberWithUnit = regexp.MustCompile(`^(\d+(?:\.\d+)?)(%|x)$`)

// readRollback reads the rollback block. bake is 0 when nothing is watched, or
// when it could not be read.
func readRollback(env environment, s *settings, bake time.Duration) (Rollback, []error) {
	rollback := defaultRollback
	var written rollbackSettings
	problems := decodeProblems(s.Rollback.Decode(&written), "")
	for _, name := range slices.Sorted(maps.Keys(written.Unknown)) {
		line := written.Unknown[name].Line
		problems = append(problems, fmt.Errorf("line %d: unknown setting %q in rollback", line, name))
	}

	// Some of these are nil. errors.Join drops those.
	problems = append(problems,
		readParsed(env, &written.Auto, "auto", "true or false", func(text string) bool {
			rollback.Auto = text == "true"
			return text == "true" || text == "false"
		}),
		readParsed(env, &written.FailErrorRate, "fail_error_rate",
			"a percentage above 0% and up to 100%, such as 5%", percentage(&rollback.FailErrorRate)),
		readParsed(env, &written.InstantErrorRate, "instant_error_rate",
			"a percentage above 0% and up to 100%, such as 10%", percentage(&rollback.InstantErrorRate)),
		readParsed(env, &written.MaxLatencyIncrease, "max_latency_increase", "above 1x, such as 1.5x", func(text string) bool {
			number, ok := parseNumber(text, "x")
			rollback.MaxLatencyIncrease = number
			return ok && number > 1
		}),
		readParsed(env, &written.FailedChecks, "failed_checks",
			"a whole number, 1 or more", count(&rollback.FailedChecks)),
		readParsed(env, &written.MinRequests, "min_requests",
			"a whole number, 1 or more", count(&rollback.MinRequests)))

	// Comparing settings makes sense only once each one is right.
	if errors.Join(problems...) != nil {
		return rollback, problems
	}

	if rollback.InstantErrorRate <= rollback.FailErrorRate {
		line := written.InstantErrorRate.Line
		if line == 0 { // left out
			line = written.FailErrorRate.Line
		}
		problems = append(problems, fmt.Errorf("line %d: rollback.instant_error_rate must be higher than rollback.fail_error_rate (defaults: 10%% and 5%%)", line))
	}

	// The first check is after one interval. Dividing bake cannot overflow, as
	// multiplying by a huge failed_checks would.
	if rollback.Auto && bake != 0 && int(bake/checkInterval) < rollback.FailedChecks {
		line := s.Bake.Line
		if line == 0 { // left out
			line = written.FailedChecks.Line
		}
		problems = append(problems, fmt.Errorf("line %d: bake is too short for rollback.failed_checks, with one check every 30s (default bake: 5m)", line))
	}
	return rollback, problems
}

// readParsed is readText for a rollback setting. parse stores the value and
// reports whether it is right. want says what a right value looks like.
func readParsed(env environment, node *yaml.Node, name, want string, parse func(text string) bool) error {
	node, err := env.fill(node, "rollback."+name)
	if err != nil {
		return err
	}
	var text string
	// An empty setting keeps its default.
	if err := node.Decode(&text); err != nil || (text != "" && !parse(text)) {
		// The value is not shown, as it may come from a placeholder.
		return fmt.Errorf("line %d: rollback.%s must be %s", node.Line, name, want)
	}
	return nil
}

// parseNumber reads a number that has unit directly after it.
func parseNumber(text, unit string) (float64, bool) {
	match := numberWithUnit.FindStringSubmatch(text)
	if match == nil || match[2] != unit {
		return 0, false
	}
	number, err := strconv.ParseFloat(match[1], 64)
	return number, err == nil
}

// percentage is a parse function for readParsed.
func percentage(value *float64) func(string) bool {
	return func(text string) bool {
		number, ok := parseNumber(text, "%")
		*value = number
		return ok && number > 0 && number <= 100
	}
}

// count is a parse function for readParsed.
func count(value *int) func(string) bool {
	return func(text string) bool {
		number, err := strconv.Atoi(text)
		*value = number
		return err == nil && number >= 1
	}
}
