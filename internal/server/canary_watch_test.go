package server

import (
	"bytes"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// testCanary is release 2 of testApp, with a canary of 10% and 50%.
func testCanary(t *testing.T) App {
	t.Helper()
	live := testApp()
	live.Release = 1
	routes, err := routeFile(live)
	if err != nil {
		t.Fatal(err)
	}
	app := testApp()
	app.Canary = []int{10, 50}
	app.LiveRoutes = routes
	return app
}

// shortCanary is testCanary with a bake of 3 checks in each step, to be quick.
func shortCanary(t *testing.T) App {
	t.Helper()
	app := testCanary(t)
	app.Bake = 90 * time.Second
	return app
}

// canaryServer is a fake server on which release 1 serves the live routes.
func canaryServer(t *testing.T, app App) string {
	t.Helper()
	dir := fakeServer(t)
	writeTestFile(t, dir+"/traefik/routes/shop.yml", string(app.LiveRoutes))
	return dir
}

// canaryDeployed is a canary server right after the deploy of app.
func canaryDeployed(t *testing.T, app App) string {
	t.Helper()
	dir := canaryServer(t, app)
	if err := Deploy("my-server", app, io.Discard); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir+"/LOG", "")
	return dir
}

// changeFake changes a fake command of the latest fake server.
func changeFake(t *testing.T, name, from, to string) {
	t.Helper()
	path := strings.Split(os.Getenv("PATH"), ":")[0] + "/" + name
	script := strings.Replace(contents(t, path), from, to, 1)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

// dockerCase makes the fake docker answer in its own way when the arguments
// match.
func dockerCase(t *testing.T, line string) {
	t.Helper()
	changeFake(t, "docker", "case \"$*\" in\n", "case \"$*\" in\n"+line+" ;;\n")
}

// watcherCommand runs watch.sh and notes its process, so that a fake command
// can kill it, as a crash of the server would.
func watcherCommand(dir, what string, env []string) *exec.Cmd {
	cmd := exec.Command("sh", "-c", `echo $$ >"$FAKE_DIR/pid"; exec sh "$0" "$1"`, dir+"/apps/shop/watch.sh", what)
	cmd.Env = append(env, "FAKE_DIR="+dir, "FAKE_LOG="+dir+"/LOG")
	return cmd
}

// stopAtCheck runs the watcher and kills it while it waits for check number n.
func stopAtCheck(t *testing.T, dir string, n int) {
	t.Helper()
	changeFake(t, "sleep", `if [ "$1" = 30 ]; then`,
		`if [ -n "$STOP" ] && [ "$1" = 30 ] && [ "$(cat "$FAKE_DIR/checks" 2>/dev/null || echo 0)" = `+strconv.Itoa(n-1)+` ]; then
	kill -9 "$(cat "$FAKE_DIR/pid")"
	exit 1
fi
if [ "$1" = 30 ]; then`)
	if err := watcherCommand(dir, "watch", append(os.Environ(), "STOP=yes")).Run(); err == nil {
		t.Fatal("the watcher was not stopped")
	}
}

func TestDeployCanary(t *testing.T) {
	app := testCanary(t)
	dir := canaryServer(t, app)

	var out bytes.Buffer
	if err := Deploy("my-server", app, &out); err != nil {
		t.Fatal(err)
	}

	if want := "Starting release 2. This can take a few minutes...\n"; out.String() != want {
		t.Errorf("got output %q, want %q", out.String(), want)
	}
	wantFiles := []string{"current", "data.yaml", "health-2", "history", "last", "links-2", "lock", "previous",
		"release-1.yaml", "release-2.yaml", "routes-previous.yml", "running-1", "step-10.yml", "step-100.yml",
		"step-50.yml", "watch.log", "watch.service", "watch.sh", "watching"}
	if got := fileNames(t, dir+"/apps/shop"); !slices.Equal(got, wantFiles) {
		t.Errorf("got files %q", got)
	}
	checkFiles(t, dir, map[string]string{
		"current": "1\n", "last": "2\n", "previous": "1\n", "watching": "1300\n",
		"routes-previous.yml": string(app.LiveRoutes),
		"history":             "2026-12-25T13:40:14Z\trelease 2 started with 10% of the traffic\n",
	})
	if got := contents(t, dir+"/traefik/routes/shop.yml"); got != string(app.LiveRoutes) {
		t.Errorf("the routes changed: %q", got)
	}
	live, err := liveRoutes(app.LiveRoutes)
	if err != nil {
		t.Fatal(err)
	}
	for _, share := range []int{10, 50} {
		want, err := canaryRouteFile(app, live, share)
		if err != nil {
			t.Fatal(err)
		}
		checkFiles(t, dir, map[string]string{"step-" + strconv.Itoa(share) + ".yml": string(want)})
	}
	want, err := routeFile(app)
	if err != nil {
		t.Fatal(err)
	}
	checkFiles(t, dir, map[string]string{"step-100.yml": string(want)})
	checkOrder(t, contents(t, dir+"/apps/shop/watch.sh"), []string{"steps='10 50 100'\n"}, nil)
	checkOrder(t, contents(t, dir+"/LOG"), []string{"systemctl restart"}, []string{"8080/release", "-O - http"})

	// A deploy meanwhile names the release that is being watched.
	app.Release, app.Previous = 3, 1
	app.LiveRoutes = []byte(contents(t, dir+"/traefik/routes/shop.yml"))
	message := "release 2 of shop is still being watched, wait for it or run tandem rollback"
	if err := Deploy("my-server", app, io.Discard); err == nil || !strings.HasSuffix(err.Error(), message) {
		t.Errorf("got error %v, want %q", err, message)
	}
	// deploy asks for the live release first, and must say the same.
	if _, _, _, err := LiveRelease("my-server", "shop"); err == nil || !strings.HasSuffix(err.Error(), message) {
		t.Errorf("got error %v, want %q", err, message)
	}
}

func TestHasCanary(t *testing.T) {
	tests := []struct {
		name string
		edit func(*App)
		want bool
	}{
		{"canary", func(*App) {}, true},
		{"one domain is new", func(app *App) {
			app.Routes = append(app.Routes, Route{Service: "api", Domain: "api.example.com", Port: 80})
		}, true},
		{"no canary", func(app *App) { app.Canary = nil }, false},
		{"first release", func(app *App) { app.Previous = 0 }, false},
		{"no release file", func(app *App) { app.ReleaseFile = nil }, false},
		{"no live routes", func(app *App) { app.LiveRoutes = nil }, false},
		{"other domain", func(app *App) { app.Routes[0].Domain = "new.example.com" }, false},
		{"broken live routes", func(app *App) { app.LiveRoutes = []byte("http: [") }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := testCanary(t)
			tt.edit(&app)
			if got := app.HasCanary(); got != tt.want {
				t.Errorf("got %t, want %t", got, tt.want)
			}
		})
	}
}

func TestDeployCanaryWithoutSharedDomain(t *testing.T) {
	app := testCanary(t)
	app.Routes[0].Domain = "new.example.com"
	dir := canaryDeployed(t, app)

	checkFiles(t, dir, map[string]string{"current": "2\n", "step-10.yml": ""})
	checkOrder(t, contents(t, dir+"/apps/shop/watch.sh"), []string{"steps=''\n"}, nil)
}

func TestDeployCanaryBrokenLiveRoutes(t *testing.T) {
	app := testCanary(t)
	app.LiveRoutes = []byte("http: [")
	dir := canaryServer(t, app)

	if err := Deploy("my-server", app, io.Discard); err == nil || !strings.Contains(err.Error(), "is not valid") {
		t.Errorf("got error %v", err)
	}
	if got := contents(t, dir+"/LOG"); got != "" {
		t.Errorf("something ran on the server:\n%s", got)
	}
}

func TestDeployCanaryWatcherDoesNotStart(t *testing.T) {
	app := testCanary(t)
	dir := canaryServer(t, app)
	changeFake(t, "systemctl", `>> "$FAKE_LOG"`, `>> "$FAKE_LOG"; [ "$1" != restart ]`)

	want := "the watcher of release 2 did not start, release 1 keeps serving"
	if err := Deploy("my-server", app, io.Discard); err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("got error %v, want %q", err, want)
	}

	checkFiles(t, dir, map[string]string{
		"current": "1\n", "watching": "", "previous": "", "release-2.yaml": "",
		"step-10.yml": "", "step-50.yml": "", "step-100.yml": "",
	})
	if got := contents(t, dir+"/traefik/routes/shop.yml"); got != string(app.LiveRoutes) {
		t.Errorf("the routes changed: %q", got)
	}
	if got := contents(t, dir+"/units/tandem-watch-shop.service"); got != "" {
		t.Errorf("the unit is still there")
	}
	checkOrder(t, contents(t, dir+"/LOG"), []string{"systemctl stop tandem-watch-shop.service", "release-2.yaml rm"},
		[]string{"release-1.yaml rm"})
}

// bothReleases is what Traefik reports after the same requests to each release.
func bothReleases(requests int) string {
	return metrics(1, requests, 0, "0.1") + metrics(2, requests, 0, "0.1")
}

// checkRoutes compares the live route file.
func checkRoutes(t *testing.T, dir, want string) {
	t.Helper()
	if got := contents(t, dir+"/traefik/routes/shop.yml"); got != want {
		t.Errorf("got routes %q, want %q", got, want)
	}
}

func TestWatchGoodCanary(t *testing.T) {
	dir := canaryDeployed(t, shortCanary(t))
	// What is in place each time Traefik is asked whether it took a step.
	for share, path := range map[string]string{"10": "/10", "50": "/50", "100": ""} {
		dockerCase(t, `*release/shop-2`+path+`) cp "$FAKE_DIR/traefik/routes/shop.yml" "$FAKE_DIR/routes-`+share+`"
	cp "$FAKE_DIR/apps/shop/current" "$FAKE_DIR/current-`+share+`"`)
	}
	// Each step has 3 checks, and new requests in its first one.
	writeTestFile(t, dir+"/metrics.1", bothReleases(200))
	writeTestFile(t, dir+"/metrics.4", bothReleases(400))
	writeTestFile(t, dir+"/metrics.7", bothReleases(600))
	step10 := contents(t, dir+"/apps/shop/step-10.yml")
	step50 := contents(t, dir+"/apps/shop/step-50.yml")
	step100 := contents(t, dir+"/apps/shop/step-100.yml")

	runWatcher(t, dir)

	for name, want := range map[string]string{
		"routes-10": step10, "routes-50": step50, "routes-100": step100,
		"current-10": "1\n", "current-50": "1\n", "current-100": "2\n",
	} {
		if got := contents(t, dir+"/"+name); got != want {
			t.Errorf("got %s %q, want %q", name, got, want)
		}
	}
	checkRoutes(t, dir, step100)
	checkFiles(t, dir, map[string]string{
		"watch.log": `Release 2 gets 10% of the traffic.
Release 2 gets 50% of the traffic.
Release 2 gets all the traffic.
Release 2 is good. Release 1 is stopped, tandem rollback brings it back.
`,
		"history": "2026-12-25T13:40:14Z\trelease 2 started with 10% of the traffic\n2026-12-25T13:40:14Z\trelease 2 live\n",
		"result":  "ok\n", "current": "2\n", "previous": "1\n", "watching": "", "canary": "", "start": "", "judged": "",
		"step-10.yml": "", "step-50.yml": "", "step-100.yml": "",
	})
	log := contents(t, dir+"/LOG")
	if got := strings.Count(log, "sleep 30\n"); got != 9 {
		t.Errorf("got %d checks, want 9", got)
	}
	checkOrder(t, log, []string{"release/shop-2/10\n", "release/shop-2/50\n", "release/shop-2\n", "release-1.yaml stop"},
		[]string{"release-1.yaml up", "release-2.yaml rm"})
	curl := contents(t, dir+"/curl")
	if got := strings.Count(curl, `"text=shop: `); got != 1 || !strings.Contains(curl, `"text=shop: release 2 is live"`) {
		t.Errorf("got messages %q", curl)
	}
}

func TestWatchBadCanary(t *testing.T) {
	// unhealthy makes the new release unhealthy from the step on.
	unhealthy := func(test string) string {
		return `*RestartCount*) if ` + test + `; then echo 'c2 web 0 running unhealthy 0'
	else echo 'c2 web 0 running healthy 0'; fi`
	}
	tests := []struct {
		name    string
		fake    string // a case of the fake docker
		reason  string
		at      string // the share in the history
		atEnd   bool   // whether release 2 had all the traffic
		message string
	}{
		{"unhealthy at 10%", unhealthy(`grep -q 'weight: 10$' "$FAKE_DIR/traefik/routes/shop.yml"`),
			"web is unhealthy", " at 10%", false, " at 10% of the traffic. web is unhealthy"},
		{"unhealthy at 50%", unhealthy(`grep -q 'weight: 50$' "$FAKE_DIR/traefik/routes/shop.yml"`),
			"web is unhealthy", " at 50%", false, " at 50% of the traffic. web is unhealthy"},
		{"unhealthy at 100%", unhealthy(`grep -qx 2 "$FAKE_DIR/apps/shop/current"`),
			"web is unhealthy", "", true, ". web is unhealthy"},
		{"Traefik does not take 10%", `*release/shop-2/10) exit 1`,
			"Traefik did not take the new routes", " at 10%", false, " at 10% of the traffic. Traefik"},
		{"Traefik does not take 50%", `*release/shop-2/50) exit 1`,
			"Traefik did not take the new routes", " at 50%", false, " at 50% of the traffic. Traefik"},
		{"Traefik does not take 100%", `*release/shop-2) exit 1`,
			"Traefik did not take the new routes", "", true, ". Traefik"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := shortCanary(t)
			dir := canaryDeployed(t, app)
			dockerCase(t, tt.fake)

			runWatcher(t, dir)

			back := "Release 1 has all the traffic again."
			if tt.atEnd {
				back = "Release 1 is live again."
			}
			checkOrder(t, contents(t, dir+"/apps/shop/watch.log"),
				[]string{"Going back to release 1...\n" + back + "\n", "web-1 | boom"}, []string{"release 2 is live"})
			checkRoutes(t, dir, string(app.LiveRoutes))
			checkFiles(t, dir, map[string]string{
				"current": "1\n", "last": "2\n", "previous": "", "watching": "", "rolling-back": "", "canary": "",
				"start": "", "judged": "", "step-10.yml": "", "step-50.yml": "", "step-100.yml": "",
				"release-2.yaml": "", "result": "rolled back: " + tt.reason + "\n",
			})
			checkOrder(t, contents(t, dir+"/apps/shop/history"),
				[]string{"release 2 rolled back to release 1" + tt.at + ": " + tt.reason + "\n"}, nil)
			checkOrder(t, contents(t, dir+"/curl"), []string{"shop: release 2 was rolled back to release 1" + tt.message}, nil)
			// Only after 100% the old release is started and checked first.
			started := strings.Contains(contents(t, dir+"/LOG"), "release-1.yaml up")
			if started != tt.atEnd {
				t.Errorf("release 1 started again: %t, want %t", started, tt.atEnd)
			}
		})
	}
}

// A step ends after 2 checks here, and the second one fails.
func TestWatchCanaryFailedAtTheEndOfAStep(t *testing.T) {
	app := testCanary(t)
	app.Bake = time.Minute

	t.Run("recovers", func(t *testing.T) {
		dir := canaryDeployed(t, app)
		writeTestFile(t, dir+"/containers.2", "c2 web 0 running unhealthy 0\n")
		writeTestFile(t, dir+"/containers.3", "c2 web 0 running healthy 0\n")

		runWatcher(t, dir)

		checkOrder(t, contents(t, dir+"/apps/shop/watch.log"), []string{
			"Check failed (1 of 3): web is unhealthy\nToo few requests to judge the errors and speed of web at 10%.\n",
			"Release 2 gets 50% of the traffic.",
		}, []string{"Going back"})
		if got := strings.Count(contents(t, dir+"/LOG"), "sleep 30\n"); got != 7 {
			t.Errorf("got %d checks, want 7", got)
		}
	})

	// Without new requests, nothing shows that the errors are over.
	t.Run("stays unclear", func(t *testing.T) {
		dir := canaryDeployed(t, app)
		writeTestFile(t, dir+"/metrics.2", metrics(2, 100, 8, "0.1"))

		runWatcher(t, dir)

		checkOrder(t, contents(t, dir+"/apps/shop/watch.log"), []string{
			"Check failed (1 of 3): web: 8.0% of 100 requests failed",
			"Release 2 is failing: web: 8.0% of 100 requests failed",
			"Release 1 has all the traffic again.",
		}, []string{"gets 50%"})
		// 5 checks, and the drain before release 2 is removed.
		if got := strings.Count(contents(t, dir+"/LOG"), "sleep 30\n"); got != 6 {
			t.Errorf("got %d waits, want 6", got)
		}
	})
}

func TestWatchCanaryFewRequests(t *testing.T) {
	app := testCanary(t)
	app.Bake = time.Minute
	dir := canaryDeployed(t, app)
	// Errors are judged from 20 requests on. The third check is in the 50% step.
	writeTestFile(t, dir+"/metrics.1", metrics(2, 12, 0, "0.1"))
	writeTestFile(t, dir+"/metrics.3", metrics(2, 24, 0, "0.1"))

	runWatcher(t, dir)

	checkFiles(t, dir, map[string]string{"watch.log": `Release 2 gets 10% of the traffic.
Too few requests to judge the errors and speed of web at 10%.
Release 2 gets 50% of the traffic.
Release 2 gets all the traffic.
Too few requests to judge the errors and speed of web at 100%.
Release 2 is good. Release 1 is stopped, tandem rollback brings it back.
Not judged: speed of web.
`})
	checkOrder(t, contents(t, dir+"/curl"), []string{`"text=shop: release 2 is live. Not judged: speed of web."`}, nil)
}

func TestWatchCanaryNothingJudged(t *testing.T) {
	app := testCanary(t)
	app.Bake = time.Minute
	app.Routes = append(app.Routes, Route{Service: "api", Domain: "api.example.com", Port: 80})
	dir := canaryDeployed(t, app)

	runWatcher(t, dir)

	checkOrder(t, contents(t, dir+"/apps/shop/watch.log"), []string{
		"Too few requests to judge the errors and speed of web, api at 10%.\n",
		"Not judged: errors and speed of web, errors and speed of api.\n",
	}, nil)
}

// Metrics that cannot be read must not look like a restart of Traefik, which
// would count the failed requests from before the canary.
func TestWatchCanaryNoMetrics(t *testing.T) {
	app := testCanary(t)
	app.Bake = 90 * time.Second
	dir := canaryDeployed(t, app)
	writeTestFile(t, dir+"/metrics", metrics(2, 100, 50, "0.1"))
	writeTestFile(t, dir+"/metrics.1", metrics(2, 110, 50, "0.1"))
	writeTestFile(t, dir+"/metrics.2", "")
	writeTestFile(t, dir+"/metrics.3", metrics(2, 125, 50, "0.1"))

	runWatcher(t, dir)

	checkOrder(t, contents(t, dir+"/apps/shop/watch.log"), []string{"Release 2 gets 50%", "Not judged: speed of web."},
		[]string{"Check failed", "Going back", "at 10%."})
}

func TestWatchCanaryTraefikRestart(t *testing.T) {
	dir := canaryDeployed(t, shortCanary(t))
	writeTestFile(t, dir+"/metrics", metrics(2, 500, 0, "0.1"))
	writeTestFile(t, dir+"/metrics.1", metrics(2, 100, 8, "0.1"))

	stopAtCheck(t, dir, 2)

	checkFiles(t, dir, map[string]string{
		"watch.log": "Release 2 gets 10% of the traffic.\nCheck failed (1 of 3): web: 8.0% of 100 requests failed\n",
		"start":     "",
	})
}

func TestRollbackCanary(t *testing.T) {
	tests := []struct {
		name   string
		stopAt int // the check the watcher waits for, 0 when it has not run
		at     string
		back   string
	}{
		{"before the first step", 0, "", "has all the traffic again"},
		{"at 10%", 2, " at 10%", "has all the traffic again"},
		{"at 50%", 5, " at 50%", "has all the traffic again"},
		{"at 100%", 8, "", "is live again"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := shortCanary(t)
			dir := canaryDeployed(t, app)
			if tt.stopAt > 0 {
				stopAtCheck(t, dir, tt.stopAt)
			}

			var out bytes.Buffer
			if err := Rollback("my-server", "shop", &out); err != nil {
				t.Fatal(err)
			}

			want := "Going back to release 1...\nRelease 1 " + tt.back + ".\nThe last log lines of release 2:\nweb-1 | boom\n"
			if out.String() != want {
				t.Errorf("got output %q, want %q", out.String(), want)
			}
			checkRoutes(t, dir, string(app.LiveRoutes))
			checkFiles(t, dir, map[string]string{
				"current": "1\n", "watching": "", "canary": "", "step-10.yml": "",
				"result": "rolled back: you ran tandem rollback\n",
			})
			checkOrder(t, contents(t, dir+"/apps/shop/history"),
				[]string{"release 2 rolled back to release 1" + tt.at + ": you ran tandem rollback\n"}, nil)
		})
	}
}

// addCrashes makes the commands that change something kill the watcher after
// call number CRASH. A crash after a command that only reads is the same as one
// after the change before it.
func addCrashes(t *testing.T) {
	t.Helper()
	bin := strings.Split(os.Getenv("PATH"), ":")[0]
	const crash = `status=$?
if [ -n "$CRASH" ]; then
	echo >>"$FAKE_DIR/calls"
	[ "$(wc -l <"$FAKE_DIR/calls")" -ne "$CRASH" ] || kill -9 "$(cat "$FAKE_DIR/pid")"
fi
exit $status
`
	real := map[string]string{"mv": "/bin/mv", "cp": "/bin/cp", "rm": "/bin/rm", "chmod": "/bin/chmod"}
	for _, name := range []string{"docker", "curl", "systemctl"} {
		if err := os.Rename(bin+"/"+name, bin+"/"+name+".fake"); err != nil {
			t.Fatal(err)
		}
		real[name] = bin + "/" + name + ".fake"
	}
	for name, command := range real {
		script := "#!/bin/sh\n" + command + " \"$@\"\n"
		if name == "docker" {
			script += `case "$*" in *compose* | update* | network\ *connect*) ;; *) exit $? ;; esac` + "\n"
		}
		if err := os.WriteFile(bin+"/"+name, []byte(script+crash), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// copyServer copies a fake server, so that each crash starts from the same one
// without another deploy. The scripts have the folder written into them.
func copyServer(t *testing.T, from string) string {
	t.Helper()
	to := t.TempDir()
	err := filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		copied := to + strings.TrimPrefix(path, from)
		if entry.IsDir() {
			return os.MkdirAll(copied, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(copied, bytes.ReplaceAll(data, []byte(from), []byte(to)), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return to
}

// endState is what must be the same with and without a crash.
func endState(t *testing.T, dir string) map[string]string {
	t.Helper()
	state := map[string]string{
		"routes": contents(t, dir+"/traefik/routes/shop.yml"),
		"unit":   contents(t, dir+"/units/tandem-watch-shop.service"),
	}
	// Half written files, logs, the scripts and the working files of the checks
	// may differ. The next deploy writes them again.
	differ := []string{"watch.log", "watch.sh", "watch.service", "metrics", "metrics.next"}
	for _, name := range fileNames(t, dir+"/apps/shop") {
		if !strings.HasSuffix(name, ".tmp") && !slices.Contains(differ, name) {
			state[name] = contents(t, dir+"/apps/shop/"+name)
		}
	}
	// A message can be sent twice, but never a different one.
	for line := range strings.Lines(contents(t, dir+"/curl")) {
		if strings.HasPrefix(line, `data-urlencode = "text=`) {
			state["message "+line] = ""
		}
	}
	return state
}

// The watcher is stopped after every command that changes something, one run for
// each, then started again. It must end as it does without a crash.
func TestWatchCanaryCrashes(t *testing.T) {
	tests := []struct {
		name     string
		files    map[string]string // what the fake docker answers
		fake     string            // a case of the fake docker
		rollback bool              // whether tandem rollback is what crashes
	}{
		{name: "good", files: map[string]string{"metrics": metrics(1, 200, 0, "0.1")}},
		{name: "bad at 10%", fake: `*RestartCount*) if grep -q 'weight: 10$' "$FAKE_DIR/traefik/routes/shop.yml"
	then echo 'c2 web 0 running unhealthy 0'; else echo 'c2 web 0 running healthy 0'; fi`},
		{name: "bad at 100%", files: map[string]string{
			"metrics": metrics(1, 200, 0, "0.1"),
			"bad":     metrics(2, 240, 30, "0.1"),
		}, fake: `*"-O - http://127.0.0.1:8080/metrics")
	if grep -qx 2 "$FAKE_DIR/apps/shop/current"; then cat "$FAKE_DIR/bad"; else cat "$FAKE_DIR/metrics"; fi`},
		{name: "tandem rollback", rollback: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := testCanary(t)
			app.Bake = 30 * time.Second // one check in each step

			prepared := canaryDeployed(t, app)
			for name, content := range tt.files {
				writeTestFile(t, prepared+"/"+name, content)
			}
			if tt.fake != "" {
				dockerCase(t, tt.fake)
			}
			if tt.rollback {
				stopAtCheck(t, prepared, 2)
			}
			addCrashes(t)
			env := os.Environ()
			// run stops the first run after call number crash, then starts again.
			run := func(dir string, crash int) (string, error) {
				what := "watch"
				if tt.rollback {
					what = "rollback"
				}
				first := watcherCommand(dir, what, append(slices.Clone(env), "CRASH="+strconv.Itoa(crash)))
				out, _ := first.CombinedOutput()
				// The route files of the steps go with the old release as current.
				routes, _ := os.ReadFile(dir + "/traefik/routes/shop.yml")
				current, _ := os.ReadFile(dir + "/apps/shop/current")
				// At 100%, current is written just before the last route file.
				canary, _ := os.ReadFile(dir + "/apps/shop/canary")
				if bytes.Contains(routes, []byte("weighted")) && string(current) != "1\n" && string(canary) != "2 100\n" {
					t.Errorf("crash %d: a step is in place with current %q", crash, current)
				}
				if tt.rollback {
					// The user runs it again. It refuses when all is done.
					_, _ = watcherCommand(dir, "rollback", slices.Clone(env)).CombinedOutput()
				}
				again, err := watcherCommand(dir, "watch", slices.Clone(env)).CombinedOutput()
				return string(out) + "--- again\n" + string(again), err
			}

			uncrashed := copyServer(t, prepared)
			if out, err := run(uncrashed, 1_000_000); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			want := endState(t, uncrashed)
			// The fake clock moves only in sleep, so it says how long was watched.
			watched := func(dir string) int {
				seconds, _ := strconv.Atoi(strings.TrimSpace(contents(t, dir+"/clock")))
				return seconds
			}
			calls := strings.Count(contents(t, uncrashed+"/calls"), "\n")
			if calls < 10 || want["watching"] != "" || want["result"] == "" {
				t.Fatalf("the run without a crash did not end: %d calls, %q", calls, want)
			}
			t.Logf("%d places to crash", calls)

			var wait sync.WaitGroup
			free := make(chan struct{}, runtime.NumCPU())
			dirs := make([]string, calls)
			outputs := make([]string, calls)
			errs := make([]error, calls)
			for i := range calls {
				dir := copyServer(t, prepared)
				dirs[i] = dir
				free <- struct{}{}
				wait.Go(func() {
					outputs[i], errs[i] = run(dir, i+1)
					<-free
				})
			}
			wait.Wait()
			for i, dir := range dirs {
				if got := endState(t, dir); errs[i] != nil || !maps.Equal(got, want) {
					t.Errorf("crash after call %d: %v\ngot  %q\nwant %q\n%s", i+1, errs[i], got, want, outputs[i])
					return // one is enough to read
				}
				// A crash must not cut the watch of a good release short.
				if tt.name == "good" && watched(dir) < watched(uncrashed) {
					t.Errorf("crash after call %d: watched for less time\n%s", i+1, outputs[i])
					return
				}
			}
		})
	}
}
