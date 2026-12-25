package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeNear writes a file in the compose file's folder.
func writeNear(t *testing.T, compose, name, content string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(compose), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func split(t *testing.T, path string) *Files {
	t.Helper()
	files, err := Split(path, "shop", "1")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// checkContains fails unless file has every text in want and none in unwanted.
func checkContains(t *testing.T, file []byte, want, unwanted []string) {
	t.Helper()
	for _, text := range want {
		if !strings.Contains(string(file), text) {
			t.Errorf("file is missing %q:\n%s", text, file)
		}
	}
	for _, text := range unwanted {
		if strings.Contains(string(file), text) {
			t.Errorf("file should not contain %q:\n%s", text, file)
		}
	}
}

// The service settings example in the README.
func TestSplitReadmeExample(t *testing.T) {
	files := split(t, writeCompose(t, `
x-tandem:
  app: shop
  server: deploy@203.0.113.10
  tls_email: you@example.com # optional
  bake: 5m # optional
  drain: 30s # optional
services:
  web:
    image: shop:v2
    x-tandem:
      route: app.example.com
      port: 3000
      health_path: /health
  db:
    image: postgres:17
    x-tandem:
      role: stateful
`))
	wantData := `name: shop-data
services:
  db:
    image: postgres:17
    networks:
      default: null
networks:
  default: {}
`
	wantRelease := `name: shop-1
services:
  web:
    image: shop:v2
    networks:
      default: null
      tandem-edge:
        aliases:
          - shop-1-web
networks:
  default: {}
  tandem-edge:
    labels:
      tandem.traefik: "true"
`
	if string(files.Data) != wantData {
		t.Errorf("got data file:\n%s\nwant:\n%s", files.Data, wantData)
	}
	if string(files.Release) != wantRelease {
		t.Errorf("got release file:\n%s\nwant:\n%s", files.Release, wantRelease)
	}
}

func TestSplitOneKind(t *testing.T) {
	tests := []struct {
		name        string
		services    string
		wantData    bool
		wantRelease bool
	}{
		{"only stateful", "services:\n  db: {image: a, x-tandem: {role: stateful}}", true, false},
		{"only others", "services:\n  web: {image: a}", false, true},
		{"no services", "", false, false},
		{"only profiles", "services:\n  web: {image: a, profiles: [debug]}", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := split(t, writeCompose(t, top+tt.services))
			if (files.Data != nil) != tt.wantData || (files.Release != nil) != tt.wantRelease {
				t.Errorf("got data file %q and release file %q", files.Data, files.Release)
			}
		})
	}
}

func TestSplitChangesReleaseOnly(t *testing.T) {
	files := split(t, writeCompose(t, top+`
x-base: &base
  image: tandem-test
  container_name: fixed
  ports: ["8080:80"]
  environment: [TANDEM_TEST_NOT_HERE]
  volumes: ["uploads:/up", "kept:/kept", "/srv/data:/data"]
services:
  db:
    <<: *base
    networks: [default, mine]
    x-tandem: {role: stateful}
  web:
    <<: *base
    depends_on: [db]
volumes:
  uploads:
  kept: {name: my-volume}
networks:
  mine: {name: my-network}
`))
	// Volumes and the user's own network keep their names, the default loses it.
	shared := []string{"name: shop_uploads", "name: my-volume", "source: /srv/data", "default: {}"}
	unwanted := []string{"x-tandem", "TANDEM_TEST_NOT_HERE", "shop_default", "depends_on"}

	checkContains(t, files.Data, append([]string{"container_name: fixed", `published: "8080"`, "name: my-network"}, shared...), unwanted)
	checkContains(t, files.Release, shared, append([]string{"container_name", "ports"}, unwanted...))
}

func TestSplitExtends(t *testing.T) {
	path := writeCompose(t, top+`
services:
  db:
    extends: {file: base/db.yml, service: db}
  web: {image: a}
`)
	writeNear(t, path, "base/db.yml", "services:\n  db:\n    image: postgres\n    x-tandem: {role: stateful}\n")

	files := split(t, path)
	checkContains(t, files.Data, []string{"postgres"}, []string{"x-tandem"})
	checkContains(t, files.Release, []string{"web:"}, []string{"postgres"})
}

// env_file and label_file are next to the compose file, not in the current folder.
func TestSplitFindsFiles(t *testing.T) {
	path := writeCompose(t, top+`
services:
  web:
    image: a
    env_file: web.env
    label_file: web.labels
`)
	writeNear(t, path, "web.env", "PASSWORD=${TANDEM_TEST_PASSWORD}\n")
	writeNear(t, path, "web.labels", "team=blue\n")
	writeNear(t, path, ".env", "TANDEM_TEST_PASSWORD='fake$pass'\n")
	want := []string{"PASSWORD: fake$$pass", "team: blue"}
	unwanted := []string{"env_file", "label_file"}

	t.Chdir(t.TempDir())
	checkContains(t, split(t, path).Release, want, unwanted)

	// A relative path to the compose file works too.
	t.Chdir(filepath.Dir(filepath.Dir(path)))
	relative := filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path))
	checkContains(t, split(t, relative).Release, want, unwanted)
}

func TestSplitNeverShowsSecrets(t *testing.T) {
	const secret = "fake-secret-value"
	tests := []struct {
		name    string
		setting string
	}{
		{"port", `ports: ["${TANDEM_TEST_SECRET}"]`},
		{"memory", "mem_limit: ${TANDEM_TEST_SECRET}"},
		{"boolean", "privileged: ${TANDEM_TEST_SECRET}"},
		{"required", "labels: {a: '${TANDEM_TEST_NONE:?$TANDEM_TEST_SECRET}'}"},
		{"env file", "env_file: bad.env"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TANDEM_TEST_SECRET", secret)
			path := writeCompose(t, top+"services:\n  web:\n    image: a\n    "+tt.setting)
			writeNear(t, path, "bad.env", secret+" words\n")

			_, err := Split(path, "shop", "1")
			want := "problems in " + path + ":\nDocker cannot read this file. " +
				`Run "docker compose -f ` + path + ` config --quiet" to see why`
			if err == nil || err.Error() != want {
				t.Errorf("got error %v, want %q", err, want)
			}
		})
	}
}

// An included folder has its own .env file, which the safe check must not read.
func TestSplitNeverShowsIncludedSecrets(t *testing.T) {
	path := writeCompose(t, top+"include: [sub/compose.yml]")
	writeNear(t, path, "sub/compose.yml", "services:\n  web: {image: a}\n")
	writeNear(t, path, "sub/.env", "fake-secret-value words\n")

	_, err := Split(path, "shop", "1")
	if err == nil || strings.Contains(err.Error(), "fake-secret") {
		t.Errorf("got error %v, want one without the value", err)
	}
}

func TestSplitExplainsUnknownSettings(t *testing.T) {
	const web = "services:\n  web:\n    image: a\n    "
	tests := []struct {
		name    string
		content string // after top
		wantErr string
	}{
		{"one", web + "prots: [80]", `services.web: unknown setting "prots"`},
		{"two", web + "deploy: {zz: 1, aa: 1}", `services.web.deploy: unknown setting "aa", "zz"`},
		{"one at the top", "servces: {}", `unknown setting "servces"`},
		{"two at the top", "servces: {}\nnetwrks: {}", `unknown setting "netwrks", "servces"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeCompose(t, top+tt.content)
			_, err := Split(path, "shop", "1")
			want := "problems in " + path + ":\n" + tt.wantErr
			if err == nil || err.Error() != want {
				t.Errorf("got error %v, want %q", err, want)
			}
		})
	}
}

func TestSplitPlaceholderDefault(t *testing.T) {
	files := split(t, writeCompose(t, top+"services:\n  web: {image: a, pull_policy: '${TANDEM_TEST_NONE:-always}'}"))
	checkContains(t, files.Release, []string{"pull_policy: always"}, nil)
}

func TestLoadAppName(t *testing.T) {
	const bad = "line 2: app must use only lower case letters, numbers, - and _, and start with a letter or number"
	tests := []struct {
		app     string
		wantErr string // "" means the name is fine
	}{
		{"shop", ""},
		{"1-shop_2", ""},
		{"Shop", bad},
		{"my.shop", bad},
		{"-shop", bad},
		{"_shop", bad},
		{`""`, "no app config found in x-tandem"},
	}
	for _, tt := range tests {
		t.Run(tt.app, func(t *testing.T) {
			path := writeCompose(t, "x-tandem:\n  app: "+tt.app+"\n  server: s")
			_, err := Load(path)
			got := ""
			if err != nil {
				got = strings.TrimPrefix(err.Error(), "problems in "+path+":\n")
			}
			if got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
		})
	}
}

func TestLoadDockerPlaceholders(t *testing.T) {
	notSet := func(line, setting, name string) string {
		return "line " + line + ": " + setting + " uses ${" + name + "}, but " + name + " is not set"
	}
	tests := []struct {
		name    string
		content string // starts on line 4
		wantErr string // without the "problems in <path>:" line
	}{
		{"value", "services:\n  web:\n    image: a:${TANDEM_TEST_TAG}", notSet("6", "services.web.image", "TANDEM_TEST_TAG")},
		{"list item", "services:\n  web:\n    command: [a, $TANDEM_TEST_A]", notSet("6", "services.web.command", "TANDEM_TEST_A")},
		{"in file order", "name: $TANDEM_TEST_A\nvolumes:\n  v: {name: $TANDEM_TEST_B}",
			notSet("4", "name", "TANDEM_TEST_A") + "\n" + notSet("6", "volumes.v.name", "TANDEM_TEST_B")},
		{"anchor once", "x-a: &a\n  image: $TANDEM_TEST_A\nservices:\n  one: *a\n  two:\n    <<: *a",
			notSet("5", "services.one.image", "TANDEM_TEST_A")},
		{"merge", "x-a: &a\n  image: $TANDEM_TEST_A\nservices:\n  web:\n    <<: [*a]",
			notSet("5", "services.web.image", "TANDEM_TEST_A")},
		{"not valid", "name: ${TANDEM_TEST_A", "line 4: name has a placeholder that is not valid, use ${NAME} or ${NAME:-default}, or $$ for a dollar sign"},
		{"unused template", "x-a: $TANDEM_TEST_A\nservices:\n  web: {x-b: $TANDEM_TEST_B}", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeCompose(t, top+tt.content)
			_, err := Load(path)
			got := ""
			if err != nil {
				got = strings.TrimPrefix(err.Error(), "problems in "+path+":\n")
			}
			if got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
		})
	}
}

// The YAML library rejects this before the placeholders are checked.
func TestLoadAnchorHoldingItself(t *testing.T) {
	_, err := Load(writeCompose(t, top+"volumes: &v\n  a: *v"))
	if err == nil || !strings.Contains(err.Error(), "contains itself") {
		t.Errorf("got error %v, want the anchor to be rejected", err)
	}
}

// This one is not rejected early, so the placeholder check must not loop on it.
func TestLoadServicesHoldingThemselves(t *testing.T) {
	_, err := Load(writeCompose(t, top+"services: &s\n  web: *s"))
	if err == nil || !strings.Contains(err.Error(), "contains itself") {
		t.Errorf("got error %v, want the anchor to be rejected", err)
	}
}

func TestLoadOneDocument(t *testing.T) {
	second := func(line string) string {
		return "line " + line + ": only one YAML document is supported"
	}
	tests := []struct {
		name    string
		content string
		wantErr string // without the "problems in <path>:" line
	}{
		{"leading marker", "---\n" + top, ""},
		{"second document", top + "---\nservices: {}", second("4")},
		{"x-tandem only in the second", "services: {}\n---\n" + top, second("2")},
		{"trailing marker", top + "---\n", second("4")},
		{"comment before the marker", top + "# more\n---\nname: a", second("5")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := loadProblems(t, tt.content); got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
		})
	}
}

func TestSplitLinks(t *testing.T) {
	files := split(t, writeCompose(t, top+`
services:
  web:
    image: a
    networks: [default, back]
    x-tandem: {route: a.com, port: 80, health_path: /}
  worker: {image: a}
  hidden: {image: a, profiles: [debug], x-tandem: {route: b.com, port: 80, health_path: /}}
  db:
    image: a
    x-tandem: {role: stateful}
    networks:
      default:
      back: {aliases: [database, sql]}
      private:
  cache: {image: a, x-tandem: {role: stateful}}
networks:
  back:
  private:
`))
	want := []Link{
		{Service: "cache", Network: "shop-1_default", Names: []string{"cache"}},
		{Service: "db", Network: "shop-1_back", Names: []string{"db", "database", "sql"}},
		{Service: "db", Network: "shop-1_default", Names: []string{"db"}},
	}
	if !reflect.DeepEqual(files.Links, want) {
		t.Errorf("got links %+v, want %+v", files.Links, want)
	}
	if !reflect.DeepEqual(files.Routed, []string{"web"}) {
		t.Errorf("got routed %q, want only web", files.Routed)
	}
	checkContains(t, files.Data, nil, []string{"tandem-edge"})
}
