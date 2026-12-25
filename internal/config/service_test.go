package config

import (
	"reflect"
	"strings"
	"testing"
)

const top = "x-tandem:\n  app: a\n  server: s\n"

// web is a compose file with one service. body starts on line 6.
func web(body string) string {
	return top + "services:\n  web:\n    " + body
}

// checkNoGoNames fails if an error shows Go or YAML library type names.
func checkNoGoNames(t *testing.T, err error) {
	t.Helper()
	for _, unwanted := range []string{"config.", "yaml.Node", "map[", "interface", "!!"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("got error %q, want it not to contain %q", err, unwanted)
		}
	}
}

func TestLoadServices(t *testing.T) {
	got, err := Load(writeCompose(t, top+`
services:
  web:
    image: shop:v2
    x-tandem: {route: App.Example.com, port: 3000, health_path: /health}
  db:
    image: postgres:17
    x-tandem: {role: stateful}
  cache:
    image: redis
  worker:
  empty: {build: null, x-tandem: {route: "", port: "", health_path: ~, role: }}
  bare: {x-tandem: }
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Service{
		"web":    {Route: "app.example.com", Port: 3000, HealthPath: "/health"},
		"db":     {Role: "stateful"},
		"cache":  {},
		"worker": {},
		"empty":  {},
		"bare":   {},
	}
	if !reflect.DeepEqual(got.Services, want) {
		t.Errorf("got %+v, want %+v", got.Services, want)
	}
}

func TestLoadServiceErrors(t *testing.T) {
	const (
		badRoute  = "line 6: service web: route must be a domain such as app.example.com"
		badPort   = "line 6: service web: port must be a number from 1 to 65535"
		badHealth = "line 6: service web: health_path must start with /, such as /health"
		badRole   = "line 6: service web: role must be stateful, or left out"
		noPort    = "service web: a route needs a port"
		noHealth  = "service web: a route needs a health_path or a Docker healthcheck"
		noBuild   = "service web: build is not supported, use a ready-made image instead"
	)
	tests := []struct {
		name    string
		content string
		wantErr string // without the "problems in <path>:" line
	}{
		{"URL as route", web("x-tandem: {route: 'https://a.com', port: 1, health_path: /}"), badRoute},
		{"route with port", web("x-tandem: {route: 'a.com:80', port: 1, health_path: /}"), badRoute},
		{"route with path", web("x-tandem: {route: a.com/x, port: 1, health_path: /}"), badRoute},
		{"wildcard route", web("x-tandem: {route: '*.a.com', port: 1, health_path: /}"), badRoute},
		{"IP as route", web("x-tandem: {route: 203.0.113.10, port: 1, health_path: /}"), badRoute},
		{"one word route", web("x-tandem: {route: localhost, port: 1, health_path: /}"), badRoute},
		{"route is a list", web("x-tandem: {route: [a.com], port: 1, health_path: /}"), "line 6: service web: route must be text"},
		{"port zero", web("x-tandem: {port: 0}"), badPort},
		{"port negative", web("x-tandem: {port: -1}"), badPort},
		{"port too high", web("x-tandem: {port: 65536}"), badPort},
		{"port huge", web("x-tandem: {port: 99999999999999999999}"), badPort},
		{"port fraction", web("x-tandem: {port: 80.5}"), badPort},
		{"port quoted", web(`x-tandem: {port: "3000"}`), badPort},
		{"port is a list", web("x-tandem: {port: [80]}"), badPort},
		{"health_path without slash", web("x-tandem: {health_path: health}"), badHealth},
		{"health_path is a list", web("x-tandem: {health_path: [a]}"), "line 6: service web: health_path must be text"},
		{"unknown role", web("x-tandem: {role: database}"), badRole},
		{"role is a block", web("x-tandem: {role: {a: b}}"), "line 6: service web: role must be text"},
		{"unknown settings", web("x-tandem: {zz: 1, aa: 2}"), `line 6: service web: unknown setting "aa" in x-tandem` + "\n" + `line 6: service web: unknown setting "zz" in x-tandem`},
		{"build", web("build: ."), "line 6: " + noBuild},
		{"build on several lines", web("build:\n      context: ."), "line 6: " + noBuild},
		{"build in an aliased service", top + "services:\n  api: &api\n    build:\n      context: .\n  web: *api", "line 6: service api: build is not supported, use a ready-made image instead\nline 6: " + noBuild},
		{"setting set twice by an alias", top + "x-key: &k port\nservices:\n  web:\n    x-tandem: {*k : 1, port: 2}", `line 7: service web: setting "port" is already set`},
		{"route alone", web("x-tandem: {route: a.com}"), "line 6: " + noPort + "\nline 6: " + noHealth},
		{"bad route alone", web("x-tandem: {route: a}"), badRoute + "\nline 6: " + noPort + "\nline 6: " + noHealth},
		{"bad port is not missing", web("x-tandem: {route: a.com, port: x, health_path: /}"), badPort},
		{"bad health_path is not missing", web("x-tandem: {route: a.com, port: 1, health_path: x}"), badHealth},
		{"unread block has nothing missing", web("x-tandem: {route: a.com}\n    image: a\n    image: b"), `line 8: service web: mapping key "image" already defined at line 7`},
		{"duplicate Docker key", web("environment:\n      A: 1\n      A: 2"), `line 8: service web: mapping key "A" already defined at line 7`},
		{"service is a list", web("- a"), "line 6: service web: must be a block of settings, not a list or plain text"},
		{"service is text", top + "services:\n  web: hello", "line 5: service web: must be a block of settings, not a list or plain text"},
		{"x-tandem is text", web("x-tandem: hello"), "line 6: service web: x-tandem must be a block of settings"},
		{"services is a list", top + "services:\n  - a", "line 5: services must be a block of services"},
		{"duplicate service", top + "services:\n  web:\n  web:", `line 6: mapping key "web" already defined at line 5`},
		{"setting name is a list", web("[a]: b"), "line 6: service web: a setting name must be text"},
		{"template", web("image: {{ x }}"), "service web: a setting name must be text"},
		{"services do not hide missing settings", "x-tandem: {app: a}\nservices: hello", "no server config found in x-tandem\nline 2: services must be a block of services"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeCompose(t, tt.content)
			_, err := Load(path)
			if err == nil {
				t.Fatal("expected an error")
			}
			want := "problems in " + path + ":\n" + tt.wantErr
			if err.Error() != want {
				t.Errorf("got error %q, want %q", err, want)
			}
			checkNoGoNames(t, err)
		})
	}
}

func TestLoadHealthchecks(t *testing.T) {
	tests := []struct {
		name        string
		healthcheck string
		want        bool
	}{
		{"list", "{test: [CMD, curl, localhost]}", true},
		{"text", "{test: curl localhost}", true},
		{"disable false", "{test: curl, disable: false}", true},
		{"disable true", "{test: curl, disable: true}", false},
		{"disable quoted true", `{test: curl, disable: "true"}`, false},
		{"disable yes", "{test: curl, disable: yes}", false},
		{"NONE", "{test: [NONE]}", false},
		{"only interval", "{interval: 5s}", false},
		{"empty text", `{test: ""}`, false},
		{"empty list", "{test: []}", false},
		{"null", "", false},
		{"not a block", "hello", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeCompose(t, web("x-tandem: {route: a.com, port: 1}\n    healthcheck: "+tt.healthcheck)))
			if tt.want && err != nil {
				t.Fatal(err)
			}
			if !tt.want && (err == nil || !strings.Contains(err.Error(), "needs a health_path or a Docker healthcheck")) {
				t.Errorf("got error %v, want a healthcheck to be needed", err)
			}
		})
	}
}

func TestLoadServicesWithAnchors(t *testing.T) {
	routed := Service{Route: "a.com", Port: 80, HealthPath: "/h"}
	tests := []struct {
		name    string
		content string
		want    map[string]Service
	}{
		{"alias of a service", "services:\n  one: &one {x-tandem: {role: stateful}}\n  two: *one",
			map[string]Service{"one": {Role: "stateful"}, "two": {Role: "stateful"}}},
		{"merge in a service", "x-base: &base\n  x-tandem: {route: a.com, port: 80, health_path: /h}\nservices:\n  web:\n    <<: *base",
			map[string]Service{"web": routed}},
		{"merge in x-tandem", "x-base: &base {port: 80, health_path: /h}\nservices:\n  web:\n    x-tandem: {<<: *base, route: a.com}",
			map[string]Service{"web": routed}},
		{"own value beats merged", "x-base: &base {port: 1, health_path: /h}\nservices:\n  web:\n    x-tandem: {<<: *base, route: a.com, port: 80}",
			map[string]Service{"web": routed}},
		{"alias as a value", "x-port: &port 80\nservices:\n  web:\n    x-tandem: {route: a.com, port: *port, health_path: /h}",
			map[string]Service{"web": routed}},
		{"merge under services", "x-all: &all\n  db: {x-tandem: {role: stateful}}\nservices:\n  <<: *all\n  web:",
			map[string]Service{"db": {Role: "stateful"}, "web": {}}},
		{"null build alias", "x-none: &none\nservices:\n  web: {build: *none}",
			map[string]Service{"web": {}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(writeCompose(t, top+tt.content))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Services, tt.want) {
				t.Errorf("got %+v, want %+v", got.Services, tt.want)
			}
		})
	}
}

func TestLoadServiceProblemsInOrder(t *testing.T) {
	path := writeCompose(t, `
x-tandem:
  app: a
services:
  web:
    build: .
    x-tandem: {route: APP.example.com, port: 80, health_path: /}
  api:
    x-tandem: {route: app.example.com, port: 80, health_path: /}
  db:
    x-tandem: {role: x, prot: 1}
  mail: hello
`)
	want := "problems in " + path + `:
no server config found in x-tandem
line 11: service db: unknown setting "prot" in x-tandem
line 11: service db: role must be stateful, or left out
line 12: service mail: must be a block of settings, not a list or plain text
line 6: service web: build is not supported, use a ready-made image instead
line 7: service web: route app.example.com is already used by service api`

	// Repeat, because a random map order would only fail some of the time.
	for range 20 {
		_, err := Load(path)
		if err == nil {
			t.Fatal("expected an error")
		}
		if err.Error() != want {
			t.Fatalf("got error %q, want %q", err, want)
		}
		checkNoGoNames(t, err)
	}
}
