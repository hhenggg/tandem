package config

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/paths"
	"github.com/compose-spec/compose-go/v2/types"
)

// edgeNetwork is the key of the network that a routed service shares with Traefik.
const edgeNetwork = "tandem-edge"

// Files holds the two compose files made from the user's file. One is nil when
// it would have no services.
type Files struct {
	Data    []byte   // the stateful services, which a release never replaces
	Release []byte   // every other service
	Routed  []string // the release services that have a route, sorted
	Links   []Link   // where a release service needs to reach a stateful one
}

// Link puts a stateful service on a network of the release.
type Link struct {
	Service string
	Network string   // the name Docker gives the network
	Names   []string // what the release calls the service there
}

// Split makes the data file and the release file from the compose file at path.
func Split(path, app, release string) (*Files, error) {
	// Docker reads .env from the compose file's folder, and the terminal wins.
	env, err := readEnvFile(filepath.Join(filepath.Dir(path), ".env"))
	if err != nil {
		return nil, err
	}
	mapping := types.Mapping{}
	maps.Copy(mapping, env)
	maps.Copy(mapping, types.NewMapping(os.Environ()))

	written, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read compose file: %w", err)
	}
	project, err := loadProject(path, app, mapping)
	if err != nil {
		// The library's error can hold a secret, so it is never shown.
		return nil, explain(path, app)
	}

	var dataNames, releaseNames []string
	stateful := map[string]bool{}
	for name, service := range project.Services {
		// Read from the loaded project, which includes what a service gets
		// through extends and include.
		settings, _ := service.Extensions["x-tandem"].(map[string]any)
		if settings["role"] == "stateful" {
			dataNames = append(dataNames, name)
			stateful[name] = true
		} else {
			releaseNames = append(releaseNames, name)
		}
	}
	if err := errors.Join(checkConflicts(project, stateful, written)...); err != nil {
		return nil, fmt.Errorf("problems in %s:\n%w", path, err)
	}

	releaseName := app + "-" + release
	slices.Sort(dataNames) // for the order of the links
	files := Files{Links: links(project, releaseName, dataNames, releaseNames)}
	for _, name := range slices.Sorted(slices.Values(releaseNames)) {
		if routed(project.Services[name]) {
			files.Routed = append(files.Routed, name)
		}
	}
	if files.Data, err = makeFile(project, app+"-data", dataNames, false); err != nil {
		return nil, explain(path, app)
	}
	if files.Release, err = makeFile(project, releaseName, releaseNames, true); err != nil {
		return nil, explain(path, app)
	}
	return &files, nil
}

// routed reports whether a service has a route.
func routed(service types.ServiceConfig) bool {
	settings, _ := service.Extensions["x-tandem"].(map[string]any)
	route, _ := settings["route"].(string)
	return route != ""
}

// links lists the networks that a stateful service shares with a release
// service. Each file gets its own network for such a key, so deploy joins them.
func links(project *types.Project, releaseName string, dataNames, releaseNames []string) []Link {
	used := map[string]bool{}
	for _, name := range releaseNames {
		for key := range project.Services[name].Networks {
			used[key] = true
		}
	}
	var links []Link
	for _, name := range dataNames {
		networks := project.Services[name].Networks
		for _, key := range slices.Sorted(maps.Keys(networks)) {
			if !used[key] {
				continue
			}
			names := []string{name}
			if network := networks[key]; network != nil {
				names = append(names, network.Aliases...)
			}
			links = append(links, Link{Service: name, Network: releaseName + "_" + key, Names: names})
		}
	}
	return links
}

// loadOptions makes the library read a file without changing its paths or
// reading its env and label files.
func loadOptions(app string) func(*loader.Options) {
	return func(o *loader.Options) {
		o.SetProjectName(app, true)
		o.ResolvePaths = false // they must not become paths on this computer
		o.SkipResolveEnvironment = true
		o.SkipResolveLabels = true
	}
}

// loadProject reads the compose file as Docker does, with the values of
// env_file and label_file filled in.
func loadProject(path, app string, env types.Mapping) (*types.Project, error) {
	folder, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	project, err := loader.LoadWithContext(context.Background(), types.ConfigDetails{
		WorkingDir:  folder,
		ConfigFiles: []types.ConfigFile{{Filename: path}},
		Environment: env,
	}, loadOptions(app))
	if err != nil {
		return nil, err
	}

	// The library looks for relative paths in the current folder, so we add the
	// compose file's folder ourselves.
	for _, service := range project.Services {
		findFiles(folder, service.ContainerSpec)
		for _, hook := range service.PreStart {
			findFiles(folder, hook.ContainerSpec)
		}
	}
	project, err = project.WithServicesEnvironmentResolved(true)
	if err != nil {
		return nil, err
	}
	return project.WithServicesLabelsResolved(true)
}

// findFiles makes the env_file and label_file paths of spec start at folder.
// It changes the service, since the copy of spec shares its lists.
func findFiles(folder string, spec types.ContainerSpec) {
	find := func(path string) string {
		path = paths.ExpandUser(path) // a leading ~
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(folder, path)
	}
	for i := range spec.EnvFiles {
		spec.EnvFiles[i].Path = find(spec.EnvFiles[i].Path)
	}
	for i := range spec.LabelFiles {
		spec.LabelFiles[i] = find(spec.LabelFiles[i])
	}
}

// makeFile writes a compose file for the named services, or nil when there are
// none. A release file lets two releases run side by side.
func makeFile(project *types.Project, name string, services []string, isRelease bool) ([]byte, error) {
	// An empty list would select every service.
	if len(services) == 0 {
		return nil, nil
	}
	// Both of these return a copy, so the changes below stay in this file.
	part, err := project.WithSelectedServices(services, types.IgnoreDependencies)
	if err != nil {
		return nil, err
	}
	part = part.WithoutUnnecessaryResources()
	part.Name = name
	part.Extensions = nil

	for key, service := range part.Services {
		delete(service.Extensions, "x-tandem")
		// A variable that is not set here would take the server's value.
		maps.DeleteFunc(service.Environment, func(_ string, value *string) bool { return value == nil })
		if isRelease {
			// Only one container can have a name or a port.
			service.ContainerName = ""
			service.Ports = nil
		}
		// Traefik joins only this network, and calls the service by a name with
		// the release in it, so names like "web" never mix between releases.
		if isRelease && routed(project.Services[key]) {
			if service.Networks == nil {
				service.Networks = map[string]*types.ServiceNetworkConfig{}
			}
			service.Networks[edgeNetwork] = &types.ServiceNetworkConfig{Aliases: []string{name + "-" + key}}
			if part.Networks == nil {
				part.Networks = types.Networks{}
			}
			// No fixed name, so that each release gets its own.
			part.Networks[edgeNetwork] = types.NetworkConfig{Labels: types.Labels{"tandem.traefik": "true"}}
		}
		part.Services[key] = service
	}
	for key, network := range part.Networks {
		// Without the library's default name, each release gets its own network.
		if network.Name == project.Name+"_"+key {
			network.Name = ""
			part.Networks[key] = network
		}
	}

	out, err := part.MarshalYAML()
	if err != nil {
		return nil, err
	}
	// Docker fills in placeholders again when it reads the new file.
	return []byte(strings.ReplaceAll(string(out), "$", "$$")), nil
}

// These match the two ways the library words an unknown setting.
var (
	notAllowed  = regexp.MustCompile(`^(?:(\S+) )?additional properties '(.+)' not allowed$`)
	falseSchema = regexp.MustCompile(`services\.(\S+)\.([^\s.]+) false schema`)
)

// explain makes a safe error for a file the library could not read. It checks
// the file again without any values, so this message cannot hold a secret.
func explain(path, app string) error {
	_, err := loader.LoadModelWithContext(context.Background(), types.ConfigDetails{
		WorkingDir:  filepath.Dir(path),
		ConfigFiles: []types.ConfigFile{{Filename: path}},
		Environment: types.Mapping{},
	}, loadOptions(app), func(o *loader.Options) {
		o.SkipInterpolation = true
		o.SkipInclude = true // included files bring their own .env values
	})

	message := ""
	if err != nil {
		message = strings.TrimSpace(strings.TrimPrefix(err.Error(), "validating "+path+": "))
	}
	// A $ means the check only stumbled on a placeholder that is not filled in.
	if message == "" || strings.Contains(message, "$") {
		message = fmt.Sprintf(`Docker cannot read this file. Run "docker compose -f %s config --quiet" to see why`, path)
	}
	if match := notAllowed.FindStringSubmatch(message); match != nil {
		// The library lists several unknown settings as 'a', 'b', in any order.
		names := strings.Split(match[2], "', '")
		slices.Sort(names)
		message = fmt.Sprintf(`unknown setting "%s"`, strings.Join(names, `", "`))
		if match[1] != "" { // where they are, when not at the top
			message = match[1] + ": " + message
		}
	}
	message = falseSchema.ReplaceAllString(message, `services.$1: unknown setting "$2"`)
	return fmt.Errorf("problems in %s:\n%w", path, errors.New(message))
}
