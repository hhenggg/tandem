package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
)

// A typo in the embedded file would otherwise show up only on a real server.
func TestTraefikCompose(t *testing.T) {
	project, err := loader.LoadWithContext(context.Background(), types.ConfigDetails{
		WorkingDir:  t.TempDir(),
		ConfigFiles: []types.ConfigFile{{Filename: "traefik.yaml", Content: []byte(traefikCompose)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	edge := project.Services["traefik"].Networks["edge"]
	if edge == nil || edge.GatewayPriority != 100 {
		t.Errorf("got network %+v, want gw_priority 100", edge)
	}
	if !strings.HasSuffix(traefikCompose, "\n") {
		t.Error("the file must end with a newline")
	}
}

func TestStartTraefikSendsTheEmail(t *testing.T) {
	args := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_ARGS", args)
	fakeSSH(t, `cat > "$FAKE_ARGS"`)

	if err := StartTraefik("my-server", "you+tls@example.com"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "acme.email=you+tls@example.com\n") || strings.Contains(string(got), "TLS_EMAIL") {
		t.Errorf("got script %q, want the email in place of TLS_EMAIL", got)
	}
}

func TestStartTraefikJoinsAppNetworks(t *testing.T) {
	script := traefikScript("you@example.com")
	for _, want := range []string{
		"docker network ls -q --filter label=tandem.traefik)",
		`join "$network" tandem-traefik`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script is missing %q:\n%s", want, script)
		}
	}
}
