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
	t.Setenv("PATH", dir)
	return ran
}

// readyServer is a fake ssh script for a server that has Docker.
const readyServer = "echo 'system ubuntu'\necho 'docker 29.9.3'\n"

// newServer is a fake ssh script for a server that has no Docker until the
// install script, which is the one with apt-get, has run.
const newServer = `case "$*" in
*apt-get*) : > "$FAKE_INSTALLED" ;;
*)
	echo 'system ubuntu'
	if [ -f "$FAKE_INSTALLED" ]; then echo 'docker 29.9.3'; fi ;;
esac
`

const (
	connecting = "Connecting to deploy@203.0.113.10...\n"
	installing = "Docker is not installed. Installing it, which can take a few minutes...\n"
	isReady    = "The server is ready: Docker 29.9.3, and ports 80 and 443 are free.\n"
)

// fakeInstall sets where newServer notes that Docker was installed, and returns
// that file.
func fakeInstall(t *testing.T) string {
	t.Helper()
	installed := filepath.Join(t.TempDir(), "installed")
	t.Setenv("FAKE_INSTALLED", installed)
	return installed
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
			writeFile(t, tt.file, validCompose)
			fakeSSH(t, readyServer)

			out, err := run(t, tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			if want := connecting + isReady; out != want {
				t.Errorf("got %q, want %q", out, want)
			}
		})
	}
}

func TestInitCannotConnect(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose)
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
	writeFile(t, "compose.yaml", validCompose)
	fakeInstall(t)
	fakeSSH(t, newServer)

	out, err := run(t, "init")
	if err != nil {
		t.Fatal(err)
	}
	if want := connecting + installing + isReady; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestInitBusyPortInstallsNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose)
	installed := fakeInstall(t)
	fakeSSH(t, newServer+"echo 'LISTEN 0 4096 0.0.0.0:80 0.0.0.0:*'\n")

	_, err := run(t, "init")
	if err == nil || !strings.Contains(err.Error(), "port 80 is already used") {
		t.Errorf("got error %v, want the busy port", err)
	}
	if _, err := os.Stat(installed); !os.IsNotExist(err) {
		t.Errorf("got %v, want Docker never installed", err)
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
			writeFile(t, "compose.yaml", validCompose)
			fakeSSH(t, `case "$*" in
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
		{"bad setting", validCompose + "  sever: x\n"},
		{"rejected by Docker", validCompose + "services:\n  web: {image: a, prots: 1}\n"},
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
