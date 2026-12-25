package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// writeEnv writes a .env file next to the compose file.
func writeEnv(t *testing.T, compose, content string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(compose), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadEnvFileErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr string // after "read <path>: "
	}{
		{"bad name", "A=1\nsecret words\n", "line 2: must look like NAME=value"},
		{"never closed", "A='1\n2'\r\nB=\"secret\nC=3\n\nD=4\n", "line 3: the quote is never closed"},
		{"bad placeholder", "A=secret\nB=${secret\n", "a value has a placeholder that cannot be filled in"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compose := writeCompose(t, "x-tandem: {app: a, server: s}")
			writeEnv(t, compose, tt.content)
			want := "read " + filepath.Join(filepath.Dir(compose), ".env") + ": " + tt.wantErr
			_, err := Load(compose)
			if err == nil || err.Error() != want {
				t.Errorf("got error %v, want %q", err, want)
			}
		})
	}
}

func TestReadEnvFileCannotRead(t *testing.T) {
	_, err := readEnvFile(t.TempDir()) // a folder, not a file
	if err == nil || !strings.HasPrefix(err.Error(), "read .env file: ") {
		t.Errorf("got error %v, want read .env file", err)
	}
}

func TestReadEnvFileUsesOtherVariables(t *testing.T) {
	t.Setenv("TANDEM_TEST_HOST", "terminal.com")
	path := filepath.Join(t.TempDir(), ".env")
	content := "TANDEM_TEST_HOST=file.com\nTANDEM_TEST_USER=me\nA=${TANDEM_TEST_USER}@${TANDEM_TEST_HOST}\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	env, err := readEnvFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if env["A"] != "me@terminal.com" {
		t.Errorf("got %q, want me@terminal.com", env["A"])
	}
}

func TestExpand(t *testing.T) {
	t.Setenv("TANDEM_TEST_SET", "yes")
	t.Setenv("TANDEM_TEST_EMPTY", "")
	env := environment{"TANDEM_TEST_SECRET": "hunter2", "TANDEM_TEST_EMPTY": "hidden by the terminal"}
	const invalid = "has a placeholder that is not valid, use ${NAME} or ${NAME:-default}, or $$ for a dollar sign"
	notSet := func(name string) string { return "uses ${" + name + "}, but " + name + " is not set" }
	tests := []struct {
		text     string
		want     string
		problems []string
	}{
		{"a.$TANDEM_TEST_SET.${TANDEM_TEST_SECRET}", "a.yes.hunter2", nil},
		{"$$TANDEM_TEST_NONE $${TANDEM_TEST_NONE}", "$TANDEM_TEST_NONE ${TANDEM_TEST_NONE}", nil},
		{"[$TANDEM_TEST_EMPTY]", "[]", nil},
		{"${TANDEM_TEST_EMPTY-d}", "", nil},
		{"${TANDEM_TEST_EMPTY:-d}", "d", nil},
		{"${TANDEM_TEST_SET?m}", "yes", nil},
		{"${TANDEM_TEST_SET:+a}", "a", nil},
		{"${TANDEM_TEST_EMPTY+a}", "a", nil},
		{"${TANDEM_TEST_NONE:-${TANDEM_TEST_SET}}", "yes", nil},
		{"${TANDEM_TEST_NONE}", "", []string{notSet("TANDEM_TEST_NONE")}},
		{"${TANDEM_TEST_EMPTY:?m}", "", []string{"uses ${TANDEM_TEST_EMPTY}, but TANDEM_TEST_EMPTY is empty"}},
		{"${TANDEM_TEST_NONE:?${TANDEM_TEST_SECRET}}", "", []string{notSet("TANDEM_TEST_NONE")}},
		{"$TANDEM_TEST_A$TANDEM_TEST_B$TANDEM_TEST_A", "", []string{notSet("TANDEM_TEST_A"), notSet("TANDEM_TEST_B")}},
		{"${TANDEM_TEST_SET", "", []string{invalid}},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			got, problems := env.expand(tt.text)
			if !reflect.DeepEqual(problems, tt.problems) {
				t.Errorf("got problems %q, want %q", problems, tt.problems)
			}
			if tt.problems == nil && got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadEmptyVariable(t *testing.T) {
	t.Setenv("TANDEM_TEST_EMPTY", "")
	got, err := Load(writeCompose(t, top+`  bake: ${TANDEM_TEST_EMPTY}
services:
  web:
    x-tandem: {route: "${TANDEM_TEST_EMPTY}", port: "${TANDEM_TEST_EMPTY}"}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Bake != defaultBake || got.Services["web"] != (Service{}) {
		t.Errorf("got bake %v and web %+v, want the defaults", got.Bake, got.Services["web"])
	}
}

func TestLoadHealthcheckPlaceholders(t *testing.T) {
	tests := []struct {
		name        string
		healthcheck string
		value       string // of TANDEM_TEST_CHECK
		want        bool
	}{
		{"disable true", `{test: curl, disable: "${TANDEM_TEST_CHECK}"}`, "true", false},
		{"disable On", `{test: curl, disable: "${TANDEM_TEST_CHECK}"}`, "On", false},
		{"disable empty", `{test: curl, disable: "${TANDEM_TEST_CHECK}"}`, "", true},
		{"test list NONE", `{test: ["${TANDEM_TEST_CHECK}"]}`, "NONE", false},
		{"test text empty", `{test: "${TANDEM_TEST_CHECK}"}`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TANDEM_TEST_CHECK", tt.value)
			_, err := Load(writeCompose(t, web("x-tandem: {route: a.com, port: 1}\n    healthcheck: "+tt.healthcheck)))
			if (err == nil) != tt.want {
				t.Errorf("got error %v, want healthcheck %v", err, tt.want)
			}
		})
	}
}

func TestLoadFillsEverySetting(t *testing.T) {
	path := writeCompose(t, `
x-tandem:
  app: ${TANDEM_TEST_APP}
  server: ${TANDEM_TEST_SERVER}
  tls_email: ${TANDEM_TEST_EMAIL}
  bake: ${TANDEM_TEST_BAKE}
  drain: ${TANDEM_TEST_DRAIN:-}
services:
  web:
    image: shop:${TANDEM_TEST_TAG}
    x-tandem: {route: "${TANDEM_TEST_DOMAIN}", port: "${TANDEM_TEST_PORT}", health_path: "${TANDEM_TEST_HEALTH}", role: "${TANDEM_TEST_ROLE}"}
`)
	writeEnv(t, path, `
TANDEM_TEST_APP=from-file
TANDEM_TEST_SERVER=deploy@203.0.113.10
TANDEM_TEST_EMAIL=a@example.com
TANDEM_TEST_BAKE=10m
TANDEM_TEST_DOMAIN=App.example.com
TANDEM_TEST_PORT=3000
TANDEM_TEST_HEALTH=/health
TANDEM_TEST_ROLE=stateful
TANDEM_TEST_TAG=v2
`)
	t.Setenv("TANDEM_TEST_APP", "from-terminal")

	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		App:      "from-terminal",
		Server:   "deploy@203.0.113.10",
		TLSEmail: "a@example.com",
		Bake:     10 * time.Minute,
		Drain:    30 * time.Second,
		Rollback: defaultRollback,
		Services: map[string]Service{"web": {Route: "app.example.com", Port: 3000, HealthPath: "/health", Role: "stateful"}},
	}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("got %+v, want %+v", *got, want)
	}

	// An empty value in the terminal still wins over .env.
	t.Setenv("TANDEM_TEST_APP", "")
	_, err = Load(path)
	if err == nil || !strings.HasSuffix(err.Error(), ":\nno app config found in x-tandem") {
		t.Errorf("got error %v, want only app to be missing", err)
	}
}

func TestLoadPlaceholdersInSharedValues(t *testing.T) {
	t.Setenv("TANDEM_TEST_PORT", "80")
	t.Setenv("TANDEM_TEST_PATH", "/h")
	// No .env file here.
	got, err := Load(writeCompose(t, top+`
x-port: &port ${TANDEM_TEST_PORT}
x-base: &base {health_path: "${TANDEM_TEST_PATH}"}
services:
  one:
    x-tandem: {<<: *base, route: a.com, port: *port}
  two:
    x-tandem: {<<: *base, route: b.com, port: *port}
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Service{
		"one": {Route: "a.com", Port: 80, HealthPath: "/h"},
		"two": {Route: "b.com", Port: 80, HealthPath: "/h"},
	}
	if !reflect.DeepEqual(got.Services, want) {
		t.Errorf("got %+v, want %+v", got.Services, want)
	}
}

func TestLoadPlaceholderStaysText(t *testing.T) {
	for _, value := range []string{"a: [b]", "x # y", "null"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("TANDEM_TEST_EMAIL", value)
			got, err := Load(writeCompose(t, "x-tandem:\n  app: a\n  server: s\n  tls_email: ${TANDEM_TEST_EMAIL}"))
			if err != nil {
				t.Fatal(err)
			}
			if got.TLSEmail != value {
				t.Errorf("got tls_email %q, want %q", got.TLSEmail, value)
			}
		})
	}
}

func TestLoadPlaceholderProblemsInOrder(t *testing.T) {
	path := writeCompose(t, `
x-tandem:
  app: ${TANDEM_TEST_NONE}
  server: s
  bake: ${TANDEM_TEST_BAD}
services:
  api:
    x-tandem: {route: "${TANDEM_TEST_DOMAIN}", port: 1, health_path: /}
  db:
    x-tandem: {route: "${TANDEM_TEST_BAD}", port: "${TANDEM_TEST_BAD}", health_path: /}
  web:
    x-tandem: {route: "${TANDEM_TEST_DOMAIN}", port: "${TANDEM_TEST_NONE}", health_path: /}
`)
	writeEnv(t, path, "TANDEM_TEST_DOMAIN=a.com\nTANDEM_TEST_BAD=secret\n")
	want := "problems in " + path + `:
line 3: app uses ${TANDEM_TEST_NONE}, but TANDEM_TEST_NONE is not set
line 5: bake must be a duration such as 5m or 30s
line 10: service db: route must be a domain such as app.example.com
line 10: service db: port must be a number from 1 to 65535
line 12: service web: port uses ${TANDEM_TEST_NONE}, but TANDEM_TEST_NONE is not set
line 12: service web: route is already used by service api`

	// Repeat, because a random map order would only fail some of the time.
	for range 20 {
		_, err := Load(path)
		if err == nil {
			t.Fatal("expected an error")
		}
		if err.Error() != want {
			t.Fatalf("got error %q, want %q", err, want)
		}
	}
}
