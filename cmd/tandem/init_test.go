package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSSH puts a shell script named ssh on the PATH instead of the real one. It
// returns a file that exists once the script has run.
func fakeSSH(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	t.Setenv("FAKE_RAN", ran)
	writeFile(t, filepath.Join(dir, "ssh"), "#!/bin/sh\n: > \"$FAKE_RAN\"\n"+script)
	if err := os.Chmod(filepath.Join(dir, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin") // for commands such as cat
	return ran
}

// readyServer is a fake ssh script for a server that has Docker.
const readyServer = "echo 'system ubuntu'\necho 'docker 29.9.3'\n"

// newServer is a fake ssh script for a server that has no Docker until it is
// installed. It tells the three scripts apart by a word in them, and notes each
// one in the FAKE_LOG file.
const newServer = `case "$(cat)" in
*apt-get*) echo install >> "$FAKE_LOG" ;;
*'up -d'*) echo traefik >> "$FAKE_LOG" ;;
*)
	echo check >> "$FAKE_LOG"
	echo 'system ubuntu'
	# The log has an install line once Docker is installed.
	while read -r step; do
		if [ "$step" = install ]; then echo 'docker 29.9.3'; fi
	done < "$FAKE_LOG" ;;
esac
`

// initCompose has what init needs on top of validate.
const initCompose = validCompose + "  tls_email: you@example.com\n"

const (
	connecting = "Connecting to deploy@203.0.113.10...\n"
	installing = "Docker is not installed. Installing it, which can take a few minutes...\n"
	starting   = "Making sure Traefik is running...\n"
	isReady    = "The server is ready: Docker 29.9.3 and Traefik are running.\n"
)

// fakeLog sets where newServer notes its steps. The returned function reads
// them.
func fakeLog(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log")
	t.Setenv("FAKE_LOG", path)
	return func() string {
		t.Helper()
		steps, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(steps)
	}
}

func TestInit(t *testing.T) {
	for _, tt := range []struct {
		file string
		args []string
	}{
		{"compose.yaml", []string{"init"}},
		{"other.yml", []string{"init", "-f", "other.yml"}},
	} {
		t.Run(tt.file, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, tt.file, initCompose)
			fakeSSH(t, readyServer)

			out, err := run(t, tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			if want := connecting + starting + isReady; out != want {
				t.Errorf("got %q, want %q", out, want)
			}
		})
	}
}

func TestInitNeedsTLSEmail(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose)
	ran := fakeSSH(t, readyServer)

	out, err := run(t, "init")
	want := "no tls_email config found in x-tandem, it is needed for HTTPS certificates"
	if err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
	if out != "" {
		t.Errorf("got %q, want no output", out)
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Errorf("got %v, want ssh never run", err)
	}
}

func TestInitCannotConnect(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", initCompose)
	fakeSSH(t, "echo 'Permission denied (publickey).' >&2\nexit 255\n")

	out, err := run(t, "init")
	want := "cannot connect to deploy@203.0.113.10: the server did not accept your key"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got error %v, want %q", err, want)
	}
	if out != connecting {
		t.Errorf("got %q, want no success message", out)
	}
}

func TestInitInstallsDocker(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", initCompose)
	steps := fakeLog(t)
	fakeSSH(t, newServer)

	out, err := run(t, "init")
	if err != nil {
		t.Fatal(err)
	}
	if want := connecting + installing + starting + isReady; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	if got, want := steps(), "check\ninstall\ncheck\ntraefik\n"; got != want {
		t.Errorf("got steps %q, want %q", got, want)
	}
}

func TestInitBusyPortStopsAfterCheck(t *testing.T) {
	const busy = "echo 'LISTEN 0 4096 0.0.0.0:80 0.0.0.0:*'\n"
	for _, tt := range []struct {
		name   string
		script string
	}{
		{"without Docker", newServer + busy},
		{"with Docker", `echo check >> "$FAKE_LOG"` + "\n" + readyServer + busy},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "compose.yaml", initCompose)
			steps := fakeLog(t)
			fakeSSH(t, tt.script)

			_, err := run(t, "init")
			if err == nil || !strings.Contains(err.Error(), "port 80 is already used") {
				t.Errorf("got error %v, want the busy port", err)
			}
			if got := steps(); got != "check\n" {
				t.Errorf("got steps %q, want only the check", got)
			}
		})
	}
}

func TestInitTraefikFails(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", initCompose)
	fakeSSH(t, `case "$(cat)" in
*'up -d'*) echo 'container tandem-traefik is unhealthy' >&2; exit 1 ;;
*) `+readyServer+` ;;
esac
`)

	out, err := run(t, "init")
	if err == nil || !strings.Contains(err.Error(), "container tandem-traefik is unhealthy") {
		t.Errorf("got error %v, want Traefik's error", err)
	}
	if want := connecting + starting; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestInitInstallFails(t *testing.T) {
	tests := []struct {
		name    string
		install string // what the install script does
		want    string
	}{
		{"error", "echo 'E: Unable to locate package docker-ce' >&2; exit 100", "E: Unable to locate package docker-ce"},
		{"no Docker afterwards", "exit 0", "docker is still not found after installing it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "compose.yaml", initCompose)
			fakeSSH(t, `case "$(cat)" in
*apt-get*) `+tt.install+` ;;
*) echo 'system ubuntu' ;;
esac
`)

			out, err := run(t, "init")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want %q", err, tt.want)
			}
			if want := connecting + installing; out != want {
				t.Errorf("got %q, want %q", out, want)
			}
		})
	}
}

func TestInitBadComposeFile(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{"bad setting", initCompose + "  sever: x\n"},
		{"rejected by Docker", initCompose + "services:\n  web: {image: a, prots: 1}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "compose.yaml", tt.content)
			ran := fakeSSH(t, "")

			if _, err := run(t, "init"); err == nil {
				t.Fatal("expected an error")
			}
			if _, err := os.Stat(ran); !os.IsNotExist(err) {
				t.Errorf("got %v, want ssh never run", err)
			}
		})
	}
}
