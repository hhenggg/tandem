package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const dailyCompose = validCompose + `services:
  web: {image: a}
  db: {image: a, x-tandem: {role: stateful}}
`

func TestDailyCommands(t *testing.T) {
	const (
		releaseLogs = `file="$folder/release-`
		dataLogs    = `file="$folder/data.yaml"`
	)
	for _, tt := range []struct {
		args   []string
		server string // what the server prints
		want   string
		script []string // parts of the script that was sent
	}{
		{[]string{"rollback"}, "Release 1 is live again.", connectingDeploy + "Release 1 is live again.\n",
			[]string{`watch.sh" rollback`}},
		{[]string{"status"}, "release 2", "Release 2 of shop is live.\n\nSERVICE  STATE\n", nil},
		{[]string{"history"}, "release 1 live", "release 1 live\n", []string{"/history"}},
		{[]string{"logs"}, "hello", "hello\n", []string{releaseLogs, "--tail 100 2>&1"}},
		{[]string{"logs", "web", "--follow", "--tail", "5"}, "hello", "hello\n",
			[]string{releaseLogs, "--tail 5 --follow 'web'"}},
		{[]string{"logs", "db"}, "hello", "hello\n", []string{dataLogs, "--tail 100 'db'"}},
		{[]string{"logs", "web", "--canary"}, "hello", "hello\n",
			[]string{`file="$folder/release-$new.yaml"`, "there is no canary release of shop right now", "--tail 100 'web'"}},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "other.yml", dailyCompose)
			sent := filepath.Join(t.TempDir(), "sent")
			t.Setenv("FAKE_SENT", sent)
			fakeSSH(t, "cat > \"$FAKE_SENT\"\necho '"+tt.server+"'\n")

			out, err := run(t, append(tt.args, "-f", "other.yml")...)
			if err != nil {
				t.Fatal(err)
			}
			if out != tt.want {
				t.Errorf("got %q, want %q", out, tt.want)
			}
			script, err := os.ReadFile(sent)
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range append(tt.script, "app='shop'") {
				if !strings.Contains(string(script), part) {
					t.Errorf("the script is missing %q:\n%s", part, script)
				}
			}
		})
	}
}

func TestDailyCommandsFail(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"logs", "mail"}, `there is no service "mail" in the compose file`},
		{[]string{"logs", "--tail", "-1"}, "--tail must be 0 or more"},
		{[]string{"logs", "db", "--canary"}, "--canary does not work with db, as a data service is not part of a release"},
		{[]string{"status", "-f", "no.yml"}, "read compose file"},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "compose.yaml", dailyCompose)
			ran := fakeSSH(t, "")

			_, err := run(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want %q", err, tt.want)
			}
			if _, err := os.Stat(ran); !os.IsNotExist(err) {
				t.Errorf("got %v, want ssh never run", err)
			}
		})
	}
}
