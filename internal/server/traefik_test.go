package server

import (
	"context"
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
