package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCompose(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "docker-compose.yml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad(t *testing.T) {
	path := writeCompose(t, `
x-tandem:
  app: shop
  server: deploy@203.0.113.10
services:
  web:
    image: shop:v2
`)

	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{App: "shop", Server: "deploy@203.0.113.10"}
	if *got != want {
		t.Errorf("got %+v, want %+v", *got, want)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantErr string
	}{
		{"missing file", filepath.Join(t.TempDir(), "nope.yml"), "read compose file"},
		{"broken YAML", writeCompose(t, "services: [web"), "parse"},
		{"empty file", writeCompose(t, ""), "no x-tandem block"},
		{"no x-tandem block", writeCompose(t, "services: {}"), "no x-tandem block"},
		{"no server", writeCompose(t, `
x-tandem:
  app: shop
`), "no server config"},
		{"no app", writeCompose(t, `
x-tandem:
  server: deploy@203.0.113.10
`), "no app"},
		{"misspelled setting", writeCompose(t, `
x-tandem:
  app: shop
  sever: deploy@203.0.113.10
`), `line 4: unknown setting "sever" in x-tandem`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.path)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("got error %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadReportsAllProblems(t *testing.T) {
	_, err := Load(writeCompose(t, "x-tandem: {}"))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"no server config", "no app"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("got error %q, want it to contain %q", err, want)
		}
	}
}

func TestLoadListsEveryProblemUnderOnePath(t *testing.T) {
	path := writeCompose(t, `
x-tandem:
  sever: deploy@203.0.113.10
  ap: shop
  app: shop
`)

	_, err := Load(path)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		`line 3: unknown setting "sever"`,
		`line 4: unknown setting "ap"`,
		"no server config",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("got error %q, want it to contain %q", err, want)
		}
	}
	if got := strings.Count(err.Error(), path); got != 1 {
		t.Errorf("got error %q, want the path once, not %d times", err, got)
	}
}

func TestLoadDoesNotCallUnreadSettingsMissing(t *testing.T) {
	tests := []struct {
		name    string
		app     string
		wantErr string
	}{
		{"duplicate key", "app: a\n  app: b", `mapping key "app" already defined`},
		{"wrong value type", "app: [a]", "cannot unmarshal !!seq"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeCompose(t, "x-tandem:\n  server: s\n  "+tt.app))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("got error %q, want it to contain %q", err, tt.wantErr)
			}
			for _, unwanted := range []string{"no app config", "no server config"} {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("got error %q, want it not to contain %q", err, unwanted)
				}
			}
		})
	}
}
