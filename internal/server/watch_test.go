package server

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// metrics is what Traefik reports after requests of the web service of a
// release, of which failed got a 500, all answered within the bound le.
func metrics(release, requests, failed int, le string) string {
	service := fmt.Sprintf(`service="shop-%d-web@file"`, release)
	var text strings.Builder
	for code, count := range map[int]int{200: requests - failed, 500: failed} {
		fmt.Fprintf(&text, "traefik_service_requests_total{code=\"%d\",method=\"GET\",protocol=\"http\",%s} %d\n", code, service, count)
	}
	for _, bound := range []string{"0.1", "0.25", "0.5", "1", "+Inf"} {
		count := 0
		if bound == "+Inf" || (le != "+Inf" && slices.Index([]string{"0.1", "0.25", "0.5", "1"}, bound) >= slices.Index([]string{"0.1", "0.25", "0.5", "1"}, le)) {
			count = requests
		}
		fmt.Fprintf(&text, "traefik_service_request_duration_seconds_bucket{code=\"200\",%s,le=\"%s\"} %d\n", service, bound, count)
	}
	return text.String()
}

func TestJudge(t *testing.T) {
	tests := []struct {
		name               string
		old, before, after string
		want               string
	}{
		{"no requests", "", "", "", "few web\n"},
		{"too few", "", "", metrics(2, 19, 19, "0.1"), "few web\n"},
		{"good", "", "", metrics(2, 100, 5, "0.1"), "good web\n"},
		{"errors", "", "", metrics(2, 100, 6, "0.1"), "bad web web: 6.0% of 100 requests failed\n"},
		{"instant", "", "", metrics(2, 240, 30, "0.1"), "instant web web: 12.5% of 240 requests failed\n"},
		{"only new requests count", "", metrics(2, 100, 50, "0.1"), metrics(2, 200, 50, "0.1"), "good web\n"},
		{"Traefik restarted", "", metrics(2, 500, 0, "0.1"), metrics(2, 100, 6, "0.1"), "bad web web: 6.0% of 100 requests failed\n"},
		{"slow", metrics(1, 100, 0, "0.25"), "", metrics(2, 100, 0, "1"),
			"bad web web: slow, 95% of requests took up to 975 ms, 242 ms before\n"},
		{"slow, only new requests", metrics(1, 100, 0, "0.25"), metrics(2, 100, 0, "0.25"),
			strings.ReplaceAll(metrics(2, 200, 0, "0.25"), "shop-9", ""), "good web\n"},
		{"slower than all bounds", metrics(1, 100, 0, "0.25"), "", metrics(2, 100, 0, "+Inf"),
			"bad web web: slow, 95% of requests took up to 1000 ms, 242 ms before\n"},
		{"much slower, but under 50 ms", strings.ReplaceAll(metrics(1, 100, 0, "0.1"), `le="0.1"`, `le="0.01"`), "",
			strings.ReplaceAll(metrics(2, 100, 0, "0.1"), `le="0.1"`, `le="0.04"`), "good web\n"},
		{"old release too quiet", metrics(1, 10, 0, "0.1"), "", metrics(2, 100, 0, "1"), "good web\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, dir+"/old", tt.old)
			writeTestFile(t, dir+"/before", tt.before)
			writeTestFile(t, dir+"/now", tt.after)

			out, err := exec.Command("awk", "-v", "new=shop-2-", "-v", "old=shop-1-", "-v", "services=web",
				"-v", "min=20", "-v", "fail=5", "-v", "instant=10", "-v", "latency=1.5", judgeProgram,
				"part=old", dir+"/old", "part=before", dir+"/before", "part=now", dir+"/now").CombinedOutput()
			if err != nil || string(out) != tt.want {
				t.Errorf("got %q and error %v, want %q", out, err, tt.want)
			}
		})
	}
}

// deployed is a fake server right after release 2 was deployed.
func deployed(t *testing.T, app App) string {
	t.Helper()
	dir := fakeServer(t)
	if err := Deploy("my-server", app, io.Discard); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir+"/LOG", "")
	return dir
}

// runWatcher runs the watcher as systemd does.
func runWatcher(t *testing.T, dir string) {
	t.Helper()
	if out, err := exec.Command("sh", dir+"/apps/shop/watch.sh", "watch").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// checkFiles compares files in the folder of the app. "" means there is none.
func checkFiles(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	for name, content := range want {
		if got := contents(t, dir+"/apps/shop/"+name); got != content {
			t.Errorf("got %s %q, want %q", name, got, content)
		}
	}
}

func TestWatchGoodRelease(t *testing.T) {
	dir := deployed(t, testApp())
	writeTestFile(t, dir+"/apps/shop/release-0.yaml", "older\n")

	runWatcher(t, dir)

	checkFiles(t, dir, map[string]string{
		"watch.log":      "Release 2 is good. Release 1 is stopped, tandem rollback brings it back.\n",
		"result":         "ok\n",
		"watching":       "",
		"current":        "2\n",
		"previous":       "1\n",
		"restarts-1":     "c1 always\n",
		"release-0.yaml": "",
		"release-1.yaml": "name: shop-1\n",
	})
	log := contents(t, dir+"/LOG")
	if got := strings.Count(log, "sleep 30\n"); got != 10 {
		t.Errorf("got %d checks, want 10", got)
	}
	checkOrder(t, log, []string{
		"docker update --restart no id-shop-1\n",
		"release-1.yaml stop",
		"release-0.yaml rm",
		"curl --config - -s -f -m 10",
		"systemctl disable tandem-watch-shop.service",
		"systemctl daemon-reload",
	}, []string{"release-1.yaml rm", "release-2.yaml rm", "--volumes", "fake-hook", "fake-token"})
	checkOrder(t, contents(t, dir+"/curl"), []string{
		`url = "https://hooks.example.com/fake-hook"`,
		`data = "{\"text\":\"shop: release 2 is live\"}"`,
		`url = "https://api.telegram.org/bot123:fake-token/sendMessage"`,
		`data-urlencode = "chat_id=-100"`,
		`data-urlencode = "text=shop: release 2 is live"`,
	}, nil)
	if contents(t, dir+"/units/tandem-watch-shop.service") != "" {
		t.Error("the unit is still there")
	}

	// A second run finds nothing to do.
	writeTestFile(t, dir+"/LOG", "")
	runWatcher(t, dir)
	checkOrder(t, contents(t, dir+"/LOG"), []string{"systemctl disable"}, []string{"docker", "curl"})
}

func TestWatchRollsBack(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string // what the fake docker answers, by check
		log   []string
	}{
		{"instant", map[string]string{"metrics": metrics(2, 240, 30, "0.1")},
			[]string{"Release 2 is failing: web: 12.5% of 240 requests failed"}},
		{"restarts", map[string]string{
			"containers.1": "c2 web 1 running healthy 0\n",
			"containers.2": "c2 web 2 running healthy 0\n",
			"containers.3": "c2 web 3 running healthy 0\n",
		}, []string{"Check failed (1 of 3): web restarted", "Check failed (2 of 3): web restarted", "Release 2 is failing: web restarted"}},
		{"unhealthy", map[string]string{"containers": "c2 web 0 running unhealthy 0\n"},
			[]string{"Release 2 is failing: web is unhealthy"}},
		{"stopped", map[string]string{"containers": "c2 web 0 exited - 1\nc3 job 0 exited - 0\n"},
			[]string{"Release 2 is failing: web is not running"}},
		{"health path", map[string]string{"unhealthy.marker": ""},
			[]string{"Release 2 is failing: web: no good answer from its health_path"}},
		// The second check has too few requests to prove that all is well.
		{"quiet between failures", map[string]string{
			"metrics.1": metrics(2, 100, 8, "0.1"),
			"metrics.3": metrics(2, 200, 16, "0.1"),
			"metrics.4": metrics(2, 300, 24, "0.1"),
		}, []string{"(1 of 3): web: 8.0%", "(2 of 3)", "Release 2 is failing"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := deployed(t, testApp())
			for name, content := range tt.files {
				writeTestFile(t, dir+"/"+name, content)
			}
			// The new release answers badly, the old one well.
			if _, ok := tt.files["unhealthy.marker"]; ok {
				failHealth(t, dir, "shop-2-web")
			}

			runWatcher(t, dir)

			checkOrder(t, contents(t, dir+"/apps/shop/watch.log"), append(tt.log,
				"Going back to release 1...", "Release 1 is live again.", "web-1 | boom"), nil)
			checkFiles(t, dir, map[string]string{
				"current": "1\n", "last": "2\n", "previous": "", "watching": "", "rolling-back": "",
				"restarts-1": "", "release-2.yaml": "", "health-2": "",
			})
			if got := contents(t, dir+"/traefik/routes/shop.yml"); got != "old routes\n" {
				t.Errorf("got routes %q, want the old ones", got)
			}
			if got := contents(t, dir+"/apps/shop/result"); !strings.HasPrefix(got, "rolled back: web") {
				t.Errorf("got result %q", got)
			}
			checkOrder(t, contents(t, dir+"/apps/shop/history"), []string{"release 2 live", "release 2 rolled back to release 1: web"}, nil)
			checkOrder(t, contents(t, dir+"/curl"), []string{"shop: release 2 was rolled back to release 1. web"}, nil)
			checkOrder(t, contents(t, dir+"/LOG"), []string{
				"release-1.yaml up -d --no-deps --no-recreate --pull never --wait --wait-timeout 120 web worker\n",
				"sleep 30\n",
				"release-2.yaml rm",
				"systemctl disable",
			}, []string{"release-1.yaml rm", "--volumes"})
		})
	}
}

// failHealth makes the health checks of one container fail.
func failHealth(t *testing.T, dir, container string) {
	t.Helper()
	path := strings.Split(os.Getenv("PATH"), ":")[0] + "/docker"
	script := contents(t, path)
	script = strings.Replace(script, "case \"$*\" in\n", "case \"$*\" in\n*wget*http://"+container+":*) exit 1 ;;\n", 1)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestWatchAutoOff(t *testing.T) {
	app := testApp()
	app.Rollback.Auto = false
	dir := deployed(t, app)
	writeTestFile(t, dir+"/containers", "c2 web 0 running unhealthy 0\n")

	runWatcher(t, dir)

	message := "Release 2 is failing: web is unhealthy. Automatic rollback is off, run tandem rollback to go back."
	checkFiles(t, dir, map[string]string{
		"watch.log": "Check failed (1 of 3): web is unhealthy\nCheck failed (2 of 3): web is unhealthy\n" + message + "\n" +
			"The watch of release 2 is over. Release 1 is stopped, tandem rollback brings it back.\n",
		"current": "2\n",
		"result":  "ok\n",
	})
	if got := strings.Count(contents(t, dir+"/curl"), `"text=shop: `+message); got != 1 {
		t.Errorf("got %d messages, want 1", got)
	}
	if strings.Contains(contents(t, dir+"/curl"), "is live") {
		t.Error("a failing release must not be called live")
	}
}

func TestWatchCannotGoBack(t *testing.T) {
	dir := deployed(t, testApp())
	writeTestFile(t, dir+"/metrics", metrics(2, 100, 50, "0.1"))
	t.Setenv("FAIL_UP", "yes")

	if err := exec.Command("sh", dir+"/apps/shop/watch.sh", "watch").Run(); err == nil {
		t.Error("expected an error")
	}

	checkFiles(t, dir, map[string]string{
		"current": "2\n", "previous": "1\n", "watching": "", "rolling-back": "",
		"release-2.yaml": "name: shop-2\n# fake-web-secret\n",
		"result":         "failed: could not go back to release 1: its containers did not start\n",
	})
	checkOrder(t, contents(t, dir+"/curl"), []string{"shop: could not go back to release 1, release 2 is still live"}, nil)
	if got := contents(t, dir+"/traefik/routes/shop.yml"); !strings.Contains(got, "shop-2-web") {
		t.Errorf("got routes %q, want release 2", got)
	}
}

// A restarted watcher finishes a rollback that was interrupted.
func TestWatchFinishesRollback(t *testing.T) {
	dir := deployed(t, testApp())
	writeTestFile(t, dir+"/apps/shop/rolling-back", "web restarted\n")

	runWatcher(t, dir)

	checkFiles(t, dir, map[string]string{"current": "1\n", "result": "rolled back: web restarted\n", "watching": ""})
}

// Without an earlier release or a bake, nothing is watched.
func TestWatchNothingToWatch(t *testing.T) {
	noBake := testApp()
	noBake.Bake = 0
	first := testApp()
	first.Release, first.Previous = 1, 0

	tests := []struct {
		name string
		app  App
		log  string
	}{
		{"no bake", noBake, "Giving release 1 30s to finish its open requests...\nRelease 1 is stopped, tandem rollback brings it back.\n"},
		{"first release", first, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeServer(t)
			if tt.app.Previous == 0 {
				for _, name := range []string{"current", "release-1.yaml"} {
					if err := os.Remove(dir + "/apps/shop/" + name); err != nil {
						t.Fatal(err)
					}
				}
				writeTestFile(t, dir+"/traefik/routes/shop.yml", "")
				if err := os.Remove(dir + "/traefik/routes/shop.yml"); err != nil {
					t.Fatal(err)
				}
			}
			if err := Deploy("my-server", tt.app, io.Discard); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, dir+"/LOG", "")

			runWatcher(t, dir)

			checkFiles(t, dir, map[string]string{"watch.log": tt.log, "result": "ok\n", "watching": ""})
			checkOrder(t, contents(t, dir+"/LOG"), nil, []string{"sleep 30\nsleep 30", "--header Host:"})
		})
	}
}

func TestFailedMessageOnlyWarns(t *testing.T) {
	dir := deployed(t, testApp())
	t.Setenv("FAIL_CURL", "yes")

	runWatcher(t, dir)

	log := contents(t, dir+"/apps/shop/watch.log")
	checkOrder(t, log, []string{"warning: could not send the Slack message", "warning: could not send the Telegram message"},
		[]string{"fake-hook", "fake-token"})
	checkFiles(t, dir, map[string]string{"result": "ok\n"})
}

func TestRollback(t *testing.T) {
	dir := deployed(t, testApp())
	runWatcher(t, dir)
	writeTestFile(t, dir+"/LOG", "")

	var out bytes.Buffer
	if err := Rollback("my-server", "shop", &out); err != nil {
		t.Fatal(err)
	}

	want := "Going back to release 1...\nRelease 1 is live again.\nThe last log lines of release 2:\nweb-1 | boom\n"
	if out.String() != want {
		t.Errorf("got output %q, want %q", out.String(), want)
	}
	checkFiles(t, dir, map[string]string{"current": "1\n", "previous": "", "watching": "", "result": "rolled back: you ran tandem rollback\n"})
	checkOrder(t, contents(t, dir+"/LOG"), []string{
		"systemctl stop tandem-watch-shop.service",
		"systemctl enable tandem-watch-shop.service",
		"docker update --restart always c1",
		"release-1.yaml up -d",
		"release-2.yaml rm",
		"systemctl disable tandem-watch-shop.service",
	}, nil)

	none := "there is no earlier release of shop to go back to"
	if err := Rollback("my-server", "shop", io.Discard); err == nil || err.Error() != none {
		t.Errorf("got error %v, want %q", err, none)
	}
	if err := Rollback("my-server", "blog", io.Discard); err == nil || !strings.Contains(err.Error(), "of blog to go back to") {
		t.Errorf("got error %v", err)
	}
}

func TestRollbackWhileBusy(t *testing.T) {
	dir := deployed(t, testApp())
	t.Setenv("LOCKED", "yes")

	want := "release 2 of shop is just finishing, try again in a moment"
	if err := Rollback("my-server", "shop", io.Discard); err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("got error %v, want %q", err, want)
	}
	checkFiles(t, dir, map[string]string{"current": "2\n", "rolling-back": ""})
}

func TestFollow(t *testing.T) {
	tests := []struct {
		name    string
		result  string
		wantErr string
	}{
		{"good", "ok\n", ""},
		{"rolled back", "rolled back: web restarted\n", "release 2 was rolled back: web restarted"},
		{"stuck", "failed: could not go back to release 1: no\n", "release 2 is still live: could not go back to release 1: no"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeServer(t)
			writeTestFile(t, dir+"/apps/shop/watch.log", "one\ntwo\n")
			writeTestFile(t, dir+"/apps/shop/result", tt.result)

			var out bytes.Buffer
			err := Follow("my-server", "shop", 2, &out)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.wantErr || out.String() != "one\ntwo\n" {
				t.Errorf("got error %q and output %q", got, out.String())
			}
		})
	}
}

func TestFollowLostConnection(t *testing.T) {
	fakeSSH(t, "exit 255\n")
	err := Follow("my-server", "shop", 2, io.Discard)
	want := "lost the connection to my-server, the server goes on by itself. Run tandem status to see how it ends"
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("got error %v, want %q", err, want)
	}
}

func TestStatus(t *testing.T) {
	dir := deployed(t, testApp())
	writeTestFile(t, dir+"/apps/shop/watching", fmt.Sprint(time.Date(2026, 12, 25, 13, 45, 14, 0, time.UTC).Unix()))

	var out bytes.Buffer
	if err := Status("my-server", "shop", &out); err != nil {
		t.Fatal(err)
	}
	want := `Release 2 of shop is live, and is being watched until 13:45:14 UTC.
Release 1 is kept for a rollback.

SERVICE  STATE
db       running
db       running
web      running (healthy)
web      running (healthy)
`
	if out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

func TestHistoryAndLogs(t *testing.T) {
	dir := fakeServer(t)
	writeTestFile(t, dir+"/apps/shop/history", "2026-12-24T10:00:00Z\trelease 1 live\n2026-12-25T10:00:00Z\trelease 2 live\n")

	var out bytes.Buffer
	if err := History("my-server", "shop", &out); err != nil {
		t.Fatal(err)
	}
	if want := "2026-12-25T10:00:00Z  release 2 live\n2026-12-24T10:00:00Z  release 1 live\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}

	out.Reset()
	if err := Logs("my-server", "shop", LogOptions{Service: "web", Follow: true, Tail: 100}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "web-1 | boom\n" {
		t.Errorf("got %q", out.String())
	}
	checkOrder(t, contents(t, dir+"/LOG"), []string{"release-1.yaml logs --no-color --tail 100 --follow web\n"}, nil)

	want := "blog is not deployed on this server"
	for name, err := range map[string]error{
		"status":  Status("my-server", "blog", io.Discard),
		"history": History("my-server", "blog", io.Discard),
		"logs":    Logs("my-server", "blog", LogOptions{Data: true}, io.Discard),
	} {
		if err == nil || err.Error() != want {
			t.Errorf("%s: got error %v, want %q", name, err, want)
		}
	}
}

func TestWatchWithoutHealthPath(t *testing.T) {
	app := testApp()
	app.Routes[0].HealthPath = ""
	dir := deployed(t, app)
	writeTestFile(t, dir+"/apps/shop/health-1", "\n")

	runWatcher(t, dir)
	if err := Rollback("my-server", "shop", io.Discard); err != nil {
		t.Fatal(err)
	}

	checkOrder(t, contents(t, dir+"/LOG"), nil, []string{"--header Host:"})
}

// A container without a healthcheck has no .State.Health, and docker inspect
// stops with an error when a format asks for it.
func TestNoHealthInFormats(t *testing.T) {
	commands, err := os.ReadFile("commands.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(watcherScript, "{{if .State.Health") || strings.Contains(string(commands), "{{if .State.Health") {
		t.Error("use index .State \"Health\"")
	}
}

// A Docker that does not answer is not the fault of the release.
func TestWatchDockerDoesNotAnswer(t *testing.T) {
	dir := deployed(t, testApp())
	t.Setenv("FAIL_INSPECT", "yes")

	runWatcher(t, dir)

	checkFiles(t, dir, map[string]string{"current": "2\n", "result": "ok\n"})
	if log := contents(t, dir+"/apps/shop/watch.log"); !strings.Contains(log, "warning: could not check the containers of this release\n") {
		t.Errorf("got log %q, want a warning", log)
	}
}
