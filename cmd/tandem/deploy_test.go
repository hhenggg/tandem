package main

import (
	"os"
	"strings"
	"testing"
)

const deployCompose = validCompose + `services:
  web:
    image: a
    x-tandem: {route: b.example.com, port: 80, health_path: /}
  api:
    image: a
    x-tandem: {route: c.example.com, port: 80, health_path: /}
  admin:
    image: a
    x-tandem: {route: a.example.com, port: 80, health_path: /}
  db: {image: a, x-tandem: {role: stateful}}
`

const deploying = "Connecting to deploy@203.0.113.10...\nStarting release 1. This can take a few minutes...\n"

func TestDeploy(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "other.yml", deployCompose)
	fakeSSH(t, "")

	out, err := run(t, "deploy", "-f", "other.yml")
	if err != nil {
		t.Fatal(err)
	}
	want := deploying + "Release 1 of shop is running.\n" +
		"https://a.example.com\nhttps://b.example.com\nhttps://c.example.com\n"
	if out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestDeployFails(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", deployCompose)
	fakeSSH(t, "echo 'Traefik is not running, run tandem init first' >&2\nexit 1\n")

	out, err := run(t, "deploy")
	want := "command failed on deploy@203.0.113.10:\nTraefik is not running, run tandem init first"
	if err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
	if out != deploying {
		t.Errorf("got %q, want no success message", out)
	}
}

func TestDeployNothing(t *testing.T) {
	for name, content := range map[string]string{
		"no services":   validCompose,
		"only profiles": validCompose + "services:\n  web: {image: a, profiles: [debug]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "compose.yaml", content)
			ran := fakeSSH(t, "")

			out, err := run(t, "deploy")
			want := "no services found, there is nothing to deploy"
			if err == nil || err.Error() != want {
				t.Errorf("got error %v, want %q", err, want)
			}
			if _, err := os.Stat(ran); !os.IsNotExist(err) || strings.Contains(out, "Connecting") {
				t.Errorf("got %q and %v, want ssh never run", out, err)
			}
		})
	}
}
