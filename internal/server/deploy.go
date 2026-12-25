package server

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hhenggg/tandem/internal/config"
	"go.yaml.in/yaml/v3"
)

// App is one release of an app.
type App struct {
	Name        string
	Release     string
	Data        []byte // the data file, nil when there is none
	ReleaseFile []byte // nil when there is none
	Links       []config.Link
	Routes      []Route
}

// Route is a service that people reach through Traefik.
type Route struct {
	Service    string
	Domain     string
	Port       int
	HealthPath string // "" when only Docker's healthcheck is used
}

// container is the name Traefik calls a service of this release by.
func (app App) container(service string) string {
	return app.Name + "-" + app.Release + "-" + service
}

// endOfFile ends a file written in the script.
const endOfFile = "TANDEM_END_OF_FILE"

// joinFunction defines join, which is "docker network connect" that is fine
// with a container that is on the network already.
const joinFunction = `join() {
	if ! error=$(run docker network connect "$@" 2>&1); then
		case $error in
		*"already exists in network"*) ;;
		*) printf '%s\n' "$error" >&2; return 1 ;;
		esac
	fi
}
`

// Deploy starts a release on the server at address.
func Deploy(address string, app App) error {
	script, err := deployScript(app)
	if err != nil {
		return err
	}
	_, err = Run(address, script)
	return err
}

// quote makes text one word for sh, whatever it holds.
func quote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// writeFile returns the commands that write content to path. The file appears
// all at once, as it is written under another name first.
func writeFile(path, mode string, content []byte) (string, error) {
	text := strings.TrimSuffix(string(content), "\n")
	if slices.Contains(strings.Split(text, "\n"), endOfFile) {
		return "", fmt.Errorf("the compose file cannot have a line %s", endOfFile)
	}
	temporary := quote(path + ".tmp")
	// The quotes around the end word stop the shell from changing the file.
	return fmt.Sprintf("run rm -f %s\nrun tee %s >/dev/null <<'%s'\n%s\n%s\nrun chmod %s %s\nrun mv %s %s\n",
		temporary, temporary, endOfFile, text, endOfFile, mode, temporary, temporary, quote(path)), nil
}

// deployScript returns the script that starts a release.
func deployScript(app App) (string, error) {
	folder := "/var/lib/tandem/apps/" + app.Name
	dataPath := folder + "/data.yaml"
	releasePath := folder + "/release-" + app.Release + ".yaml"
	routePath := "/var/lib/tandem/traefik/routes/" + app.Name + ".yml"
	dataCompose := "run docker compose --progress quiet -f " + quote(dataPath)
	releaseCompose := "run docker compose --progress quiet -f " + quote(releasePath)

	var script strings.Builder
	script.WriteString(scriptStart + joinFunction)
	script.WriteString(`if [ "$(run docker inspect -f '{{.State.Running}}' tandem-traefik 2>/dev/null)" != true ]; then
	echo "Traefik is not running, run tandem init first" >&2
	exit 1
fi
`)
	// The files hold secrets, so only root can read them, from the start.
	fmt.Fprintf(&script, "run install -d -m 700 %s\numask 077\n", quote(folder))

	for _, file := range []struct {
		path    string
		content []byte
	}{{dataPath, app.Data}, {releasePath, app.ReleaseFile}} {
		if file.content == nil {
			continue
		}
		commands, err := writeFile(file.path, "600", file.content)
		if err != nil {
			return "", err
		}
		script.WriteString(commands)
	}

	if app.Data != nil {
		script.WriteString(dataCompose + " up -d --wait --wait-timeout 120\n")
	}

	// fail shows why the release did not start, and stops before the route is
	// written.
	if app.ReleaseFile != nil {
		fmt.Fprintf(&script, "fail() {\n\t%s logs --tail 20 --no-color >&2\n\texit 1\n}\n", releaseCompose)
		// create makes the networks and containers without starting them, so
		// that the app can reach its database as soon as it starts.
		script.WriteString(releaseCompose + " create --pull always --remove-orphans || fail\n")
		for _, link := range app.Links {
			var aliases strings.Builder
			for _, name := range link.Names {
				aliases.WriteString(" --alias " + quote(name))
			}
			fmt.Fprintf(&script, "ids=$(%s ps -q %s) || fail\nfor id in $ids; do\n\tjoin%s %s \"$id\" || fail\ndone\n",
				dataCompose, quote(link.Service), aliases.String(), quote(link.Network))
		}
		if len(app.Routes) > 0 {
			edge := app.Name + "-" + app.Release + "_tandem-edge"
			fmt.Fprintf(&script, "join %s tandem-traefik || fail\n", quote(edge))
		}
		script.WriteString(releaseCompose + " up -d --wait --wait-timeout 120 || fail\n")
	}

	for _, route := range app.Routes {
		if route.HealthPath == "" {
			continue
		}
		url := fmt.Sprintf("http://%s:%d%s", app.container(route.Service), route.Port, route.HealthPath)
		problem := fmt.Sprintf("service %s: no good answer from %s after 2 minutes", route.Service, route.HealthPath)
		// Traefik asks, so this also shows that Traefik can reach the service.
		fmt.Fprintf(&script, `end=$(($(date +%%s) + 120))
until run docker exec tandem-traefik wget -q -T 5 -O /dev/null --header %s %s 2>/dev/null; do
	if [ "$(date +%%s)" -ge "$end" ]; then
		printf '%%s\n' %s >&2
		fail
	fi
	sleep 1
done
`, quote("Host: "+route.Domain), quote(url), quote(problem))
	}

	if len(app.Routes) == 0 {
		script.WriteString("run rm -f " + quote(routePath) + "\n")
		return script.String(), nil
	}
	routes, err := routeFile(app)
	if err != nil {
		return "", err
	}
	commands, err := writeFile(routePath, "644", routes)
	if err != nil {
		return "", err
	}
	script.WriteString(commands)
	return script.String(), nil
}

// routeFile returns the file that tells Traefik where to send each domain.
func routeFile(app App) ([]byte, error) {
	routers := map[string]any{}
	services := map[string]any{}
	for _, route := range app.Routes {
		container := app.container(route.Service)
		routers[container] = map[string]any{
			"rule":        "Host(`" + route.Domain + "`)",
			"entryPoints": []string{"websecure"},
			"service":     container,
		}
		url := fmt.Sprintf("http://%s:%d", container, route.Port)
		services[container] = map[string]any{
			"loadBalancer": map[string]any{"servers": []map[string]string{{"url": url}}},
		}
	}
	return yaml.Marshal(map[string]any{"http": map[string]any{"routers": routers, "services": services}})
}
