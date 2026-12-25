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

const (
	connectingDeploy = "Connecting to deploy@203.0.113.10...\n"
	deployURLs       = "https://a.example.com\nhttps://b.example.com\nhttps://c.example.com\n"
)

// deployServer is a fake ssh script. The deploy script is the one that runs
// compose, and it must be for the wanted release. The other script asks for the
// live release, and gets current.
func deployServer(current, release string) string {
	return `case "$(cat)" in
*"say 'Starting release ` + release + `."*) echo 'Starting release ` + release + `.' ;;
*compose*) echo 'wrong release' >&2; exit 1 ;;
*) echo '` + current + `' ;;
esac
`
}

func TestDeploy(t *testing.T) {
	for _, tt := range []struct{ name, current, release string }{
		{"first", "", "1"},
		{"second", "1", "2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "other.yml", deployCompose)
			fakeSSH(t, deployServer(tt.current, tt.release))

			out, err := run(t, "deploy", "-f", "other.yml")
			if err != nil {
				t.Fatal(err)
			}
			want := connectingDeploy + "Starting release " + tt.release + ".\n" +
				"Release " + tt.release + " of shop is live.\n" + deployURLs
			if out != want {
				t.Errorf("got %q, want %q", out, want)
			}
		})
	}
}

func TestDeployOnlyData(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose+"services:\n  db: {image: a, x-tandem: {role: stateful}}\n")
	fakeSSH(t, "")

	out, err := run(t, "deploy")
	if err != nil {
		t.Fatal(err)
	}
	if want := connectingDeploy + "The data services of shop are running.\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestDeployFails(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", deployCompose)
	fakeSSH(t, `case "$(cat)" in
*compose*) echo 'Traefik is not running, run tandem init first' >&2; exit 1 ;;
esac
`)

	out, err := run(t, "deploy")
	want := "command failed on deploy@203.0.113.10:\nTraefik is not running, run tandem init first"
	if err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
	if out != connectingDeploy {
		t.Errorf("got %q, want no success message", out)
	}
}

func TestDeployBadFile(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose+"services:\n  web: {image: a, prots: 1}\n")
	ran := fakeSSH(t, "")

	if _, err := run(t, "deploy"); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Errorf("got %v, want ssh never run", err)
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
