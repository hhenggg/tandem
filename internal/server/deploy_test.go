package server

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hhenggg/tandem/internal/config"
)

// testApp is the second release of an app with a database, one route and
// made-up secrets.
func testApp() App {
	return App{
		Name:        "shop",
		Release:     2,
		Previous:    1,
		Drain:       30 * time.Second,
		Data:        []byte("name: shop-data\n# fake-db-secret\n"),
		ReleaseFile: []byte("name: shop-2\n# fake-web-secret\n"),
		Links:       []config.Link{{Service: "db", Network: "default", Names: []string{"db", "sql"}}},
		Routes:      []Route{{Service: "web", Domain: "app.example.com", Port: 3000, HealthPath: "/it's ok; reboot"}},
		Bake:        5 * time.Minute,
		Rollback: config.Rollback{
			Auto: true, FailErrorRate: 5, InstantErrorRate: 10, MaxLatencyIncrease: 1.5, FailedChecks: 3, MinRequests: 20,
		},
		Notify: config.Notify{
			Slack:    config.Slack{WebhookURL: "https://hooks.example.com/fake-hook"},
			Telegram: config.Telegram{BotToken: "123:fake-token", ChatID: "-100"},
		},
	}
}

// checkOrder fails the test when text lacks a wanted part, has them in another
// order, or has an unwanted one.
func checkOrder(t *testing.T, text string, want, unwanted []string) {
	t.Helper()
	rest := text
	for _, part := range want {
		_, after, found := strings.Cut(rest, part)
		if !found {
			t.Errorf("missing %q, or it comes too early:\n%s", part, text)
			continue
		}
		rest = after
	}
	for _, part := range unwanted {
		if strings.Contains(text, part) {
			t.Errorf("should not contain %q:\n%s", part, text)
		}
	}
}

// checkShell is checkOrder for a script, which must be valid for sh too.
func checkShell(t *testing.T, script string, want, unwanted []string) {
	t.Helper()
	checkOrder(t, script, want, unwanted)
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader("main() {\n" + script + "\n}\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("sh -n: %v: %s", err, out)
	}
}

func TestDeployScript(t *testing.T) {
	first := testApp()
	first.Release, first.Previous = 1, 0
	noRoutes := testApp()
	noRoutes.Routes = nil
	onlyData := testApp()
	onlyData.ReleaseFile, onlyData.Links, onlyData.Routes = nil, nil, nil

	tests := []struct {
		name     string
		app      App
		want     []string // in this order
		unwanted []string
	}{
		{"second release", testApp(), []string{
			"flock -n 9",
			`[ "$current" = 1 ]`,
			"claim 'app.example.com' 'Host(`app.example.com`)'",
			"data.yaml' up -d",
			"link 'db' 'shop-1_default' --alias 'db' --alias 'sql'\n",
			"remove 2; fi",
			"release-2.yaml' create --pull always --remove-orphans || fail",
			"link 'db' 'shop-2_default' --alias 'db' --alias 'sql' || fail",
			"join 'shop-2_tandem-edge' tandem-traefik || fail",
			`healthy 'app.example.com' 'http://shop-2-web:3000/it'\''s ok; reboot'`,
			`echo 2 >"$folder/current.tmp"`,
			"traefik/routes/shop.yml.tmp' <<",
			"ready 'http://127.0.0.1:8080/release/shop-2'",
			`put "$folder/last" 2`,
			"record 'release 2 live'",
			"watch.sh.tmp' <<",
			`put "$folder/previous" 1`,
			`put "$folder/watching" $(($(date +%s) + 300))`,
			"ctl restart 'tandem-watch-shop.service'",
		}, nil},
		{"first release", first, []string{`[ "$current" = 0 ]`, `rm -f "$folder/current"`, `put "$folder/watching" $(($(date +%s) + 0))`},
			[]string{"shop-0", `put "$folder/previous"`}},
		{"no routes", noRoutes, []string{`echo 2 >"$folder/current.tmp"`, `rm -f "$routes/$app.yml"`, "ctl restart"},
			[]string{"claim 'app", "join 'shop-2_tandem-edge'", "healthy 'app", "ready 'http"}},
		{"only data", onlyData, []string{"data.yaml' up -d"},
			[]string{"release-2.yaml", "current.tmp", "Starting", "watch.sh", "ctl restart"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script, err := deployScript(tt.app)
			if err != nil {
				t.Fatal(err)
			}
			// Named volumes hold the data of the app, so they are never deleted.
			checkShell(t, script, tt.want, append(tt.unwanted, "down -v", "down --remove-orphans -v", "--volumes", "volume rm"))
		})
	}
}

// fakeServer runs the real scripts with sh, with made-up docker and other
// commands, in a folder that has release 1 live. FAKE_LOG lists what ran. Files
// in the folder change what the fake commands answer.
func fakeServer(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	originalBase, originalUnits := baseDir, unitDir
	t.Cleanup(func() { baseDir, unitDir = originalBase, originalUnits })
	baseDir, unitDir = dir, dir+"/units"

	writeTestFile(t, dir+"/apps/shop/current", "1\n")
	writeTestFile(t, dir+"/apps/shop/release-1.yaml", "name: shop-1\n")
	writeTestFile(t, dir+"/traefik/routes/shop.yml", "old routes\n")
	writeTestFile(t, dir+"/units/other.service", "")

	t.Setenv("FAKE_DIR", dir)
	t.Setenv("FAKE_LOG", filepath.Join(dir, "LOG"))
	fakeSSH(t, "exec sh\n")
	bin := strings.Split(os.Getenv("PATH"), ":")[0]
	for name, script := range map[string]string{
		"docker": `echo "docker $*" >> "$FAKE_LOG"
all="$*"
project=${all##*project=}
case "$*" in
*State.Running*) echo true ;;
*RestartCount*) [ -z "$FAIL_INSPECT" ] || exit 1
	cat "$FAKE_DIR/containers" 2>/dev/null || echo 'c2 web 0 running healthy 0' ;;
*RestartPolicy*) echo 'c1 0 always' ;;
"inspect -f service "*) printf '%s\n' 'service web running healthy' 'service db running ' ;;
"ps -aq "*) echo "id-$project" ;;
"ps --filter"*) printf 'worker\nweb\nweb\n' ;;
*"-O - http://127.0.0.1:8080/metrics") cat "$FAKE_DIR/metrics" 2>/dev/null || true ;;
*8080/metrics) [ -z "$OLD_TRAEFIK" ] ;;
*" ps -q "*) echo db-id ;;
*" logs "*) echo 'web-1 | boom' ;;
*release-1.yaml" rm "*) [ -z "$FAIL_REMOVE" ] ;;
*release-1.yaml" up "*) [ -z "$FAIL_UP" ] ;;
"network ls"*) echo net-id ;;
"network inspect -f"*) echo 'db-id traefik-id' ;;
*127.0.0.1:8080*) [ -z "$NEVER_READY" ] ;;
*wget*) [ -z "$UNHEALTHY" ] && [ ! -f "$FAKE_DIR/unhealthy" ] ;;
esac
`,
		"flock":     `[ -z "$LOCKED" ]` + "\n",
		"systemctl": `echo "systemctl $*" >> "$FAKE_LOG"` + "\n",
		"curl": `echo "curl $*" >> "$FAKE_LOG"
cat >> "$FAKE_DIR/curl"
[ -z "$FAIL_CURL" ]
`,
		// sleep moves the clock. Every 30s wait of the watcher can change what
		// docker answers: metrics.2 replaces metrics before the second check.
		"sleep": `echo "sleep $1" >> "$FAKE_LOG"
now=$(cat "$FAKE_DIR/clock" 2>/dev/null || echo 1000)
case $1 in *.*) echo $((now + 1)) ;; *) echo $((now + $1)) ;; esac > "$FAKE_DIR/clock"
if [ "$1" = 30 ]; then
	n=$(($(cat "$FAKE_DIR/checks" 2>/dev/null || echo 0) + 1))
	echo "$n" > "$FAKE_DIR/checks"
	for name in metrics containers; do
		if [ -f "$FAKE_DIR/$name.$n" ]; then cp "$FAKE_DIR/$name.$n" "$FAKE_DIR/$name"; fi
	done
fi
`,
		"date": `if [ "$1" = -u ]; then echo 2026-12-25T13:40:14Z; else cat "$FAKE_DIR/clock" 2>/dev/null || echo 1000; fi` + "\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// contents returns a file's content, "" when it does not exist.
func contents(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func fileNames(t *testing.T, folder string) []string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestDeploySwitches(t *testing.T) {
	dir := fakeServer(t)

	var out bytes.Buffer
	if err := Deploy("my-server", testApp(), &out); err != nil {
		t.Fatal(err)
	}
	want := `Starting release 2. This can take a few minutes...
Switching traffic to release 2...
`
	if out.String() != want {
		t.Errorf("got output %q, want %q", out.String(), want)
	}
	wantFiles := []string{"baseline", "current", "data.yaml", "health-2", "history", "last", "links-2", "lock", "previous",
		"release-1.yaml", "release-2.yaml", "routes-previous.yml", "running-1", "watch.log", "watch.service", "watch.sh", "watching"}
	if got := fileNames(t, dir+"/apps/shop"); !slices.Equal(got, wantFiles) {
		t.Errorf("got files %q", got)
	}
	for path, want := range map[string]string{
		"/apps/shop/current":             "2\n",
		"/apps/shop/last":                "2\n",
		"/apps/shop/previous":            "1\n",
		"/apps/shop/routes-previous.yml": "old routes\n",
		"/apps/shop/watching":            "1300\n",
		"/apps/shop/health-2":            "http://shop-2-web:3000/it's ok; reboot\tapp.example.com\n",
		"/apps/shop/history":             "2026-12-25T13:40:14Z\trelease 2 live\n",
	} {
		if got := contents(t, dir+path); got != want {
			t.Errorf("got %s %q, want %q", path, got, want)
		}
	}
	// The files with secrets are for root only.
	for _, name := range []string{"data.yaml", "release-2.yaml", "watch.sh"} {
		info, err := os.Stat(dir + "/apps/shop/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("got mode %v of %s, want 600", info.Mode().Perm(), name)
		}
	}
	if got := contents(t, dir+"/traefik/routes/shop.yml"); !strings.Contains(got, "http://shop-2-web:3000") {
		t.Errorf("got routes %q, want release 2", got)
	}
	if got := contents(t, dir+"/units/tandem-watch-shop.service"); !strings.Contains(got, "/apps/shop/watch.sh watch\n") {
		t.Errorf("got unit %q", got)
	}
	// The old release is left running.
	checkOrder(t, contents(t, dir+"/LOG"), []string{
		"network inspect shop-1_default",
		"release-2.yaml up -d",
		"-O - http://127.0.0.1:8080/metrics",
		"http://127.0.0.1:8080/release/shop-2",
		"systemctl daemon-reload",
		"systemctl enable tandem-watch-shop.service",
		"systemctl restart tandem-watch-shop.service",
	}, []string{"release-1.yaml rm", "release-1.yaml stop", "release-2.yaml rm", "--volumes"})
}

// When the new release fails, the old one keeps serving, untouched.
func TestDeployKeepsOldRelease(t *testing.T) {
	tests := []struct {
		name    string
		failVar string // the variable that makes a fake command fail
		wantErr []string
	}{
		{"unhealthy", "UNHEALTHY", []string{"service web: no good answer from /it's ok; reboot after 2 minutes", "web-1 | boom"}},
		{"Traefik never ready", "NEVER_READY", []string{"Traefik did not take the new routes"}},
		{"held lock", "LOCKED", []string{"another deploy of shop is running"}},
		{"old Traefik", "OLD_TRAEFIK", []string{"Traefik has old settings, run tandem init first"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeServer(t)
			t.Setenv(tt.failVar, "yes")

			err := Deploy("my-server", testApp(), io.Discard)
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("got error %v, want %q", err, want)
				}
			}
			checkUntouched(t, dir)
			// Only a release that was started counts as one that did not start.
			started := strings.Contains(contents(t, dir+"/LOG"), "release-2.yaml create")
			if got := contents(t, dir+"/curl"); strings.Contains(got, "shop: release 2 did not start, release 1 keeps serving") != started {
				t.Errorf("got messages %q", got)
			}
			if log := contents(t, dir+"/LOG"); strings.Contains(log, "release-1.yaml rm") {
				t.Errorf("release 1 was removed:\n%s", log)
			}
		})
	}
}

// checkUntouched fails the test unless release 1 is still the only one.
func checkUntouched(t *testing.T, dir string) {
	t.Helper()
	for _, name := range fileNames(t, dir+"/apps/shop") {
		if name == "release-2.yaml" {
			t.Error("the new release file is still there")
		}
	}
	for path, want := range map[string]string{
		"/apps/shop/current":        "1\n",
		"/apps/shop/release-1.yaml": "name: shop-1\n",
		"/traefik/routes/shop.yml":  "old routes\n",
	} {
		if got := contents(t, dir+path); got != want {
			t.Errorf("got %s %q, want %q", path, got, want)
		}
	}
}

func TestDeployRefuses(t *testing.T) {
	t.Run("still watched", func(t *testing.T) {
		dir := fakeServer(t)
		writeTestFile(t, dir+"/apps/shop/watching", "1300\n")

		want := "release 1 of shop is still being watched, wait for it or run tandem rollback"
		if err := Deploy("my-server", testApp(), io.Discard); err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("got error %v, want %q", err, want)
		}
		checkUntouched(t, dir)
	})

	t.Run("number used already", func(t *testing.T) {
		dir := fakeServer(t)
		writeTestFile(t, dir+"/apps/shop/last", "2\n")

		want := "another deploy of shop finished in the meantime, run tandem deploy again"
		if err := Deploy("my-server", testApp(), io.Discard); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got error %v, want %q", err, want)
		}
	})

	t.Run("line break in a route", func(t *testing.T) {
		app := testApp()
		app.Routes[0].HealthPath = "/a\nb"

		want := "the route of service web cannot have a tab or a line break"
		if err := Deploy("my-server", app, io.Discard); err == nil || err.Error() != want {
			t.Errorf("got error %v, want %q", err, want)
		}
	})

	t.Run("another deploy finished", func(t *testing.T) {
		dir := fakeServer(t)
		app := testApp()
		app.Previous = 0

		want := "another deploy of shop finished in the meantime, run tandem deploy again"
		if err := Deploy("my-server", app, io.Discard); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got error %v, want %q", err, want)
		}
		checkUntouched(t, dir)
	})

	t.Run("domains of other apps", func(t *testing.T) {
		dir := fakeServer(t)
		writeTestFile(t, dir+"/traefik/routes/blog.yml", "rule: Host(`app.example.com`)\n")
		writeTestFile(t, dir+"/traefik/routes/docs.yml", "rule: Host(`docs.example.com`)\n")
		app := testApp()
		app.Routes = append(app.Routes, Route{Service: "docs", Domain: "docs.example.com", Port: 80})

		want := "route app.example.com is already used by app blog\nroute docs.example.com is already used by app docs"
		if err := Deploy("my-server", app, io.Discard); err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("got error %v, want %q", err, want)
		}
		checkUntouched(t, dir)
	})
}

func TestDeployFirstReleaseNeverReady(t *testing.T) {
	dir := fakeServer(t)
	for _, path := range []string{"/apps/shop/current", "/apps/shop/release-1.yaml", "/traefik/routes/shop.yml"} {
		if err := os.Remove(dir + path); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("NEVER_READY", "yes")
	app := testApp()
	app.Release, app.Previous = 1, 0

	if err := Deploy("my-server", app, io.Discard); err == nil {
		t.Fatal("expected an error")
	}
	if got := fileNames(t, dir+"/apps/shop"); !slices.Equal(got, []string{"baseline", "data.yaml", "lock"}) {
		t.Errorf("got files %q", got)
	}
	if got := fileNames(t, dir+"/traefik/routes"); len(got) != 0 {
		t.Errorf("got route files %q, want none", got)
	}
}

// A file with the new number is left from a broken deploy.
func TestDeployRemovesLeftover(t *testing.T) {
	dir := fakeServer(t)
	writeTestFile(t, dir+"/apps/shop/release-2.yaml", "leftover\n")

	if err := Deploy("my-server", testApp(), io.Discard); err != nil {
		t.Fatal(err)
	}
	checkOrder(t, contents(t, dir+"/LOG"), []string{"release-2.yaml rm", "release-2.yaml down", "release-2.yaml create"}, nil)
}

func TestLiveRelease(t *testing.T) {
	tests := []struct {
		name          string
		current, last string // "" means no file
		want          [2]int
		wantErr       bool
	}{
		{"none", "", "", [2]int{0, 0}, false},
		{"from an older Tandem", "7\n", "", [2]int{7, 7}, false},
		{"after a rollback", "7\n", "8\n", [2]int{7, 8}, false},
		{"last left behind", "7\n", "6\n", [2]int{7, 7}, false},
		{"not a number", "seven\n", "", [2]int{}, true},
		{"negative", "-1\n", "", [2]int{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeServer(t)
			if err := os.Remove(dir + "/apps/shop/current"); err != nil {
				t.Fatal(err)
			}
			for name, content := range map[string]string{"current": tt.current, "last": tt.last} {
				if content != "" {
					writeTestFile(t, dir+"/apps/shop/"+name, content)
				}
			}

			current, last, _, err := LiveRelease("my-server", "shop")
			if [2]int{current, last} != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("got %d, %d and error %v", current, last, err)
			}
		})
	}
}

func TestDeployRefusesTheEndWord(t *testing.T) {
	app := testApp()
	app.ReleaseFile = []byte("a: |\nTANDEM_END_OF_FILE\nreboot\n")

	want := "the compose file cannot have a line TANDEM_END_OF_FILE"
	if err := Deploy("my-server", app, io.Discard); err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
}

func TestDeploySendsSecretsOnlyThroughStdin(t *testing.T) {
	args := filepath.Join(t.TempDir(), "args")
	stdin := filepath.Join(t.TempDir(), "stdin")
	t.Setenv("FAKE_ARGS", args)
	t.Setenv("FAKE_STDIN", stdin)
	fakeSSH(t, `printf '%s\n' "$@" > "$FAKE_ARGS"
cat > "$FAKE_STDIN"
`)

	if err := Deploy("my-server", testApp(), io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"fake-db-secret", "fake-web-secret", "fake-hook", "fake-token"} {
		if strings.Contains(contents(t, args), secret) || !strings.Contains(contents(t, stdin), secret) {
			t.Errorf("got %q in the arguments, or not in stdin", secret)
		}
	}
}

func TestRouteFile(t *testing.T) {
	got, err := routeFile(testApp())
	if err != nil {
		t.Fatal(err)
	}
	want := `http:
    routers:
        shop-2-web:
            entryPoints:
                - websecure
            rule: Host(` + "`app.example.com`" + `)
            service: shop-2-web
        shop-2_ready:
            entryPoints:
                - traefik
            rule: Path(` + "`/release/shop-2`" + `)
            service: ping@internal
    services:
        shop-2-web:
            loadBalancer:
                servers:
                    - url: http://shop-2-web:3000
`
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The join function ignores only a container that is on the network already.
func TestJoin(t *testing.T) {
	tests := []struct {
		name   string
		answer string // of docker
		wantOK bool
	}{
		{"joined", "return 0", true},
		{"joined already", "echo 'endpoint with name a already exists in network b'; return 1", true},
		{"other error", "echo 'network b not found'; return 1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := "set -e\ndocker() { " + tt.answer + "; }\n" + joinFunction + "join b a\n"
			out, err := exec.Command("sh", "-c", script).CombinedOutput()
			if (err == nil) != tt.wantOK {
				t.Errorf("got error %v and output %q", err, out)
			}
		})
	}
}

func TestOtherScriptsAreValid(t *testing.T) {
	for _, script := range []string{checkScript, installScript, traefikScript("you@example.com")} {
		// The whole script runs as root, so nothing in it asks for more.
		checkShell(t, script, []string{"set -e"}, []string{"sudo ", "run "})
	}
}
