package server

import (
	_ "embed" // for go:embed
	"fmt"
	"strconv"
	"strings"
	"time"
)

// unitDir holds the units of systemd. Tests change it.
var unitDir = "/etc/systemd/system"

// functionsScript holds the functions of both the deploy script and the watcher.
//
//go:embed functions.sh
var functionsScript string

//go:embed watch.sh
var watcherScript string

// judgeProgram is the awk program that judges the requests of a release.
//
//go:embed judge.awk
var judgeProgram string

// unitName is the systemd unit that runs the watcher of app.
func unitName(app string) string {
	return "tandem-watch-" + app + ".service"
}

// seconds rounds duration up to whole seconds.
func seconds(duration time.Duration) int {
	return int((duration + time.Second - 1) / time.Second)
}

// bake is how long the new release is watched. A first release has nothing to
// go back to, so it is not watched.
func bake(app App) int {
	if app.Previous == 0 {
		return 0
	}
	return seconds(app.Bake)
}

// notifyVariables sets the variables that the shell function notify reads.
func notifyVariables(app App) string {
	return fmt.Sprintf("slack_url=%s\ntelegram_token=%s\ntelegram_chat=%s\n",
		quote(app.Notify.Slack.WebhookURL), quote(app.Notify.Telegram.BotToken), quote(app.Notify.Telegram.ChatID))
}

// watchScript returns the watcher of the new release, with everything it needs
// to know written into it.
func watchScript(app App) string {
	var services []string
	for _, route := range app.Routes {
		services = append(services, route.Service)
	}
	number := func(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }

	var script strings.Builder
	fmt.Fprintf(&script, "app=%s\nrelease=%d\nold=%d\n", quote(app.Name), app.Release, app.Previous)
	fmt.Fprintf(&script, "folder=%s\nroutes=%s\n", quote(appFolder(app.Name)), quote(baseDir+"/traefik/routes"))
	fmt.Fprintf(&script, "unit=%s\nunit_file=%s\n", quote(unitName(app.Name)), quote(unitDir+"/"+unitName(app.Name)))
	fmt.Fprintf(&script, "bake=%d\ndrain=%d\ndrain_text=%s\n", bake(app), seconds(app.Drain), quote(app.Drain.String()))
	fmt.Fprintf(&script, "auto=%t\nfail_rate=%s\ninstant_rate=%s\nlatency=%s\nmax_failed=%d\nmin_requests=%d\n",
		app.Rollback.Auto, number(app.Rollback.FailErrorRate), number(app.Rollback.InstantErrorRate),
		number(app.Rollback.MaxLatencyIncrease), app.Rollback.FailedChecks, app.Rollback.MinRequests)
	fmt.Fprintf(&script, "services=%s\n", quote(strings.Join(services, " ")))
	script.WriteString(notifyVariables(app))
	fmt.Fprintf(&script, "judge=%s\n", quote(judgeProgram))
	script.WriteString(joinFunction + functionsScript + watcherScript)
	return script.String()
}

// unitFile returns the systemd unit of the watcher.
func unitFile(app string) string {
	return `[Unit]
Description=Tandem watches the new release of ` + app + `
After=docker.service
Wants=docker.service
StartLimitIntervalSec=0

[Service]
Type=simple
ExecStart=/bin/sh ` + appFolder(app) + `/watch.sh watch
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`
}

// watchPart records the switch and hands the rest of the work to the watcher.
func watchPart(app App) (string, error) {
	folder := appFolder(app.Name)
	unit, err := writeFile(folder+"/watch.service", "644", []byte(unitFile(app.Name)))
	if err != nil {
		return "", err
	}
	watcher, err := writeFile(folder+"/watch.sh", "600", []byte(watchScript(app)))
	if err != nil {
		return "", err
	}

	var part strings.Builder
	fmt.Fprintf(&part, `put "$folder/last" %d
if [ -f "$folder/routes-before.yml" ]; then
	mv "$folder/routes-before.yml" "$folder/routes-previous.yml"
else
	rm -f "${folder:?}/routes-previous.yml"
fi
record 'release %d live'
rm -f "${folder:?}/rolling-back" "${folder:?}/warned" "${folder:?}/result" "${folder:?}/restart-counts" "${folder:?}/metrics"
: >"$folder/watch.log"
`, app.Release, app.Release)
	part.WriteString(unit + watcher)

	// previous says which release tandem rollback goes back to.
	if app.Previous > 0 {
		fmt.Fprintf(&part, `if [ -f "$folder/release-%d.yaml" ]; then put "$folder/previous" %d; else rm -f "${folder:?}/previous"; fi`+"\n",
			app.Previous, app.Previous)
		// A rollback starts only the services that run now. Finished one-off
		// jobs, such as a migration, must not run again.
		fmt.Fprintf(&part, `docker ps --filter "label=com.docker.compose.project=$app-%d" --format '{{.Label "com.docker.compose.service"}}' | sort -u >"$folder/running-%d"`+"\n",
			app.Previous, app.Previous)
	} else {
		part.WriteString("rm -f \"${folder:?}/previous\"\n")
	}

	name := quote(unitName(app.Name))
	fmt.Fprintf(&part, "put \"$folder/watching\" $(($(date +%%s) + %d))\n", bake(app))
	fmt.Fprintf(&part, `if ! { cp "$folder/watch.service" %s && ctl daemon-reload && ctl enable %s && ctl restart %s; }; then
	rm -f "${folder:?}/watching"
	stop %s
fi
`, quote(unitDir+"/"+unitName(app.Name)), name, name,
		quote(fmt.Sprintf("release %d is live, but its watcher did not start", app.Release)))
	return part.String(), nil
}
