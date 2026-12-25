package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhenggg/tandem/internal/config"
)

// testApp has a database, one route and made-up secrets.
func testApp() App {
	return App{
		Name:        "shop",
		Release:     "1",
		Data:        []byte("name: shop-data\n# fake-db-secret\n"),
		ReleaseFile: []byte("name: shop-1\n# fake-web-secret\n"),
		Links:       []config.Link{{Service: "db", Network: "shop-1_default", Names: []string{"db", "sql"}}},
		Routes:      []Route{{Service: "web", Domain: "app.example.com", Port: 3000, HealthPath: "/it's ok; reboot"}},
	}
}

// checkShell fails the test when script lacks a wanted text, has an unwanted
// one, or is not valid for sh.
func checkShell(t *testing.T, script string, want, unwanted []string) {
	t.Helper()
	for _, text := range want {
		if !strings.Contains(script, text) {
			t.Errorf("script is missing %q:\n%s", text, script)
		}
	}
	for _, text := range unwanted {
		if strings.Contains(script, text) {
			t.Errorf("script should not contain %q:\n%s", text, script)
		}
	}
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader("main() {\n" + script + "\n}\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("sh -n: %v: %s", err, out)
	}
}

func TestDeployScript(t *testing.T) {
	noData := testApp()
	noData.Data, noData.Links = nil, nil
	noRoutes := testApp()
	noRoutes.Routes = nil
	onlyData := testApp()
	onlyData.ReleaseFile, onlyData.Links, onlyData.Routes = nil, nil, nil

	const route = "run mv '/var/lib/tandem/traefik/routes/shop.yml.tmp' '/var/lib/tandem/traefik/routes/shop.yml'"
	const noRoute = "run rm -f '/var/lib/tandem/traefik/routes/shop.yml'\n"
	tests := []struct {
		name     string
		app      App
		want     []string
		unwanted []string
	}{
		{"all", testApp(), []string{
			"run install -d -m 700 '/var/lib/tandem/apps/shop'\numask 077\n",
			"run chmod 600 '/var/lib/tandem/apps/shop/data.yaml.tmp'",
			"run chmod 600 '/var/lib/tandem/apps/shop/release-1.yaml.tmp'",
			"create --pull always --remove-orphans || fail",
			"join --alias 'db' --alias 'sql' 'shop-1_default' \"$id\" || fail",
			"join 'shop-1_tandem-edge' tandem-traefik || fail",
			`--header 'Host: app.example.com' 'http://shop-1-web:3000/it'\''s ok; reboot'`,
			`'service web: no good answer from /it'\''s ok; reboot after 2 minutes'`,
			route,
		}, []string{noRoute}},
		{"no data file", noData, []string{route}, []string{"data.yaml", "join --alias"}},
		{"no routes", noRoutes, []string{noRoute}, []string{"tandem-edge", "wget", route}},
		{"only data", onlyData, []string{"data.yaml' up -d", noRoute}, []string{"release-1.yaml", "fail"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script, err := deployScript(tt.app)
			if err != nil {
				t.Fatal(err)
			}
			checkShell(t, script, tt.want, tt.unwanted)
		})
	}
}

func TestDeployRefusesTheEndWord(t *testing.T) {
	app := testApp()
	app.ReleaseFile = []byte("a: |\nTANDEM_END_OF_FILE\nreboot\n")

	want := "the compose file cannot have a line TANDEM_END_OF_FILE"
	if err := Deploy("my-server", app); err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
}

func TestDeploySendsSecretsOnlyThroughStdin(t *testing.T) {
	args := filepath.Join(t.TempDir(), "args")
	stdin := filepath.Join(t.TempDir(), "stdin")
	t.Setenv("FAKE_ARGS", args)
	t.Setenv("FAKE_STDIN", stdin)
	fakeSSH(t, `printf '%s\n' "$@" > "$FAKE_ARGS"
cat > "$FAKE_STDIN"
`)

	if err := Deploy("my-server", testApp()); err != nil {
		t.Fatal(err)
	}
	gotArgs, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}
	gotStdin, err := os.ReadFile(stdin)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"fake-db-secret", "fake-web-secret"} {
		if strings.Contains(string(gotArgs), secret) || !strings.Contains(string(gotStdin), secret) {
			t.Errorf("got %q in the arguments, or not in stdin", secret)
		}
	}
}

func TestRouteFile(t *testing.T) {
	got, err := routeFile(testApp())
	if err != nil {
		t.Fatal(err)
	}
	want := `http:
    routers:
        shop-1-web:
            entryPoints:
                - websecure
            rule: Host(` + "`app.example.com`" + `)
            service: shop-1-web
    services:
        shop-1-web:
            loadBalancer:
                servers:
                    - url: http://shop-1-web:3000
`
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The join function ignores only a container that is on the network already.
func TestJoin(t *testing.T) {
	tests := []struct {
		name   string
		answer string // of docker
		wantOK bool
	}{
		{"joined", "exit 0", true},
		{"joined already", "echo 'endpoint with name a already exists in network b'; exit 1", true},
		{"other error", "echo 'network b not found'; exit 1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := "set -e\nrun() { " + tt.answer + "; }\n" + joinFunction + "join b a\n"
			out, err := exec.Command("sh", "-c", script).CombinedOutput()
			if (err == nil) != tt.wantOK {
				t.Errorf("got error %v and output %q", err, out)
			}
		})
	}
}
