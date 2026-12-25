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

func TestInit(t *testing.T) {
	const want = "Connecting to deploy@203.0.113.10...\nConnected.\n"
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
			fakeSSH(t, "")

			out, err := run(t, tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			if out != want {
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
	if strings.Contains(out, "Connected.") {
		t.Errorf("got %q, want no success message", out)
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
