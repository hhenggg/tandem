package server

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// liveRoute is a route of the release that is live now.
type liveRoute struct {
	container string // such as shop-3-web
	domain    string
	url       string
}

// liveRoutes reads the routes from the live route file, which routeFile made.
// The errors never show what is in the file.
func liveRoutes(file []byte) ([]liveRoute, error) {
	var content struct {
		HTTP struct {
			Routers map[string]struct {
				Rule    string
				Service string
			}
			Services map[string]struct {
				LoadBalancer struct {
					Servers []struct{ URL string }
				} `yaml:"loadBalancer"`
			}
		}
	}
	// The error of the YAML package can quote the file, so it is left out.
	if yaml.Unmarshal(file, &content) != nil {
		return nil, errors.New("the live route file on the server is not valid, deploy once without canary to write it again")
	}

	var routes []liveRoute
	for _, router := range content.HTTP.Routers {
		domain, isHost := strings.CutPrefix(router.Rule, "Host(`")
		domain, isWhole := strings.CutSuffix(domain, "`)")
		if !isHost || !isWhole || strings.Contains(domain, "`") {
			continue
		}
		servers := content.HTTP.Services[router.Service].LoadBalancer.Servers
		if len(servers) == 0 || servers[0].URL == "" {
			return nil, errors.New("a route in the live route file on the server has no service address, deploy once without canary to write it again")
		}
		routes = append(routes, liveRoute{container: router.Service, domain: domain, url: servers[0].URL})
	}
	// A map has no order.
	slices.SortFunc(routes, func(a, b liveRoute) int { return strings.Compare(a.domain, b.domain) })
	return routes, nil
}

// canaryReadyPath answers once Traefik uses the route file of this step.
func canaryReadyPath(app App, share int) string {
	return readyPath(app) + "/" + strconv.Itoa(share)
}

// canaryRouteFile returns the route file of one canary step, in which the new
// release gets share percent of the traffic, from 1 to 99.
func canaryRouteFile(app App, live []liveRoute, share int) ([]byte, error) {
	routers := map[string]any{
		app.project(app.Release) + "_ready-" + strconv.Itoa(share): map[string]any{
			"rule":        "Path(`" + canaryReadyPath(app, share) + "`)",
			"entryPoints": []string{"traefik"},
			"service":     "ping@internal",
		},
	}
	services := map[string]any{}
	addRouter := func(name, domain, service string) {
		routers[name] = map[string]any{
			"rule":        hostRule(domain),
			"entryPoints": []string{"websecure"},
			"service":     service,
		}
	}
	addServer := func(name, url string) {
		services[name] = map[string]any{
			"loadBalancer": map[string]any{"servers": []map[string]string{{"url": url}}},
		}
	}

	// The live routes that the new release does not have, by domain.
	old := map[string]liveRoute{}
	for _, route := range live {
		old[route.domain] = route
	}

	for _, route := range app.Routes {
		container := app.container(route.Service)
		addServer(container, fmt.Sprintf("http://%s:%d", container, route.Port))

		before, found := old[route.Domain]
		if !found {
			addRouter(container, route.Domain, container)
			continue
		}
		delete(old, route.Domain)
		addServer(before.container, before.url)

		// The cookie holds a hash of the name that was chosen. This name is new
		// in each step, so visitors of the old release are drawn again. It has
		// the number of the new release, as an earlier canary that failed had the
		// same old one. Traefik still counts the requests under the container.
		wrapper := fmt.Sprintf("%s_old-%d-%s", app.project(app.Release), share, route.Service)
		services[wrapper] = map[string]any{
			"weighted": map[string]any{
				"services": []map[string]any{{"name": before.container, "weight": 1}},
			},
		}

		split := app.project(app.Release) + "_split-" + route.Service
		services[split] = map[string]any{
			"weighted": map[string]any{
				"sticky": map[string]any{
					"cookie": map[string]any{"name": "tandem", "secure": true, "httpOnly": true},
				},
				"services": []map[string]any{
					{"name": container, "weight": share},
					{"name": wrapper, "weight": 100 - share},
				},
			},
		}
		addRouter(container, route.Domain, split)
	}

	// A domain that only the old release has stays on it until 100%.
	for _, route := range old {
		addRouter(route.container, route.domain, route.container)
		addServer(route.container, route.url)
	}
	return yaml.Marshal(map[string]any{"http": map[string]any{"routers": routers, "services": services}})
}
