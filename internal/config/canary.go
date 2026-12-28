package config

import (
	"fmt"
	"regexp"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// canaryStep matches a whole percentage from 1% to 99%.
var canaryStep = regexp.MustCompile(`^([1-9][0-9]?)%$`)

// readCanary reads the canary list. It returns nil when canary is left out or
// empty.
func readCanary(env environment, node *yaml.Node) ([]int, []error) {
	list := node
	if node.Kind == yaml.AliasNode {
		list = node.Alias
	}
	if list.ShortTag() == "!!null" || (list.Kind == yaml.ScalarNode && list.Value == "") {
		return nil, nil
	}
	// A placeholder cannot stand for the whole list, as it only fills in text.
	if list.Kind != yaml.SequenceNode {
		return nil, []error{fmt.Errorf("line %d: canary must be a list, such as [10%%, 50%%]", node.Line)}
	}

	var steps []int
	var problems []error
	last := 0
	for _, item := range list.Content {
		filled, err := env.fill(item, "canary")
		if err != nil {
			problems = append(problems, err)
			continue
		}
		var text string
		var match []string
		if filled.Decode(&text) == nil {
			match = canaryStep.FindStringSubmatch(text)
		}
		if match == nil {
			// The value is not shown, as it may come from a placeholder.
			problems = append(problems, fmt.Errorf("line %d: canary values must be whole percentages from 1%% to 99%%, such as 10%% (100%% always comes last, so leave it out)", item.Line))
			continue
		}
		step, _ := strconv.Atoi(match[1]) // cannot fail, as it is one or two digits
		if step <= last {
			problems = append(problems, fmt.Errorf("line %d: canary values must go up, such as [10%%, 50%%]", item.Line))
		}
		last = step
		steps = append(steps, step)
	}
	return steps, problems
}

// checkAutoForCanary returns an error when rollback.auto is off.
func checkAutoForCanary(s *settings, rollback Rollback) error {
	if rollback.Auto {
		return nil
	}
	// Decoded again for the line number. readRollback has reported any problem.
	var written rollbackSettings
	_ = s.Rollback.Decode(&written)
	return fmt.Errorf("line %d: rollback.auto must not be false with canary, as nobody would stop a bad canary: remove rollback.auto or canary", written.Auto.Line)
}

// hasRoute reports whether any service has a route.
func hasRoute(services map[string]Service) bool {
	for _, service := range services {
		if service.Route != "" {
			return true
		}
	}
	return false
}
