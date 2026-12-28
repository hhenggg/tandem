package server

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLiveReleaseRoutes(t *testing.T) {
	dir := fakeServer(t)
	for _, want := range []string{"old routes\n", ""} {
		if want == "" {
			if err := os.Remove(dir + "/traefik/routes/shop.yml"); err != nil {
				t.Fatal(err)
			}
		}
		current, last, routes, err := LiveRelease("my-server", "shop")
		if err != nil || current != 1 || last != 1 || string(routes) != want || (want == "") != (routes == nil) {
			t.Errorf("got %d, %d, %q and error %v, want routes %q", current, last, routes, err, want)
		}
	}
}

// twoReleases is a fake server on which release 3 is live and release 4 runs
// next to it, with the given files too.
func twoReleases(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := fakeServer(t)
	// Each project has other containers.
	bin := strings.Split(os.Getenv("PATH"), ":")[0]
	docker := `#!/bin/sh
echo "docker $*" >> "$FAKE_LOG"
all="$*"
case "$all" in
"ps -aq "*) echo "id-${all##*project=}" ;;
*id-shop-data) echo 'service db running ' ;;
"inspect "*) printf '%s\n' 'service web running healthy' 'service api running healthy' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(docker), 0o700); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{"current": "3", "last": "4", "previous": "3", "release-3.yaml": "name: shop-3", "release-4.yaml": "name: shop-4"}
	for name, content := range files {
		all[name] = content
	}
	for name, content := range all {
		writeTestFile(t, dir+"/apps/shop/"+name, content+"\n")
	}
	return dir
}

func TestStatusCanary(t *testing.T) {
	until := strconv.FormatInt(time.Date(2026, 12, 25, 13, 45, 14, 0, time.UTC).Unix(), 10)
	const (
		live = "Release 3 of shop is live.\n"
		both = `
RELEASE  SERVICE  STATE
3        api      running (healthy)
3        web      running (healthy)
4        api      running (healthy)
4        web      running (healthy)
data     db       running
`
		services = `
SERVICE  STATE
api      running (healthy)
db       running
web      running (healthy)
`
	)
	for _, tt := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"first step", map[string]string{"canary": "4 10 50", "watching": until},
			live + "Release 4 gets 10% of the traffic until 13:45:14 UTC, then 50%.\n" + both},
		{"last step before all", map[string]string{"canary": "4 50 100", "watching": until},
			live + "Release 4 gets 50% of the traffic until 13:45:14 UTC, then 100%.\n" + both},
		{"not watched", map[string]string{"canary": "4 10 50"},
			live + "Release 4 gets 10% of the traffic, then 50%.\n" + both},
		{"rolling back", map[string]string{"canary": "4 10 50", "watching": until, "rolling-back": "api restarted"},
			live + "Release 4 gets 10% of the traffic, and is being rolled back.\n" + both},
		{"switching to all", map[string]string{"canary": "4 100", "watching": until},
			live + "Release 4 is getting all the traffic.\n" + both},
		{"switched to all", map[string]string{"canary": "4 100", "current": "4", "watching": until},
			"Release 4 of shop is live, and is being watched until 13:45:14 UTC.\nRelease 3 is kept for a rollback.\n" + services},
		{"before the first step", map[string]string{"watching": until},
			live + "Release 4 is starting, it gets no traffic yet.\n" + both},
		{"going back, canary file gone", map[string]string{"watching": until, "rolling-back": "api restarted"},
			"Release 3 of shop is live, and is being rolled back.\nRelease 3 is kept for a rollback.\n" + services},
		{"after a rollback", map[string]string{},
			live + "Release 3 is kept for a rollback.\n" + services},
	} {
		t.Run(tt.name, func(t *testing.T) {
			twoReleases(t, tt.files)

			var out bytes.Buffer
			if err := Status("my-server", "shop", &out); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("got %q, want %q", out.String(), tt.want)
			}
		})
	}
}

func TestLogsCanary(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"during a step":         {"canary": "4 10 50"},
		"before the first step": {"watching": "2000"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := twoReleases(t, files)

			for _, canary := range []bool{true, false} {
				if err := Logs("my-server", "shop", LogOptions{Canary: canary, Tail: 100}, &bytes.Buffer{}); err != nil {
					t.Fatal(err)
				}
			}
			checkOrder(t, contents(t, dir+"/LOG"), []string{"release-4.yaml logs", "release-3.yaml logs"}, nil)
		})
	}
}

func TestLogsWithoutCanary(t *testing.T) {
	twoReleases(t, nil)

	for app, want := range map[string]string{
		"shop": "there is no canary release of shop right now",
		"blog": "blog is not deployed on this server",
	} {
		err := Logs("my-server", app, LogOptions{Canary: true}, &bytes.Buffer{})
		if err == nil || err.Error() != want {
			t.Errorf("got error %v, want %q", err, want)
		}
	}
}
