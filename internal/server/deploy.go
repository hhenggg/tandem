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
	Previous    int           // what CurrentRelease returned
	Drain       time.Duration // how long the old release gets to finish its requests
	Data        []byte        // the data file, nil when there is none
	ReleaseFile []byte        // nil when there is none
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

// CurrentRelease returns the number of the live release of app, 0 when there is
// none.
func CurrentRelease(address, app string) (int, error) {
	file := quote(appFolder(app) + "/current")
	out, err := Run(address, "if [ -f "+file+" ]; then cat "+file+"; fi")
	if err != nil {
		return 0, err
	}
	text := strings.TrimSpace(out)
	if text == "" {
		return 0, nil
	}
	number, err := strconv.Atoi(text)
	if err != nil || number < 0 {
		return 0, fmt.Errorf("cannot read the live release of %s on %s: %q is not a number", app, address, text)
	}
	return number, nil
}

// Deploy starts a release on the server at address and switches to it. out gets
// the progress lines as they happen.
func Deploy(address string, app App, out io.Writer) error {
	script, err := deployScript(app)
	if err != nil {
		return err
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

// deployFunctions are the shell functions of the deploy script. They use the
// variables app, folder and routes.
//
// PIPE is ignored so that a lost connection cannot stop the script halfway. Only
// say writes to the real stdout, kept as number 3, so that Docker's output never
// mixes with the progress lines.
const deployFunctions = `trap '' PIPE
exec 3>&1 >&2
` + joinFunction + `say() { printf '%s\n' "$1" >&3 || true; }
stop() { printf '%s\n' "$1" >&2; exit 1; }
compose() { docker compose --progress quiet "$@"; }

# link puts the containers of a stateful service on a network.
# Arguments: service, network, then the --alias options.
link() {
	ids=$(compose -f "$folder/data.yaml" ps -q "$1") || return 1
	network=$2
	shift 2
	for id in $ids; do
		join "$@" "$network" "$id" || return 1
	done
}

# remove takes a release away, also one that was only half made. It must never
# delete named volumes, as all releases share them, so "down" has no -v. The one
# of "rm" deletes only unnamed volumes, which no other release can use.
remove() {
	file=$folder/release-$1.yaml
	if ! error=$(compose -f "$file" rm --stop --force -v 2>&1); then
		printf '%s\n' "$error" >&2
		return 1
	fi
	# Docker cannot delete a network that the database or Traefik is still on.
	for network in $(docker network ls -q --filter "label=com.docker.compose.project=$app-$1"); do
		for id in $(docker network inspect -f '{{range $id, $_ := .Containers}}{{$id}} {{end}}' "$network"); do
			docker network disconnect "$network" "$id" || return 1
		done
	done
	compose -f "$file" down --remove-orphans || return 1
	rm -f "$file"
}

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

# healthy waits until a new service answers. Traefik asks, so this also shows
# that Traefik can reach it. Arguments: domain, url, message.
healthy() {
	end=$(($(date +%s) + 120))
	until docker exec tandem-traefik wget -q -T 5 -O /dev/null --header "Host: $1" "$2" 2>/dev/null; do
		if [ "$(date +%s)" -ge "$end" ]; then
			printf '%s\n' "$3" >&2
			fail
		fi
		sleep 1
	done
}

# ready waits until Traefik uses the new route file.
ready() {
	end=$(($(date +%s) + 30))
	until docker exec tandem-traefik wget -q -T 2 -O /dev/null "$1" 2>/dev/null; do
		[ "$(date +%s)" -lt "$end" ] || return 1
		sleep 0.2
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
	switching, err := switchPart(app)
	if err != nil {
		return "", err
	}
	return script + release + switching + cleanupPart(app), nil
}

// startPart checks that this deploy may go on.
func startPart(app App) string {
	var part strings.Builder
	part.WriteString(scriptStart + deployFunctions)
	fmt.Fprintf(&part, "app=%s\nfolder=%s\nroutes=%s\n",
		quote(app.Name), quote(appFolder(app.Name)), quote(baseDir+"/traefik/routes"))
	// The files hold secrets, so only root can read them, from the start. The
	// lock is held until the script ends.
	fmt.Fprintf(&part, `[ "$(docker inspect -f '{{.State.Running}}' tandem-traefik 2>/dev/null)" = true ] || stop 'Traefik is not running, run tandem init first'
install -d -m 700 "$folder"
umask 077
exec 9>"$folder/lock"
flock -n 9 || stop %s
current=0
if [ -f "$folder/current" ]; then current=$(cat "$folder/current"); fi
[ "$current" = %d ] || stop %s
`,
		quote("another deploy of "+app.Name+" is running"),
		app.Previous,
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
	// fail shows why the new release did not start, and takes it away.
	fmt.Fprintf(&part, "fail() {\n\t%s logs --tail 20 --no-color >&2 || true\n\tremove %d || true\n\texit 1\n}\n", compose, app.Release)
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
		url := fmt.Sprintf("http://%s:%d%s", app.container(route.Service), route.Port, route.HealthPath)
		problem := fmt.Sprintf("service %s: no good answer from %s after 2 minutes", route.Service, route.HealthPath)
		fmt.Fprintf(&part, "healthy %s %s %s\n", quote(route.Domain), quote(url), quote(problem))
	}
	return part.String(), nil
}

// switchPart sends the traffic to the new release.
func switchPart(app App) (string, error) {
	var part strings.Builder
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
	stop 'Traefik did not take the new routes'
fi
`, quote("http://127.0.0.1:8080"+readyPath(app)), restoreCurrent, app.Release)
	return part.String(), nil
}

// cleanupPart gives the old release its drain time and removes it.
func cleanupPart(app App) string {
	var part strings.Builder
	// Only a release with routes has open requests to finish.
	if app.Previous > 0 && app.Drain > 0 {
		seconds := (app.Drain + time.Second - 1) / time.Second // rounded up
		fmt.Fprintf(&part, `if [ -f "$folder/routes-before.yml" ]; then
	say 'Giving release %d %s to finish its open requests...'
	sleep %d
fi
`, app.Previous, app.Drain, seconds)
	}
	fmt.Fprintf(&part, `rm -f "$folder/routes-before.yml"
for old in "$folder"/release-*.yaml; do
	number=${old##*/release-}
	number=${number%%.yaml}
	if [ "$number" != %d ]; then
		remove "$number" || say "warning: could not remove release $number, the next deploy tries again"
	fi
done
`, app.Release)
	return part.String()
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
