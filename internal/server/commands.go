package server

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// appScript starts a script about an app that is on the server already.
func appScript(app string) string {
	return fmt.Sprintf("%sapp=%s\nfolder=%s\n", scriptStart, quote(app), quote(appFolder(app)))
}

// stopWith is the shell command that ends a script with message.
func stopWith(message string) string {
	return "{ printf '%s\\n' " + quote(message) + " >&2; exit 1; }"
}

// plain returns message alone when the script on the server ended with it.
func plain(err error, message string) error {
	if err != nil && strings.HasSuffix(err.Error(), "\n"+message) {
		return errors.New(message)
	}
	return err
}

func notDeployed(app string) string {
	return app + " is not deployed on this server"
}

// LiveRelease returns the number of the live release of app and the highest
// number that was ever live, both 0 when there is none. routes is the live
// Traefik route file of app, nil when there is none. While a release is still
// being watched, no other deploy can start, and that is an error.
func LiveRelease(address, app string) (current, last int, routes []byte, err error) {
	out, err := Run(address, appScript(app)+`current=
if [ -f "$folder/current" ]; then current=$(cat "$folder/current"); fi
current=${current:-0}
last=$current
if [ -f "$folder/last" ]; then last=$(cat "$folder/last"); fi
# During a canary the route file has both releases, so stop before it is read.
[ ! -f "$folder/watching" ] || { echo "release $last of $app is still being watched, wait for it or run tandem rollback" >&2; exit 1; }
echo "$current $last"
routes=`+quote(baseDir+"/traefik/routes/"+app+".yml")+`
if [ -f "$routes" ]; then cat "$routes"; fi
`)
	if err != nil {
		return 0, 0, nil, err
	}
	// The first line has the numbers, the rest is the route file.
	first, file, _ := strings.Cut(out, "\n")
	if file != "" {
		routes = []byte(file)
	}
	var numbers []int
	for _, text := range strings.Fields(first) {
		number, err := strconv.Atoi(text)
		if err != nil || number < 0 {
			return 0, 0, nil, fmt.Errorf("cannot read the live release of %s on %s: %q is not a number", app, address, text)
		}
		numbers = append(numbers, number)
	}
	if len(numbers) != 2 {
		return 0, 0, nil, fmt.Errorf("cannot read the live release of %s on %s", app, address)
	}
	// last is written after current, so a broken deploy can leave it behind.
	return numbers[0], max(numbers[0], numbers[1]), routes, nil
}

// Follow prints what the watcher of release says until it is done. Stopping it
// changes nothing on the server.
func Follow(address, app string, release int, out io.Writer) error {
	lost := func(err error) error {
		return fmt.Errorf("lost the connection to %s, the server goes on by itself. Run tandem status to see how it ends\n%w", address, err)
	}
	err := stream(address, appScript(app)+`[ -f "$folder/watch.log" ] || exit 0
shown=0
while :; do
	watching=
	[ ! -f "$folder/watching" ] || watching=yes
	total=$(($(wc -l <"$folder/watch.log")))
	if [ "$total" -gt "$shown" ]; then
		sed -n "$((shown + 1)),${total}p" "$folder/watch.log"
		shown=$total
	fi
	[ -n "$watching" ] || break
	sleep 1
done
`, out)
	if err != nil {
		return lost(err)
	}
	result, err := Run(address, appScript(app)+`if [ -f "$folder/result" ]; then cat "$folder/result"; fi`+"\n")
	if err != nil {
		return lost(err)
	}
	result = strings.TrimSpace(result)
	if reason, ok := strings.CutPrefix(result, "rolled back: "); ok {
		return fmt.Errorf("release %d was rolled back: %s", release, reason)
	}
	if reason, ok := strings.CutPrefix(result, "failed: "); ok {
		return fmt.Errorf("release %d is still live: %s", release, reason)
	}
	return nil
}

// Rollback goes back to the release before the live one.
func Rollback(address, app string, out io.Writer) error {
	none := "there is no earlier release of " + app + " to go back to"
	err := stream(address, appScript(app)+`[ -f "$folder/watch.sh" ] || `+stopWith(none)+`
sh "$folder/watch.sh" rollback
`, out)
	return plain(err, none)
}

// findNewRelease sets current to the live release, and new to the release that
// is on its way to replace it in canary steps, or to nothing.
const findNewRelease = `current=0
if [ -f "$folder/current" ]; then current=$(cat "$folder/current"); fi
new=
if [ -f "$folder/canary" ]; then
	new=$(cut -d ' ' -f 1 "$folder/canary")
elif [ -f "$folder/watching" ] && [ ! -f "$folder/rolling-back" ] && [ -f "$folder/last" ] &&
	[ "$(cat "$folder/last")" -gt "$current" ]; then
	# The watcher has not started the first step yet.
	new=$(cat "$folder/last")
fi
if [ "$new" = "$current" ]; then new=; fi
`

// Status prints which release of app is live and how its services are.
func Status(address, app string, out io.Writer) error {
	text, err := Run(address, appScript(app)+`[ -f "$folder/current" ] || [ -f "$folder/data.yaml" ] || `+stopWith(notDeployed(app))+`
`+findNewRelease+`if [ -f "$folder/current" ]; then echo "release $current"; fi
if [ -n "$new" ]; then
	if [ -f "$folder/canary" ]; then echo "canary $(cat "$folder/canary")"; else echo "starting $new"; fi
fi
if [ -f "$folder/watching" ]; then echo "watched $(cat "$folder/watching")"; fi
if [ -f "$folder/rolling-back" ]; then echo rolling; fi
if [ -f "$folder/previous" ]; then echo "kept $(cat "$folder/previous")"; fi
for project in "$app-$current" ${new:+"$app-$new"} "$app-data"; do
	# With two releases, say whose services follow.
	[ -z "$new" ] || echo "of ${project#"$app-"}"
	ids=$(docker ps -aq --filter "label=com.docker.compose.project=$project")
	[ -z "$ids" ] || docker inspect -f 'service {{index .Config.Labels "com.docker.compose.service"}} {{.State.Status}} {{with index .State "Health"}}{{.Status}}{{end}}' $ids
done
`)
	if err != nil {
		return plain(err, notDeployed(app))
	}

	var release, kept, watched, of, starting string
	var canary []string // the new release, its share and maybe the next share
	rolling := false
	// group counts the releases that came before, so that the services of one
	// release stay together.
	type row struct {
		group int
		line  string
	}
	group := 0
	var services []row
	for line := range strings.Lines(text) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch name {
		case "release":
			release = value
		case "kept":
			kept = value
		case "watched":
			watched = value
		case "rolling":
			rolling = true
		case "canary":
			canary = strings.Fields(value)
		case "starting":
			starting = value
		case "of":
			of = value
			group++
		case "service":
			fields := strings.Fields(value) // service, state and maybe health
			if len(fields) < 2 {
				continue
			}
			state := fields[1]
			if len(fields) > 2 {
				state += " (" + fields[2] + ")"
			}
			service := fields[0] + "\t" + state
			if of != "" {
				service = of + "\t" + service
			}
			services = append(services, row{group, service})
		}
	}

	// until is when the watcher is done with this release or canary step.
	until := ""
	if seconds, err := strconv.ParseInt(watched, 10, 64); err == nil {
		until = time.Unix(seconds, 0).UTC().Format(time.TimeOnly) + " UTC"
	}

	var report strings.Builder
	if release != "" {
		fmt.Fprintf(&report, "Release %s of %s is live", release, app)
		switch {
		case starting != "":
			fmt.Fprintf(&report, ".\nRelease %s is starting, it gets no traffic yet.\n", starting)
		case len(canary) >= 2:
			report.WriteString(".\n" + canaryLine(canary, until, rolling) + "\n")
		default:
			if until != "" && rolling {
				report.WriteString(", and is being rolled back")
			} else if until != "" {
				report.WriteString(", and is being watched until " + until)
			}
			report.WriteString(".\n")
			if kept != "" {
				fmt.Fprintf(&report, "Release %s is kept for a rollback.\n", kept)
			}
		}
		report.WriteString("\n")
	}
	slices.SortFunc(services, func(a, b row) int {
		return cmp.Or(cmp.Compare(a.group, b.group), strings.Compare(a.line, b.line))
	})
	table := tabwriter.NewWriter(&report, 0, 0, 2, ' ', 0)
	// Writing to a strings.Builder cannot fail.
	if of != "" {
		_, _ = fmt.Fprint(table, "RELEASE\t")
	}
	_, _ = fmt.Fprintln(table, "SERVICE\tSTATE")
	for _, service := range services {
		_, _ = fmt.Fprintln(table, service.line)
	}
	_ = table.Flush()
	_, err = io.WriteString(out, report.String())
	return err
}

// canaryLine says how much traffic the new release gets. canary is its number,
// its share and, below 100%, the share of the next step.
func canaryLine(canary []string, until string, rolling bool) string {
	release, share := canary[0], canary[1]
	line := fmt.Sprintf("Release %s gets %s%% of the traffic", release, share)
	if share == "100" {
		line = fmt.Sprintf("Release %s is getting all the traffic", release)
	}
	switch {
	case rolling:
		return line + ", and is being rolled back."
	case share == "100" || len(canary) < 3:
		return line + "."
	case until == "":
		return fmt.Sprintf("%s, then %s%%.", line, canary[2])
	default:
		return fmt.Sprintf("%s until %s, then %s%%.", line, until, canary[2])
	}
}

// History prints the last 20 releases and rollbacks of app, newest first.
func History(address, app string, out io.Writer) error {
	text, err := Run(address, appScript(app)+`[ -d "$folder" ] || `+stopWith(notDeployed(app))+`
if [ -f "$folder/history" ]; then tail -n 20 "$folder/history"; fi
`)
	if err != nil {
		return plain(err, notDeployed(app))
	}
	lines := slices.Collect(strings.Lines(text))
	slices.Reverse(lines)
	for _, line := range lines {
		if _, err := io.WriteString(out, strings.Replace(line, "\t", "  ", 1)); err != nil {
			return err
		}
	}
	return nil
}

// LogOptions says which logs Logs shows.
type LogOptions struct {
	Service string // "" means every service
	Data    bool   // whether to look at the stateful services
	Canary  bool   // whether to look at the new release of a canary
	Follow  bool
	Tail    int
}

// Logs prints the logs of the live release, of the new release of a canary, or
// of the stateful services.
func Logs(address, app string, options LogOptions, out io.Writer) error {
	file := `"$folder/data.yaml"`
	find := ""
	none := "there is no canary release of " + app + " right now"
	missing := notDeployed(app) // said when the file is not there
	switch {
	case options.Canary:
		file = `"$folder/release-$new.yaml"`
		missing = none
		find = `[ -f "$folder/current" ] || ` + stopWith(notDeployed(app)) + "\n" +
			findNewRelease + `[ -n "$new" ] || ` + stopWith(none) + "\n"
	case !options.Data:
		file = `"$folder/release-$(cat "$folder/current" 2>/dev/null).yaml"`
	}
	command := fmt.Sprintf(`docker compose -f "$file" logs --no-color --tail %d`, options.Tail)
	if options.Follow {
		command += " --follow"
	}
	if options.Service != "" {
		command += " " + quote(options.Service)
	}
	// What a service wrote to stderr belongs to out too.
	err := stream(address, appScript(app)+find+"file="+file+"\n[ -f \"$file\" ] || "+
		stopWith(missing)+"\n"+command+" 2>&1\n", out)
	return plain(plain(err, none), notDeployed(app))
}
