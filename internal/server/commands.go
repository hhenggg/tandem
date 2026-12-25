package server

import (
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
// number that was ever live, both 0 when there is none.
func LiveRelease(address, app string) (current, last int, err error) {
	out, err := Run(address, appScript(app)+`current=
if [ -f "$folder/current" ]; then current=$(cat "$folder/current"); fi
current=${current:-0}
last=$current
if [ -f "$folder/last" ]; then last=$(cat "$folder/last"); fi
echo "$current $last"
`)
	if err != nil {
		return 0, 0, err
	}
	var numbers []int
	for _, text := range strings.Fields(out) {
		number, err := strconv.Atoi(text)
		if err != nil || number < 0 {
			return 0, 0, fmt.Errorf("cannot read the live release of %s on %s: %q is not a number", app, address, text)
		}
		numbers = append(numbers, number)
	}
	if len(numbers) != 2 {
		return 0, 0, fmt.Errorf("cannot read the live release of %s on %s", app, address)
	}
	// last is written after current, so a broken deploy can leave it behind.
	return numbers[0], max(numbers[0], numbers[1]), nil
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

// Status prints which release of app is live and how its services are.
func Status(address, app string, out io.Writer) error {
	text, err := Run(address, appScript(app)+`[ -f "$folder/current" ] || [ -f "$folder/data.yaml" ] || `+stopWith(notDeployed(app))+`
current=0
if [ -f "$folder/current" ]; then
	current=$(cat "$folder/current")
	echo "release $current"
fi
if [ -f "$folder/watching" ]; then echo "watched $(cat "$folder/watching")"; fi
if [ -f "$folder/rolling-back" ]; then echo rolling; fi
if [ -f "$folder/previous" ]; then echo "kept $(cat "$folder/previous")"; fi
for project in "$app-$current" "$app-data"; do
	ids=$(docker ps -aq --filter "label=com.docker.compose.project=$project")
	[ -z "$ids" ] || docker inspect -f 'service {{index .Config.Labels "com.docker.compose.service"}} {{.State.Status}} {{with index .State "Health"}}{{.Status}}{{end}}' $ids
done
`)
	if err != nil {
		return plain(err, notDeployed(app))
	}

	var release, kept, watched string
	rolling := false
	var services []string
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
		case "service":
			fields := strings.Fields(value) // service, state and maybe health
			if len(fields) < 2 {
				continue
			}
			state := fields[1]
			if len(fields) > 2 {
				state += " (" + fields[2] + ")"
			}
			services = append(services, fields[0]+"\t"+state)
		}
	}

	var report strings.Builder
	if release != "" {
		fmt.Fprintf(&report, "Release %s of %s is live", release, app)
		if until, err := strconv.ParseInt(watched, 10, 64); err == nil {
			if rolling {
				report.WriteString(", and is being rolled back")
			} else {
				fmt.Fprintf(&report, ", and is being watched until %s UTC", time.Unix(until, 0).UTC().Format(time.TimeOnly))
			}
		}
		report.WriteString(".\n")
		if kept != "" {
			fmt.Fprintf(&report, "Release %s is kept for a rollback.\n", kept)
		}
		report.WriteString("\n")
	}
	slices.Sort(services)
	table := tabwriter.NewWriter(&report, 0, 0, 2, ' ', 0)
	// Writing to a strings.Builder cannot fail.
	_, _ = fmt.Fprintln(table, "SERVICE\tSTATE")
	for _, service := range services {
		_, _ = fmt.Fprintln(table, service)
	}
	_ = table.Flush()
	_, err = io.WriteString(out, report.String())
	return err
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
	Follow  bool
	Tail    int
}

// Logs prints the logs of the live release, or of the stateful services.
func Logs(address, app string, options LogOptions, out io.Writer) error {
	file := `"$folder/data.yaml"`
	if !options.Data {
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
	err := stream(address, appScript(app)+"file="+file+"\n[ -f \"$file\" ] || "+
		stopWith(notDeployed(app))+"\n"+command+" 2>&1\n", out)
	return plain(err, notDeployed(app))
}
