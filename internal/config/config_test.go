package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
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
	want := Config{
		App:      "shop",
		Server:   "deploy@203.0.113.10",
		Bake:     5 * time.Minute,
		Drain:    30 * time.Second,
		Rollback: defaultRollback,
		Services: map[string]Service{"web": {}},
	}
	if !reflect.DeepEqual(*got, want) {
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
		{"wrong value type", "app: [a]", "line 3: app must be text"},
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

func TestLoadOptionalSettings(t *testing.T) {
	tests := []struct {
		name      string
		extra     string
		wantEmail string
		wantBake  time.Duration
		wantDrain time.Duration
	}{
		{"left out", "", "", 5 * time.Minute, 30 * time.Second},
		{"left empty", "tls_email:\n  bake:\n  drain: ~", "", 5 * time.Minute, 30 * time.Second},
		{"set", "tls_email: a@example.com\n  bake: 10m\n  drain: 1m30s", "a@example.com", 10 * time.Minute, 90 * time.Second},
		{"zero", "bake: 0s\n  drain: 0s", "", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(writeCompose(t, "x-tandem:\n  app: a\n  server: s\n  "+tt.extra))
			if err != nil {
				t.Fatal(err)
			}
			want := Config{App: "a", Server: "s", TLSEmail: tt.wantEmail, Bake: tt.wantBake, Drain: tt.wantDrain, Rollback: defaultRollback, Services: map[string]Service{}}
			if !reflect.DeepEqual(*got, want) {
				t.Errorf("got %+v, want %+v", *got, want)
			}
		})
	}
}

func TestLoadPlainErrors(t *testing.T) {
	const block = "x-tandem:\n  app: a\n  server: s\n  "
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{"negative duration", block + "bake: -5m", "line 4: bake must not be negative"},
		{"bare number", block + "drain: 30", "line 4: drain must be a duration such as 5m or 30s"},
		{"bare zero", block + "bake: 0", "line 4: bake must be a duration"},
		{"not a duration", block + "bake: hello", "line 4: bake must be a duration"},
		{"list as text", block + "tls_email: [a]", "line 4: tls_email must be text"},
		{"block as text", "x-tandem:\n  server: s\n  app: {a: b}", "line 3: app must be text"},
		{"x-tandem is text", "\nx-tandem: hello", "line 2: x-tandem must be a block of settings"},
		{"x-tandem is a list", "x-tandem:\n  - a\n  - b", "line 2: x-tandem must be a block of settings"},
		{"file is a list", "- a\n- b", "line 1: the file must be a block of settings"},
		{"file is text", "hello\nthere", "line 1: the file must be a block of settings"},
		{"name is a list", block + "[a]: b", "line 4: a setting name must be text"},
		{"unknown name on two lines", block + `"a\nb": c`, "unknown setting"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeCompose(t, tt.content))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("got error %q, want it to contain %q", err, tt.wantErr)
			}
			for _, unwanted := range []string{"config.", "!!", "into string", "no app config", "no server config"} {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("got error %q, want it not to contain %q", err, unwanted)
				}
			}
		})
	}
}

func TestLoadReportsBadValuesWithOtherProblems(t *testing.T) {
	_, err := Load(writeCompose(t, `
x-tandem:
  app: [a]
  sever: s
  bake: hello
  drain: -1s
`))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"line 3: app must be text",
		`line 4: unknown setting "sever"`,
		"line 5: bake must be a duration",
		"line 6: drain must not be negative",
		"no server config",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("got error %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "no app config") {
		t.Errorf("got error %q, want app not called missing", err)
	}
}

func TestLoadServerLikeAnOption(t *testing.T) {
	t.Setenv("TANDEM_TEST_SERVER", "-oProxyCommand=fake")
	for _, server := range []string{"-oProxyCommand=fake", "${TANDEM_TEST_SERVER}"} {
		t.Run(server, func(t *testing.T) {
			got := loadProblems(t, "x-tandem:\n  app: a\n  server: "+server)
			want := "line 3: server must be an address such as deploy@203.0.113.10"
			if got != want {
				t.Errorf("got error %q, want %q", got, want)
			}
		})
	}
}

func TestLoadTLSEmail(t *testing.T) {
	const bad = "line 4: tls_email must be an email address such as you@example.com"
	tests := []struct {
		email   string
		wantErr string
	}{
		{"you@example.com", ""},
		{"you+tls_1%a@mail.example-host.co", ""},
		{"you.example.com", bad},
		{"you@example", bad},
		{"you@@example.com", bad},
		{`you"@example.com`, bad},
		{"you'@example.com", bad},
		{"you @example.com", bad},
		{"$(reboot)@example.com", bad},
		{"you@example.com\nEOF", bad},
	}
	for _, tt := range tests {
		t.Run(tt.email, func(t *testing.T) {
			t.Setenv("TANDEM_TEST_EMAIL", tt.email)
			got := loadProblems(t, top+"  tls_email: ${TANDEM_TEST_EMAIL}")
			if got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
		})
	}
}
