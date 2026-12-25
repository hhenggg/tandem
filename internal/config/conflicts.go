package config

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
)

// checkConflicts lists what cannot work after the split. stateful has the names
// of the data file's services, and file is the compose file as written.
func checkConflicts(project *types.Project, stateful map[string]bool, file []byte) []error {
	var problems []error
	report := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf(format, args...))
	}
	releaseNetworks := map[string]bool{}
	if _, found := project.Networks[edgeNetwork]; found {
		report("network %s: the name is used by Tandem, choose another one", edgeNetwork)
	}

	// Sorted, because Go's map order is random.
	for _, name := range slices.Sorted(maps.Keys(project.Services)) {
		service := project.Services[name]
		for _, volume := range service.Volumes {
			if volume.Type == types.VolumeTypeBind && !strings.HasPrefix(volume.Source, "/") {
				report("service %s: %s", name, notOnServer(volume.Source, file))
			}
		}

		if routed(service) {
			if stateful[name] {
				report("service %s: a stateful service cannot have a route yet", name)
			}
			if service.NetworkMode != "" {
				report("service %s: a route cannot be used with network_mode", name)
			}
		}

		reported := map[string]bool{}
		use := func(setting, other string) {
			if _, found := project.Services[other]; found && stateful[other] != stateful[name] {
				report("service %s: %s cannot use service %s, because Tandem puts it in another file", name, setting, other)
				reported[other] = true
			}
		}
		for _, link := range service.Links {
			other, _, _ := strings.Cut(link, ":") // the rest is an alias
			use("links", other)
		}
		for _, from := range service.VolumesFrom {
			if !strings.HasPrefix(from, types.ContainerPrefix) {
				other, _, _ := strings.Cut(from, ":") // the rest is ro or rw
				use("volumes_from", other)
			}
		}
		for _, shared := range []struct{ setting, value string }{
			{"network_mode", service.NetworkMode},
			{"pid", service.Pid},
			{"ipc", service.Ipc},
			{"uts", service.Uts},
			{"cgroup", service.Cgroup},
		} {
			if other, found := strings.CutPrefix(shared.value, types.ServicePrefix); found {
				use(shared.setting, other)
			}
		}

		if stateful[name] {
			// The library adds a depends_on for each of the settings above.
			for _, other := range slices.Sorted(maps.Keys(service.DependsOn)) {
				if !reported[other] {
					use("depends_on", other)
				}
			}
			continue
		}
		// A release service may depend on a stateful one. It is already running.
		if service.NetworkMode == "host" {
			report("service %s: network_mode host is not supported, because two releases would use the same ports", name)
		}
		for network := range service.Networks {
			releaseNetworks[network] = true
		}
	}

	for _, key := range slices.Sorted(maps.Keys(releaseNetworks)) {
		network := project.Networks[key]
		// The library names a network <app>_<key> when the file does not.
		if bool(network.External) || network.Name != project.Name+"_"+key {
			report("network %s: a release service cannot use a network with a fixed name, because two releases would share it", key)
		}
		if len(network.Ipam.Config) > 0 {
			report("network %s: a release service cannot use a network with fixed addresses, because two releases would clash", key)
		}
	}

	checkObject := func(kind, key string, object types.FileObjectConfig) {
		if object.File != "" && !strings.HasPrefix(object.File, "/") {
			report("%s %s: %s", kind, key, notOnServer(object.File, file))
		}
		if object.Environment != "" {
			report("%s %s: environment is not supported, because Docker would look for the value on the server; use the service's environment instead", kind, key)
		}
	}
	used := project.WithoutUnnecessaryResources()
	for _, key := range slices.Sorted(maps.Keys(used.Secrets)) {
		checkObject("secret", key, types.FileObjectConfig(used.Secrets[key]))
	}
	for _, key := range slices.Sorted(maps.Keys(used.Configs)) {
		checkObject("config", key, types.FileObjectConfig(used.Configs[key]))
	}
	return problems
}

// notOnServer describes a path that only works on this computer.
func notOnServer(path string, file []byte) string {
	// A path from a placeholder may be a secret, so only a written one is shown.
	if !bytes.Contains(file, []byte(path)) {
		path = "a path"
	}
	return path + " is not on the server, and Tandem cannot copy files yet; use a full path such as /srv/data"
}
