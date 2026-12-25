package main

import (
	"os"
	"strings"
	"testing"
)

const validCompose = `
x-tandem:
  app: shop
  server: deploy@203.0.113.10
`

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestValidate(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose)

	out, err := run(t, "validate")
	if err != nil {
		t.Fatal(err)
	}
	if want := "compose.yaml is valid\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestValidateFileFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", "x-tandem: {}")
	writeFile(t, "other.yml", validCompose)

	for _, flag := range []string{"-f", "--file"} {
		out, err := run(t, "validate", flag, "other.yml")
		if err != nil {
			t.Fatal(err)
		}
		if want := "other.yml is valid\n"; out != want {
			t.Errorf("%s: got %q, want %q", flag, out, want)
		}
	}
}

func TestValidateDefaultFileOrder(t *testing.T) {
	t.Chdir(t.TempDir())
	order := []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}
	for _, name := range order {
		writeFile(t, name, validCompose)
	}

	// Remove each winner so the next name in line has to be picked.
	for _, name := range order {
		out, err := run(t, "validate")
		if err != nil {
			t.Fatal(err)
		}
		if want := name + " is valid\n"; out != want {
			t.Errorf("got %q, want %q", out, want)
		}
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestValidateErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string // empty means no compose file at all
		args    []string
		want    []string
	}{
		{"missing settings", "x-tandem: {}", nil, []string{"no server config", "no app config"}},
		{"unknown setting", validCompose + "  sever: x\n", nil, []string{`line 5: unknown setting "sever"`}},
		{"no compose file", "", nil, []string{"compose.yaml, compose.yml, docker-compose.yaml, docker-compose.yml", "-f"}},
		{"positional argument", validCompose, []string{"compose.yaml"}, []string{"unknown command"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if tt.content != "" {
				writeFile(t, "compose.yaml", tt.content)
			}

			_, err := run(t, append([]string{"validate"}, tt.args...)...)
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("got error %q, want it to contain %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "config.Config") {
				t.Errorf("error shows a Go type name: %q", err)
			}
		})
	}
}

func TestValidateShow(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose+`
services:
  web: {image: a, environment: {PASSWORD: fake-password}}
  db: {image: b, x-tandem: {role: stateful}}
`)

	out, err := run(t, "validate", "--show")
	if err != nil {
		t.Fatal(err)
	}
	want := `# Data file: a release never replaces it
name: shop-data
services:
  db:
    image: b
    networks:
      default: null
networks:
  default: {}
---
# Release file: every release gets a new one
name: shop-1
services:
  web:
    environment:
      PASSWORD: fake-password
    image: a
    networks:
      default: null
networks:
  default: {}
`
	if out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestValidateShowOneFile(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose+"services:\n  web: {image: a}\n")

	out, err := run(t, "validate", "--show")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "# Release file") || strings.Contains(out, "---") {
		t.Errorf("got %q, want only the release file", out)
	}
}

func TestValidateShowHidesNotifySecrets(t *testing.T) {
	t.Setenv("TANDEM_TEST_HOOK", "https://hooks.example.com/fake-hook")
	t.Setenv("TANDEM_TEST_TOKEN", "123456:fake-token")
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose+`  notify:
    slack: {webhook_url: "${TANDEM_TEST_HOOK}"}
    telegram: {bot_token: "${TANDEM_TEST_TOKEN}", chat_id: "@fake_channel"}
services:
  web: {image: a}
  db: {image: b, x-tandem: {role: stateful}}
`)

	out, err := run(t, "validate", "--show")
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"fake-hook", "fake-token", "fake_channel"} {
		if strings.Contains(out, secret) {
			t.Errorf("got %q, want it not to contain %q", out, secret)
		}
	}
}

func TestValidateReportsDockerProblems(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "compose.yaml", validCompose+"services:\n  web: {image: a, prots: 1}\n")

	_, err := run(t, "validate")
	if err == nil || !strings.Contains(err.Error(), `services.web: unknown setting "prots"`) {
		t.Errorf("got error %v, want the unknown setting", err)
	}
}
