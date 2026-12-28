package server

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hhenggg/tandem/internal/config"
	"go.yaml.in/yaml/v3"
)

// baseDir holds Tandem's files on the server. Tests change it.
var baseDir = "/var/lib/tandem"

// App is one release of an app.
type App struct {
	Name        string
	Release     int           // the new number
	Previous    int           // the live release, 0 when there is none
	Drain       time.Duration // how long the old release gets to finish its requests
	Data        []byte        // the data file, nil when there is none
	ReleaseFile []byte        // nil when there is none
	Links       []config.Link
	Routes      []Route
	Bake        time.Duration // how long the new release is watched
	Rollback    config.Rollback
	Notify      config.Notify
	Canary      []int  // share of traffic in percent at each step before 100, such as 10, 50
	LiveRoutes  []byte // Tandem's live Traefik route file, nil when there is none
}

// HasCanary reports whether the new release gets the traffic in steps. Without
// a domain that both releases have, there is nothing to split.
func (app App) HasCanary() bool {
	if app.ReleaseFile == nil || len(app.Canary) == 0 || app.Previous == 0 {
		return false
	}
	// deployScript reports the error.
	live, err := liveRoutes(app.LiveRoutes)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(app.Routes, func(route Route) bool {
		return slices.ContainsFunc(live, func(old liveRoute) bool { return old.domain == route.Domain })
	})
}

// Route is a service that people reach through Traefik.
type Route struct {
	Service    string
	Domain     string
	Port       int
	HealthPath string // "" when only Docker's healthcheck is used
}

// project is the Docker project name of a release.
func (app App) project(release int) string {
	return app.Name + "-" + strconv.Itoa(release)
}

// container is the name Traefik calls a service of the new release by.
func (app App) container(service string) string {
	return app.project(app.Release) + "-" + service
}

func appFolder(app string) string {
	return baseDir + "/apps/" + app
}

// Deploy starts a release on the server at address and switches to it. out gets
// the progress lines as they happen. It returns once the release is live and the
// watcher runs, which Follow then follows.
func Deploy(address string, app App, out io.Writer) error {
	script, err := deployScript(app)
	if err != nil {
		return err
	}
	if len(app.Canary) > 0 && app.Previous > 0 && !app.HasCanary() {
		if _, err := fmt.Fprintln(out, "No canary: the live release has none of these domains, so all traffic switches at once."); err != nil {
			return err
		}
	}
	return stream(address, script, out)
}

// endOfFile ends a file written in the script.
const endOfFile = "TANDEM_END_OF_FILE"

// joinFunction defines join, which is "docker network connect" that is fine
// with a container that is on the network already.
const joinFunction = `join() {
	if ! error=$(docker network connect "$@" 2>&1); then
		case $error in
		*"already exists in network"*) ;;
		*) printf '%s\n' "$error" >&2; return 1 ;;
		esac
	fi
}
`

// deployFunctions begins the deploy script, which uses the variables app, folder
// and routes. log is for the watcher only.
//
// PIPE is ignored so that a lost connection cannot stop the script halfway. Only
// say writes to the real stdout, kept as number 3, so that Docker's output never
// mixes with the progress lines.
var deployFunctions = `trap '' PIPE
exec 3>&1 >&2
log=
` + joinFunction + functionsScript + `
# claim notes a domain that the routes of another app use already.
# Arguments: domain, rule.
claim() {
	for file in "$routes"/*.yml; do
		if [ "$file" != "$routes/$app.yml" ] && grep -qF "$2" "$file" 2>/dev/null; then
			other=${file##*/}
			printf '%s\n' "route $1 is already used by app ${other%.yml}" >&2
			taken=yes
		fi
	done
}
`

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
	return fmt.Sprintf("rm -f %s\ncat >%s <<'%s'\n%s\n%s\nchmod %s %s\nmv %s %s\n",
		temporary, temporary, endOfFile, text, endOfFile, mode, temporary, temporary, quote(path)), nil
}

// deployScript returns the script that starts a release and switches to it.
func deployScript(app App) (string, error) {
	for _, route := range app.Routes {
		// The health file has one service per line, with a tab between the parts.
		if strings.ContainsAny(route.Domain+route.HealthPath, "\t\r\n") {
			return "", fmt.Errorf("the route of service %s cannot have a tab or a line break", route.Service)
		}
	}
	// A route file that cannot be read must not turn a canary into a switch of
	// all the traffic at once.
	if len(app.Canary) > 0 && app.Previous > 0 {
		if _, err := liveRoutes(app.LiveRoutes); err != nil {
			return "", err
		}
	}
	data, err := dataPart(app)
	if err != nil {
		return "", err
	}
	script := startPart(app) + data
	// With only stateful services, the releases and routes are left alone.
	if app.ReleaseFile == nil {
		return script, nil
	}
	release, err := releasePart(app)
	if err != nil {
		return "", err
	}
	// With a canary the watcher makes every change to the traffic.
	var switching string
	if app.HasCanary() {
		switching, err = canaryPart(app)
	} else {
		switching, err = switchPart(app)
	}
	if err != nil {
		return "", err
	}
	watch, err := watchPart(app)
	if err != nil {
		return "", err
	}
	return script + release + switching + watch, nil
}

// startPart checks that this deploy may go on.
func startPart(app App) string {
	var part strings.Builder
	part.WriteString(scriptStart + deployFunctions)
	fmt.Fprintf(&part, "app=%s\nfolder=%s\nroutes=%s\n",
		quote(app.Name), quote(appFolder(app.Name)), quote(baseDir+"/traefik/routes"))
	part.WriteString(notifyVariables(app))
	// The files hold secrets, so only root can read them, from the start. The
	// lock is held until the script ends.
	part.WriteString(`[ "$(docker inspect -f '{{.State.Running}}' tandem-traefik 2>/dev/null)" = true ] || stop 'Traefik is not running, run tandem init first'
`)
	if app.ReleaseFile != nil {
		part.WriteString(`command -v systemctl >/dev/null || stop 'the server needs systemd'
docker exec tandem-traefik wget -q -T 5 -O /dev/null http://127.0.0.1:8080/metrics 2>/dev/null || stop 'Traefik has old settings, run tandem init first'
`)
	}
	fmt.Fprintf(&part, `install -d -m 700 "$folder"
umask 077
exec 9>"$folder/lock"
flock -n 9 || stop %s
current=0
if [ -f "$folder/current" ]; then current=$(cat "$folder/current"); fi
last=$current
if [ -f "$folder/last" ]; then last=$(cat "$folder/last"); fi
# last and not current, as during a canary the old release is still current.
[ ! -f "$folder/watching" ] || stop "release $last of $app is still being watched, wait for it or run tandem rollback"
[ "$current" = %d ] && [ "$last" -lt %d ] || stop %s
`,
		quote("another deploy of "+app.Name+" is running"),
		app.Previous, app.Release,
		quote("another deploy of "+app.Name+" finished in the meantime, run tandem deploy again"))

	if len(app.Routes) > 0 {
		part.WriteString("taken=\n")
		for _, route := range app.Routes {
			fmt.Fprintf(&part, "claim %s %s\n", quote(route.Domain), quote(hostRule(route.Domain)))
		}
		part.WriteString("[ -z \"$taken\" ] || exit 1\n")
	}
	return part.String()
}

// linkCommand puts a stateful service on a network.
func linkCommand(link config.Link, network string) string {
	command := "link " + quote(link.Service) + " " + quote(network)
	for _, name := range link.Names {
		command += " --alias " + quote(name)
	}
	return command
}

// dataPart starts the stateful services.
func dataPart(app App) (string, error) {
	if app.Data == nil {
		return "", nil
	}
	path := appFolder(app.Name) + "/data.yaml"
	part, err := writeFile(path, "600", app.Data)
	if err != nil {
		return "", err
	}
	part += "compose -f " + quote(path) + " up -d --wait --wait-timeout 120\n"

	// A database that was made again has lost the networks of the live release.
	if app.Previous > 0 {
		for _, link := range app.Links {
			network := app.project(app.Previous) + "_" + link.Network
			part += "if docker network inspect " + quote(network) + " >/dev/null 2>&1; then\n" +
				linkCommand(link, network) + "\nfi\n"
		}
	}
	return part, nil
}

// releasePart starts the new release next to the old one.
func releasePart(app App) (string, error) {
	path := appFolder(app.Name) + "/release-" + strconv.Itoa(app.Release) + ".yaml"
	write, err := writeFile(path, "600", app.ReleaseFile)
	if err != nil {
		return "", err
	}
	compose := "compose -f " + quote(path)

	var part strings.Builder
	// A file with the new number is left from a deploy that broke off.
	fmt.Fprintf(&part, "if [ -f %s ]; then remove %d; fi\n", quote(path), app.Release)
	fmt.Fprintf(&part, "say 'Starting release %d. This can take a few minutes...'\n", app.Release)
	part.WriteString(write)
	// A rollback to this release needs its health checks and links, also after
	// the compose file of the user has changed.
	var health, links strings.Builder
	for _, route := range app.Routes {
		if route.HealthPath != "" {
			fmt.Fprintf(&health, "%s\t%s\n", healthURL(app, route), route.Domain)
		}
	}
	for _, link := range app.Links {
		links.WriteString(linkCommand(link, app.project(app.Release)+"_"+link.Network) + " || return 1\n")
	}
	for _, file := range []struct{ name, content string }{{"health", health.String()}, {"links", links.String()}} {
		write, err := writeFile(appFolder(app.Name)+"/"+file.name+"-"+strconv.Itoa(app.Release), "600", []byte(file.content))
		if err != nil {
			return "", err
		}
		part.WriteString(write)
	}
	// fail shows why the new release did not start, and takes it away.
	fmt.Fprintf(&part, "fail() {\n\t%s logs --tail 20 --no-color >&2 || true\n\tremove %d || true\n\tnotify %s\n\texit 1\n}\n",
		compose, app.Release, quote(didNotStart(app)))
	// create makes the networks and containers without starting them, so that
	// the app can reach its database as soon as it starts.
	part.WriteString(compose + " create --pull always --remove-orphans || fail\n")
	for _, link := range app.Links {
		part.WriteString(linkCommand(link, app.project(app.Release)+"_"+link.Network) + " || fail\n")
	}
	if len(app.Routes) > 0 {
		fmt.Fprintf(&part, "join %s tandem-traefik || fail\n", quote(app.project(app.Release)+"_tandem-edge"))
	}
	part.WriteString(compose + " up -d --wait --wait-timeout 120 || fail\n")

	for _, route := range app.Routes {
		if route.HealthPath == "" {
			continue
		}
		problem := fmt.Sprintf("service %s: no good answer from %s after 2 minutes", route.Service, route.HealthPath)
		fmt.Fprintf(&part, "healthy %s %s %s || fail\n", quote(route.Domain), quote(healthURL(app, route)), quote(problem))
	}
	return part.String(), nil
}

// healthURL is where the health_path of a new service is asked.
func healthURL(app App, route Route) string {
	return fmt.Sprintf("http://%s:%d%s", app.container(route.Service), route.Port, route.HealthPath)
}

// didNotStart is the message about a release that never got the traffic.
func didNotStart(app App) string {
	message := fmt.Sprintf("%s: release %d did not start", app.Name, app.Release)
	if app.Previous > 0 {
		message += fmt.Sprintf(", release %d keeps serving", app.Previous)
	}
	return message
}

// switchPart sends the traffic to the new release.
func switchPart(app App) (string, error) {
	var part strings.Builder
	// The speed of the old release, to compare the new one with. Without it, the
	// speed is not judged.
	part.WriteString("docker exec tandem-traefik wget -q -T 5 -O - http://127.0.0.1:8080/metrics >\"$folder/baseline\" || : >\"$folder/baseline\"\n")
	fmt.Fprintf(&part, "say 'Switching traffic to release %d...'\n", app.Release)
	// current is written before the routes: if the script dies between the two,
	// the next deploy must not take the live release for a leftover.
	fmt.Fprintf(&part, `echo %d >"$folder/current.tmp"
mv "$folder/current.tmp" "$folder/current"
rm -f "$folder/routes-before.yml"
if [ -f "$routes/$app.yml" ]; then cp "$routes/$app.yml" "$folder/routes-before.yml"; fi
`, app.Release)

	if len(app.Routes) == 0 {
		part.WriteString("rm -f \"$routes/$app.yml\"\n")
		return part.String(), nil
	}
	routes, err := routeFile(app)
	if err != nil {
		return "", err
	}
	write, err := writeFile(baseDir+"/traefik/routes/"+app.Name+".yml", "644", routes)
	if err != nil {
		return "", err
	}
	part.WriteString(write)

	// The routes go back before current does, for the same reason as above.
	restoreCurrent := `rm -f "$folder/current"`
	if app.Previous > 0 {
		restoreCurrent = fmt.Sprintf(`echo %d >"$folder/current"`, app.Previous)
	}
	fmt.Fprintf(&part, `if ! ready %s; then
	if [ -f "$folder/routes-before.yml" ]; then
		cp "$folder/routes-before.yml" "$routes/$app.yml.tmp"
		chmod 644 "$routes/$app.yml.tmp"
		mv "$routes/$app.yml.tmp" "$routes/$app.yml"
	else
		rm -f "$routes/$app.yml"
	fi
	%s
	remove %d || true
	notify %s
	stop 'Traefik did not take the new routes'
fi
`, quote("http://127.0.0.1:8080"+readyPath(app)), restoreCurrent, app.Release, quote(didNotStart(app)))
	return part.String(), nil
}

// canaryPart writes the route file of each step, which the watcher puts in place
// one after another.
func canaryPart(app App) (string, error) {
	live, err := liveRoutes(app.LiveRoutes)
	if err != nil {
		return "", err
	}
	var part strings.Builder
	add := func(share int, routes []byte, err error) error {
		if err != nil {
			return err
		}
		write, err := writeFile(appFolder(app.Name)+"/step-"+strconv.Itoa(share)+".yml", "600", routes)
		part.WriteString(write)
		return err
	}
	for _, share := range app.Canary {
		routes, err := canaryRouteFile(app, live, share)
		if err := add(share, routes, err); err != nil {
			return "", err
		}
	}
	routes, err := routeFile(app)
	if err := add(100, routes, err); err != nil {
		return "", err
	}
	return part.String(), nil
}

// hostRule is the rule that Traefik matches a domain with.
func hostRule(domain string) string {
	return "Host(`" + domain + "`)"
}

// readyPath answers once Traefik uses the route file of the new release.
func readyPath(app App) string {
	return "/release/" + app.project(app.Release)
}

// routeFile returns the file that tells Traefik where to send each domain.
func routeFile(app App) ([]byte, error) {
	// The _ keeps this name apart from the name of every service. The entry
	// point traefik is port 8080, which is not open to the outside.
	routers := map[string]any{
		app.project(app.Release) + "_ready": map[string]any{
			"rule":        "Path(`" + readyPath(app) + "`)",
			"entryPoints": []string{"traefik"},
			"service":     "ping@internal",
		},
	}
	services := map[string]any{}
	for _, route := range app.Routes {
		container := app.container(route.Service)
		routers[container] = map[string]any{
			"rule":        hostRule(route.Domain),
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
