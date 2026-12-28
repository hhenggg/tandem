package server

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// runJudge runs the judge on the files old, start, before and now, with the
// variables of the watcher and vars.
func runJudge(t *testing.T, dir, services string, files map[string]string, vars ...string) string {
	t.Helper()
	args := []string{"-v", "new=shop-2-", "-v", "old=shop-1-", "-v", "services=" + services,
		"-v", "min=20", "-v", "fail=5", "-v", "instant=10", "-v", "latency=1.5"}
	for _, v := range vars {
		args = append(args, "-v", v)
	}
	args = append(args, judgeProgram)
	for _, part := range []string{"old", "start", "before", "now"} {
		writeTestFile(t, dir+"/"+part, files[part])
		args = append(args, "part="+part, dir+"/"+part)
	}
	out, err := exec.Command("awk", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}

// serviceMetrics is metrics for a service with another name than web.
func serviceMetrics(name string, release, requests, failed int, le string) string {
	return strings.ReplaceAll(metrics(release, requests, failed, le), "-web@", "-"+name+"@")
}

var sharedVars = []string{"shared=1", "speed_min=100", "old_number=1"}

func TestJudgeShared(t *testing.T) {
	// both is what Traefik reports about the two releases of web.
	both := func(oldRequests, oldFailed int, oldLE string, requests, failed int, le string) string {
		return metrics(1, oldRequests, oldFailed, oldLE) + metrics(2, requests, failed, le)
	}
	slow := "bad web web: slow, 95% of requests took up to 975 ms, 242 ms in release 1\n"
	tests := []struct {
		name               string
		start, before, now string
		want               string
	}{
		{"one request too few", "", "", both(200, 0, "0.1", 19, 19, "0.1"), "few web\n"},
		{"exactly min", "", "", both(200, 0, "0.1", 20, 1, "0.1"), "good web speed-not-judged\n"},
		{"errors name the old rate", "", "", both(500, 1, "0.1", 240, 30, "0.1"),
			"instant web web: 12.5% of 240 requests failed (release 1: 0.2%)\n"},
		{"old rate since the last check", "", both(100, 50, "0.1", 100, 0, "0.1"), both(200, 51, "0.1", 200, 6, "0.1"),
			"bad web web: 6.0% of 100 requests failed (release 1: 1.0%)\n"},
		{"old had no requests", "", both(100, 50, "0.1", 0, 0, "0.1"), both(100, 50, "0.1", 100, 6, "0.1"),
			"bad web web: 6.0% of 100 requests failed\n"},
		{"only in the new release", "", "", metrics(2, 100, 6, "0.1"), "bad web web: 6.0% of 100 requests failed\n"},
		{"new service is good", "", "", metrics(2, 500, 0, "1"), "good web speed-not-judged\n"},
		{"exactly speed_min", "", "", both(100, 0, "0.25", 100, 0, "1"), slow},
		{"new below speed_min", "", "", both(100, 0, "0.25", 99, 0, "1"), "good web speed-not-judged\n"},
		{"old below speed_min", "", "", both(99, 0, "0.25", 100, 0, "1"), "good web speed-not-judged\n"},
		{"as fast", "", "", both(100, 0, "1", 100, 0, "1"), "good web\n"},
		// The last check alone has too few for speed, the step as a whole enough.
		{"speed since the start", both(1000, 0, "0.1", 1000, 0, "0.1"),
			both(1000, 0, "0.1", 1000, 0, "0.1") + both(80, 0, "0.1", 80, 0, "1"),
			both(1000, 0, "0.1", 1000, 0, "0.1") + both(100, 0, "0.1", 100, 0, "1"),
			"bad web web: slow, 95% of requests took up to 975 ms, 95 ms in release 1\n"},
		{"too few since the start", both(1000, 0, "0.1", 1000, 0, "0.1"), "",
			both(1000, 0, "0.1", 1000, 0, "0.1") + both(99, 0, "0.1", 100, 0, "1"), "good web speed-not-judged\n"},
		{"new restarted", both(0, 0, "0.1", 500, 0, "0.1"), both(0, 0, "0.1", 500, 0, "0.1"),
			both(100, 0, "0.25", 100, 0, "1"), "reset - \n" + slow},
		{"old restarted", both(500, 0, "0.1", 0, 0, "0.1"), both(500, 0, "0.1", 5, 0, "0.1"),
			both(100, 0, "0.25", 100, 0, "1"), "reset - \n" + slow},
		{"lower than the start only", both(500, 0, "0.1", 500, 0, "0.1"), "",
			both(100, 0, "0.25", 100, 0, "1"), "reset - \n" + slow},
		{"restarted and few", "", both(500, 0, "0.1", 500, 0, "0.1"), both(5, 0, "0.1", 5, 0, "0.1"),
			"reset - \nfew web\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"start": tt.start, "before": tt.before, "now": tt.now}
			if got := runJudge(t, t.TempDir(), "web", files, sharedVars...); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestJudgeWithoutNewVariables(t *testing.T) {
	files := map[string]string{
		"old":   metrics(1, 100, 0, "0.25"),
		"start": metrics(2, 900, 0, "0.1"),
		"now":   metrics(1, 100, 50, "0.25") + metrics(2, 100, 0, "1"),
	}
	want := "bad web web: slow, 95% of requests took up to 975 ms, 242 ms before\n"
	if got := runJudge(t, t.TempDir(), "web", files); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestJudgeSharedServices(t *testing.T) {
	now := serviceMetrics("web", 1, 100, 0, "0.1") + serviceMetrics("web-admin", 1, 100, 10, "0.1") + serviceMetrics("my_api", 1, 500, 0, "0.1") +
		serviceMetrics("web", 2, 100, 0, "0.1") + serviceMetrics("web-admin", 2, 100, 20, "0.1") + serviceMetrics("my_api", 2, 5, 0, "0.1")
	before := serviceMetrics("my_api", 1, 900, 0, "0.1")

	got := runJudge(t, t.TempDir(), "web web-admin my_api", map[string]string{"before": before, "now": now}, sharedVars...)

	// One reset, also when the service that went down comes last.
	want := "reset - \ngood web\ninstant web-admin web-admin: 20.0% of 100 requests failed (release 1: 10.0%)\nfew my_api\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// judgeNext is one check that writes what the next one starts from.
func judgeNext(t *testing.T, dir, services, before, now string, vars ...string) (string, string) {
	t.Helper()
	out := runJudge(t, dir, services, map[string]string{"before": before, "now": now},
		append([]string{"next_file=" + dir + "/next"}, vars...)...)
	return out, contents(t, dir+"/next")
}

func TestJudgeAddsUp(t *testing.T) {
	for name, vars := range map[string][]string{"after the switch": nil, "shared": sharedVars} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			before := metrics(1, 100, 0, "0.1") + metrics(2, 100, 0, "0.1")
			for _, requests := range []int{108, 115} {
				out, next := judgeNext(t, dir, "web", before,
					metrics(1, 2*requests, 0, "0.1")+metrics(2, requests, 2, "0.1"), vars...)
				if out != "few web\n" {
					t.Fatalf("got %q, want few", out)
				}
				for _, line := range strings.Split(strings.TrimSpace(before), "\n") {
					if !strings.Contains(next, line+"\n") {
						t.Fatalf("next %q lacks %q", next, line)
					}
				}
				if strings.Count(next, "\n") != strings.Count(before, "\n") {
					t.Fatalf("got next %q, want %q", next, before)
				}
				before = next
			}

			now := metrics(1, 300, 0, "0.1") + metrics(2, 120, 2, "0.1")
			out, next := judgeNext(t, dir, "web", before, now, vars...)

			want := "bad web web: 10.0% of 20 requests failed\n"
			if vars != nil {
				want = "bad web web: 10.0% of 20 requests failed (release 1: 0.0%)\n"
			}
			if out != want {
				t.Errorf("got %q, want %q", out, want)
			}
			if strings.Count(next, "\n") != strings.Count(now, "\n") {
				t.Errorf("got next %q, want %q", next, now)
			}
		})
	}
}

func TestJudgeRestartWhileAddingUp(t *testing.T) {
	for name, vars := range map[string][]string{"after the switch": nil, "shared": sharedVars} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			before := metrics(1, 500, 0, "0.1") + metrics(2, 500, 0, "0.1")

			_, next := judgeNext(t, dir, "web", before, metrics(2, 12, 0, "0.1"), vars...)
			if next != "" {
				t.Fatalf("got next %q, want nothing", next)
			}
			out, _ := judgeNext(t, dir, "web", next, metrics(2, 24, 0, "0.1"), vars...)

			if want := "good web speed-not-judged\n"; out != want {
				t.Errorf("got %q, want %q", out, want)
			}
		})
	}
}

// After the switch the old release is not routed any more. Its counters going
// away is no restart, so the starting point must stay.
func TestJudgeOldCountersGone(t *testing.T) {
	dir := t.TempDir()
	before := metrics(2, 500, 0, "0.1")

	_, next := judgeNext(t, dir, "web", before+metrics(1, 500, 0, "0.1"), metrics(2, 505, 0, "0.1"))

	if strings.Count(next, "\n") != 2*strings.Count(before, "\n") {
		t.Errorf("got next %q, want the lines of before", next)
	}
}

func TestJudgeNextFile(t *testing.T) {
	dir := t.TempDir()
	// web is few, web-admin is not, and gone is not routed.
	before := serviceMetrics("web", 1, 10, 0, "0.1") + serviceMetrics("web", 2, 10, 0, "0.1") +
		serviceMetrics("web-admin", 1, 10, 0, "0.1") + serviceMetrics("web-admin", 2, 10, 0, "0.1") + serviceMetrics("gone", 2, 10, 0, "0.1")
	web := serviceMetrics("web", 1, 15, 0, "0.1") + serviceMetrics("web", 2, 15, 0, "0.1")
	admin := serviceMetrics("web-admin", 1, 50, 0, "0.1") + serviceMetrics("web-admin", 2, 50, 0, "0.1")

	_, next := judgeNext(t, dir, "web web-admin", before, web+admin+"other_total 1\n", sharedVars...)

	want := serviceMetrics("web", 1, 10, 0, "0.1") + serviceMetrics("web", 2, 10, 0, "0.1") + admin
	// The order of the lines does not matter, and metrics() does not fix it.
	sorted := func(text string) string {
		lines := strings.Split(text, "\n")
		slices.Sort(lines)
		return strings.Join(lines, "\n")
	}
	if sorted(next) != sorted(want) {
		t.Errorf("got next %q, want %q", next, want)
	}

	if _, next := judgeNext(t, dir, "web", "", "", sharedVars...); next != "" {
		t.Errorf("got next %q, want an empty file", next)
	}
}
