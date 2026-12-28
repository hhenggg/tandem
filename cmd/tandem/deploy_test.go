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

// deployServer is a fake ssh script. The deploy script must be for the wanted
// release. The script that follows the watcher reads watch.log, and the next one
// reads how it ended. The other script asks for the live and the last release.
func deployServer(numbers, release, result string) string {
	return `case "$(cat)" in
*"say 'Starting release ` + release + `."*) echo 'Starting release ` + release + `.' ;;
*"say 'Starting release "*) echo 'wrong release' >&2; exit 1 ;;
*watch.log*) echo 'from the watcher' ;;
*/result*) echo '` + result + `' ;;
*) echo '` + numbers + `' ;;
esac
`
}

const watching = "Watching it for 5m0s. Ctrl+C is safe, the server goes on by itself...\n"

func TestDeploy(t *testing.T) {
	for _, tt := range []struct {
		name, settings, numbers, release, watching string
	}{
		{"first", "", "0 0", "1", ""},
		{"second", "", "1 1", "2", watching},
		{"after a rollback", "", "3 5", "6", watching},
		{"no bake", "  bake: 0s\n", "1 1", "2", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "other.yml", strings.Replace(deployCompose, "services:", tt.settings+"services:", 1))
			fakeSSH(t, deployServer(tt.numbers, tt.release, "ok"))

			out, err := run(t, "deploy", "-f", "other.yml")
			if err != nil {
				t.Fatal(err)
			}
			want := connectingDeploy + "Starting release " + tt.release + ".\n" +
				"Release " + tt.release + " of shop is live.\n" + deployURLs + tt.watching + "from the watcher\n"
			if out != want {
				t.Errorf("got %q, want %q", out, want)
			}
		})
	}
}

func TestDeployRolledBack(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", deployCompose)
	fakeSSH(t, deployServer("1 1", "2", "rolled back: api restarted"))

	out, err := run(t, "deploy")
	if want := "release 2 was rolled back: api restarted"; err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
	if !strings.HasSuffix(out, watching+"from the watcher\n") {
		t.Errorf("got %q, want the lines of the watcher", out)
	}
}

func TestDeployOnlyData(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose+"services:\n  db: {image: a, x-tandem: {role: stateful}}\n")
	// The script that runs compose prints nothing, the other one the numbers.
	fakeSSH(t, `case "$(cat)" in
*compose*) ;;
*) echo '0 0' ;;
esac
`)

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
*) echo '0 0' ;;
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

// liveFile is the route file of release 1, in which web has the domain.
func liveFile(domain string) string {
	return `http:
  routers:
    shop-1-web: {rule: Host(` + "`" + domain + "`" + `), service: shop-1-web}
  services:
    shop-1-web: {loadBalancer: {servers: [{url: "http://shop-1-web:80"}]}}`
}

func TestDeployCanary(t *testing.T) {
	const (
		starting = "Starting release 2.\n"
		steps    = "Release 2 is ready. It gets the traffic in steps: 10%, 50%, 100%, each watched for 5m0s.\n"
		noCanary = "No canary: the live release has none of these domains, so all traffic switches at once.\n"
		live     = "Release 2 of shop is live.\n"
		safe     = "Ctrl+C is safe, the server goes on by itself...\n"
	)
	for _, tt := range []struct {
		name, numbers, release, want string
	}{
		{"steps", "1 1\n" + liveFile("b.example.com"), "2",
			starting + steps + deployURLs + safe},
		{"no shared domain", "1 1\n" + liveFile("old.example.com"), "2",
			noCanary + starting + live + deployURLs + watching},
		{"first release", "0 0", "1",
			"Starting release 1.\nRelease 1 of shop is live.\n" + deployURLs},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFile(t, "compose.yaml", strings.Replace(deployCompose, "services:", "  canary: [10%, 50%]\nservices:", 1))
			fakeSSH(t, deployServer(tt.numbers, tt.release, "ok"))

			out, err := run(t, "deploy")
			if err != nil {
				t.Fatal(err)
			}
			if want := connectingDeploy + tt.want + "from the watcher\n"; out != want {
				t.Errorf("got %q, want %q", out, want)
			}
		})
	}
}
