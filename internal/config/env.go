package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/compose-spec/compose-go/v2/template"
	"go.yaml.in/yaml/v3"
)

// environment is the values in the .env file, by name. Placeholders and .env
// work as in Docker, through Docker's own library.
type environment map[string]string

// lookup finds a value. The terminal wins over .env, even with an empty value.
func (env environment) lookup(name string) (string, bool) {
	if value, found := os.LookupEnv(name); found {
		return value, true
	}
	value, found := env[name]
	return value, found
}

// These match the messages of the dotenv library.
var (
	unclosedQuote = regexp.MustCompile(`^line \d+: unterminated quoted value `)
	badEnvLine    = regexp.MustCompile(`^line (\d+): `)
)

// readEnvFile reads the .env file at path. A file that does not exist has no
// values. The library's errors are never shown, since they can hold a secret.
func readEnvFile(path string) (environment, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read .env file: %w", err)
	}
	values, err := dotenv.ParseWithLookup(bytes.NewReader(data), os.LookupEnv)
	if err == nil {
		return values, nil
	}

	message := err.Error()
	if start := unclosedQuote.FindString(message); start != "" {
		// The library gives the wrong line here, so we find the quote ourselves.
		quote := bytes.LastIndex(data, []byte(message[len(start):]))
		line := bytes.Count(data[:quote], []byte("\n")) + 1
		return nil, fmt.Errorf("read %s: line %d: the quote is never closed", path, line)
	}
	if match := badEnvLine.FindStringSubmatch(message); match != nil {
		return nil, fmt.Errorf("read %s: line %s: must look like NAME=value", path, match[1])
	}
	return nil, fmt.Errorf("read %s: a value has a placeholder that cannot be filled in", path)
}

// expand fills in the placeholders in text, and lists what is wrong with them.
// The problems never show a value.
func (env environment) expand(text string) (string, []string) {
	// Docker leaves a name that is not set blank. We call it missing.
	replace := func(substring string, mapping template.Mapping, config *template.Config) (string, error) {
		value, applied, err := template.DefaultReplacementAppliedFunc(substring, mapping, config)
		if err == nil && !applied {
			err = &template.MissingRequiredError{Variable: strings.Trim(substring, "${}")}
		}
		return value, err
	}
	result, err := template.SubstituteWithOptions(text, env.lookup,
		template.WithoutLogging, template.WithReplacementFunction(replace))
	if err == nil {
		return result, nil
	}

	all := []error{err}
	if joined, ok := errors.AsType[interface {
		error
		Unwrap() []error
	}](err); ok {
		all = joined.Unwrap()
	}
	var problems []string
	for _, err := range all {
		problem := "has a placeholder that is not valid, use ${NAME} or ${NAME:-default}, or $$ for a dollar sign"
		// The error's Reason is not shown, as it may hold a value.
		if missing, ok := errors.AsType[*template.MissingRequiredError](err); ok {
			state := "not set"
			if _, found := env.lookup(missing.Variable); found {
				state = "empty"
			}
			problem = fmt.Sprintf("uses ${%s}, but %s is %s", missing.Variable, missing.Variable, state)
		}
		if !slices.Contains(problems, problem) {
			problems = append(problems, problem)
		}
	}
	return result, problems
}

// fill returns node with its placeholders filled in, or node itself when it has
// none. name is the setting, for errors.
func (env environment) fill(node *yaml.Node, name string) (*yaml.Node, error) {
	scalar := node
	if node.Kind == yaml.AliasNode {
		scalar = node.Alias
	}
	if scalar.Kind != yaml.ScalarNode || !strings.Contains(scalar.Value, "$") {
		return node, nil
	}

	text, problems := env.expand(scalar.Value)
	if len(problems) > 0 {
		for i, problem := range problems {
			problems[i] = fmt.Sprintf("line %d: %s %s", node.Line, name, problem)
		}
		return nil, errors.New(strings.Join(problems, "\n"))
	}

	// A new node, because other settings may share the old one through an anchor.
	// It is marked as text, so a value such as "a: [b]" is not read as YAML.
	filled := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: text, Line: node.Line}
	if text == "" {
		filled.Tag = "!!null" // counts as left empty, so the default is kept
	}
	return filled, nil
}

// checkPlaceholders lists what is wrong with the placeholders in every value of
// the file, so that Docker's own settings are checked too.
func (env environment) checkPlaceholders(data []byte) []error {
	var problems []error
	// An anchored value is checked once, and one that holds itself cannot loop.
	seen := map[*yaml.Node]bool{}
	var walk func(node *yaml.Node, name string)
	walk = func(node *yaml.Node, name string) {
		if node.Kind == yaml.AliasNode {
			node = node.Alias
		}
		if seen[node] {
			return
		}
		seen[node] = true

		switch node.Kind {
		case yaml.ScalarNode:
			if _, err := env.fill(node, name); err != nil {
				problems = append(problems, err)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				key := node.Content[i].Value
				// x-tandem is checked already. Other x- blocks are templates,
				// which are checked where an alias uses them.
				if strings.HasPrefix(key, "x-") {
					continue
				}
				child := name
				if key != "<<" { // a merge adds no level
					child = strings.TrimPrefix(name+"."+key, ".")
				}
				walk(node.Content[i+1], child)
			}
		default: // a document or a list
			for _, child := range node.Content {
				walk(child, name)
			}
		}
	}

	// A file can hold several YAML documents. A broken one ends the loop, and is
	// reported when Docker's library reads the file.
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var document yaml.Node
		if decoder.Decode(&document) != nil {
			return problems
		}
		walk(&document, "")
	}
}

// expanded fills in a value from Docker's own settings when it is text. Its
// problems are ignored here, as checkPlaceholders reports them.
func (env environment) expanded(value any) any {
	text, ok := value.(string)
	if !ok {
		return value
	}
	result, _ := env.expand(text)
	return result
}
