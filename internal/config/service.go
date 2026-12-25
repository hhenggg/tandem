package config

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Service holds the settings in one service's x-tandem block.
type Service struct {
	Route      string // lower case domain, "" when the service has no public address
	Port       int    // the port the app listens on inside the container, 0 when not set
	HealthPath string // the URL path that answers when the app is ready, "" when not set
	Role       string // "stateful" or ""
}

// serviceSettings is a service's x-tandem block as written.
type serviceSettings struct {
	Route      yaml.Node `yaml:"route"`
	Port       yaml.Node `yaml:"port"`
	HealthPath yaml.Node `yaml:"health_path"`
	Role       yaml.Node `yaml:"role"`
	// Node.Decode has no strict mode, so unknown settings are collected here.
	Unknown map[string]yaml.Node `yaml:",inline"`
}

// serviceBlock lists the parts of a service that Tandem reads.
type serviceBlock struct {
	Build       yaml.Node       `yaml:"build"`
	Extends     yaml.Node       `yaml:"extends"`
	Healthcheck any             `yaml:"healthcheck"`
	Tandem      serviceSettings `yaml:"x-tandem"`
	// Other makes the library check Docker's own settings for duplicate keys.
	Other map[string]any `yaml:",inline"`
}

// The last part must start with a letter, so IP addresses do not match.
var domain = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]([a-z0-9-]*[a-z0-9])?$`)

// readServices reads every service in the services block.
func readServices(env environment, node *yaml.Node) (map[string]Service, []error) {
	var blocks map[string]yaml.Node
	problems := decodeProblems(node.Decode(&blocks), "")

	services := map[string]Service{}
	usedBy := map[string]string{} // domain -> service name
	// Sorted, because Go's map order is random.
	for _, name := range slices.Sorted(maps.Keys(blocks)) {
		block := blocks[name]
		service, serviceProblems := readService(env, name, &block, usedBy)
		services[name] = service
		problems = append(problems, serviceProblems...)
	}
	return services, problems
}

// readService reads one service and records its domain in usedBy.
func readService(env environment, name string, node *yaml.Node, usedBy map[string]string) (Service, []error) {
	var block serviceBlock
	err := node.Decode(&block)
	problems := decodeProblems(err, "service "+name+": ")

	// A field that is left out counts as null too.
	if block.Build.ShortTag() != "!!null" {
		line := keyLine(node, "build", &block.Build)
		problems = append(problems, fmt.Errorf("line %d: service %s: build is not supported, use a ready-made image instead", line, name))
	}
	// Refused because Load would not see the settings that extends brings in.
	if block.Extends.ShortTag() != "!!null" {
		line := keyLine(node, "extends", &block.Extends)
		problems = append(problems, fmt.Errorf("line %d: service %s: extends is not supported yet", line, name))
	}
	for _, setting := range slices.Sorted(maps.Keys(block.Tandem.Unknown)) {
		line := block.Tandem.Unknown[setting].Line
		problems = append(problems, fmt.Errorf("line %d: service %s: unknown setting %q in x-tandem", line, name, setting))
	}

	service, settingProblems := readServiceSettings(env, name, &block, err == nil)
	problems = append(problems, settingProblems...)

	if service.Route != "" {
		if other, used := usedBy[service.Route]; used {
			// The domain is not shown, as it may come from a placeholder.
			problems = append(problems, fmt.Errorf("line %d: service %s: route is already used by service %s", block.Tandem.Route.Line, name, other))
		} else {
			usedBy[service.Route] = name
		}
	}
	return service, problems
}

// keyLine returns the line of key in block. The library gives the line of the
// value, which can start below its name.
func keyLine(block *yaml.Node, key string, value *yaml.Node) int {
	if block.Kind == yaml.AliasNode {
		block = block.Alias
	}
	for i := 0; i+1 < len(block.Content); i += 2 {
		name, paired := block.Content[i], block.Content[i+1]
		if name.Value == key && paired.Line == value.Line && paired.Column == value.Column {
			return name.Line
		}
	}
	// A << merge brought the setting from somewhere else.
	return value.Line
}

// readServiceSettings reads the x-tandem values and checks that a routed service
// has what it needs. allRead is false when part of the block could not be read.
func readServiceSettings(env environment, name string, block *serviceBlock, allRead bool) (Service, []error) {
	var service Service
	settings := &block.Tandem
	routeErr := readRoute(env, &settings.Route, "service "+name+": route", &service.Route)
	portErr := readPort(env, &settings.Port, "service "+name+": port", &service.Port)
	healthErr := readHealthPath(env, &settings.HealthPath, "service "+name+": health_path", &service.HealthPath)
	roleErr := readRole(env, &settings.Role, "service "+name+": role", &service.Role)
	// Some of these are nil. errors.Join in Load drops those.
	problems := []error{routeErr, portErr, healthErr, roleErr}

	// A route with a bad value still counts as a route.
	routed := routeErr != nil || service.Route != ""
	// An unread setting would look missing, as would one with a bad value.
	if !routed || !allRead {
		return service, problems
	}
	if portErr == nil && service.Port == 0 {
		problems = append(problems, fmt.Errorf("line %d: service %s: a route needs a port", settings.Route.Line, name))
	}
	if healthErr == nil && service.HealthPath == "" && !hasHealthcheck(env, block.Healthcheck) {
		problems = append(problems, fmt.Errorf("line %d: service %s: a route needs a health_path or a Docker healthcheck", settings.Route.Line, name))
	}
	return service, problems
}

// readRoute is readText for domains.
func readRoute(env environment, node *yaml.Node, name string, value *string) error {
	var text string
	if err := readText(env, node, name, &text); err != nil {
		return err
	}
	text = strings.ToLower(text) // domains ignore case
	if text != "" && !domain.MatchString(text) {
		return fmt.Errorf("line %d: %s must be a domain such as app.example.com", node.Line, name)
	}
	*value = text
	return nil
}

// readPort is readText for port numbers.
func readPort(env environment, node *yaml.Node, name string, value *int) error {
	filled, err := env.fill(node, name)
	if err != nil {
		return err
	}
	if filled != node {
		// Without the text mark YAML reads the value as if written in the file,
		// so "${PORT}" can be a number.
		filled.Tag = ""
	}
	// Decoding into an int would silently turn 80.5 into 80.
	var decoded any
	err = filled.Decode(&decoded)
	if err == nil && (decoded == nil || decoded == "") {
		return nil
	}
	port, isInt := decoded.(int)
	if err != nil || !isInt || port < 1 || port > 65535 {
		return fmt.Errorf("line %d: %s must be a number from 1 to 65535", node.Line, name)
	}
	*value = port
	return nil
}

// readHealthPath is readText for URL paths.
func readHealthPath(env environment, node *yaml.Node, name string, value *string) error {
	var text string
	if err := readText(env, node, name, &text); err != nil {
		return err
	}
	if text != "" && !strings.HasPrefix(text, "/") {
		return fmt.Errorf("line %d: %s must start with /, such as /health", node.Line, name)
	}
	*value = text
	return nil
}

// readRole is readText for the role.
func readRole(env environment, node *yaml.Node, name string, value *string) error {
	var text string
	if err := readText(env, node, name, &text); err != nil {
		return err
	}
	if text != "" && text != "stateful" {
		return fmt.Errorf("line %d: %s must be stateful, or left out", node.Line, name)
	}
	*value = text
	return nil
}

// hasHealthcheck reports whether a service's healthcheck setting defines a test.
// Without a test Docker uses the image's own check, which we cannot see.
func hasHealthcheck(env environment, value any) bool {
	check, ok := value.(map[string]any)
	if !ok {
		return false
	}
	// Docker fills in placeholders here too, and accepts all of these.
	switch strings.ToLower(fmt.Sprint(env.expanded(check["disable"]))) {
	case "true", "yes", "y", "on":
		return false
	}
	switch test := check["test"].(type) {
	case string:
		return env.expanded(test) != ""
	case []any:
		return len(test) > 0 && env.expanded(test[0]) != "NONE"
	}
	return false
}

// decodeProblems turns a decode error into plain errors, with prefix put after
// the line number.
func decodeProblems(err error, prefix string) []error {
	if err == nil {
		return nil
	}
	typeErr, ok := errors.AsType[*yaml.TypeError](err)
	if !ok {
		return []error{errors.New(prefix + plainMessage(err.Error()))}
	}
	var problems []error
	for _, msg := range typeErr.Errors {
		line, problem, _ := strings.Cut(plainMessage(msg), ": ")
		problems = append(problems, errors.New(line+": "+prefix+problem))
	}
	return problems
}
