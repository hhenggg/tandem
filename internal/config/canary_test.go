package config

import (
	"slices"
	"strings"
	"testing"
)

const routedService = "\nservices:\n  web:\n    x-tandem: {route: app.example.com, port: 80, health_path: /health}"

// withRoute is a compose file with one routed service. extra starts on line 4.
func withRoute(extra string) string {
	return top + "  " + extra + routedService
}

func TestLoadCanary(t *testing.T) {
	t.Setenv("TANDEM_TEST_FIRST", "25%")
	t.Setenv("TANDEM_TEST_EMPTY", "")
	tests := []struct {
		name  string
		extra string
		want  []int
	}{
		{"left out", "", nil},
		{"empty", "canary:", nil},
		{"empty list", "canary: []", nil},
		{"empty text", `canary: ""`, nil},
		{"two steps", "canary: [10%, 50%]", []int{10, 50}},
		{"limits", "canary: [1%, 99%]", []int{1, 99}},
		{"block list", "canary:\n    - 10%\n    - 50%", []int{10, 50}},
		{"quoted", `canary: ["10%"]`, []int{10}},
		{"placeholder", "canary: [$TANDEM_TEST_FIRST, 50%]", []int{25, 50}},
		{"quoted default", `canary: ["${TANDEM_TEST_NONE:-10%}", 50%]`, []int{10, 50}},
		{"unquoted default in a block list", "canary:\n    - ${TANDEM_TEST_NONE:-10%}\n    - 50%", []int{10, 50}},
		{"empty variable with default", `canary: ["${TANDEM_TEST_EMPTY:-10%}"]`, []int{10}},
		{"number and percent sign", `canary: ["${TANDEM_TEST_NONE:-10}%"]`, []int{10}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(writeCompose(t, withRoute(tt.extra)))
			if err != nil {
				t.Fatal(err)
			}
			// slices.Equal treats nil and an empty list as equal.
			if !slices.Equal(got.Canary, tt.want) || (got.Canary == nil) != (tt.want == nil) {
				t.Errorf("got %#v, want %#v", got.Canary, tt.want)
			}
		})
	}
}

func TestLoadCanaryAlias(t *testing.T) {
	for name, content := range map[string]string{
		"whole list": "x-steps: &steps [10%, 50%]\n" + withRoute("canary: *steps"),
		"one value":  "x-first: &first 10%\n" + withRoute("canary: [*first, 50%]"),
		"merge":      "x-common: &common {canary: [10%, 50%]}\n" + withRoute("<<: *common"),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Load(writeCompose(t, content))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Canary, []int{10, 50}) {
				t.Errorf("got %v, want [10 50]", got.Canary)
			}
		})
	}
}

const (
	canaryList  = "canary must be a list, such as [10%, 50%]"
	canaryValue = "canary values must be whole percentages from 1% to 99%, such as 10% (100% always comes last, so leave it out)"
	canaryUp    = "canary values must go up, such as [10%, 50%]"
	canaryBake  = "bake must be more than 0s with canary, as each step is watched for that long (default: 5m)"
	canaryAuto  = "rollback.auto must not be false with canary, as nobody would stop a bad canary: remove rollback.auto or canary"
	canaryRoute = "canary needs a service with a route, as there is no traffic to split without one"
)

func TestLoadCanaryBadValues(t *testing.T) {
	values := []string{"10", "0.1", "0%", "100%", "101%", "05%", "10.5%", "-5%", "10 %", "ten", `""`, "~", "[10%]", "{a: b}"}
	for _, value := range values {
		t.Run(value, func(t *testing.T) {
			got := loadProblems(t, withRoute("canary: ["+value+"]"))
			if want := "line 4: " + canaryValue; got != want {
				t.Errorf("got error %q, want %q", got, want)
			}
		})
	}
}

func TestLoadCanaryErrors(t *testing.T) {
	t.Setenv("TANDEM_TEST_SECRET", "hunter2")
	t.Setenv("TANDEM_TEST_EMPTY", "")
	tests := []struct {
		name    string
		extra   string // starts on line 4
		wantErr string
	}{
		{"one percentage", "canary: 10%", "line 4: " + canaryList},
		{"block of settings", "canary: {first: 10%}", "line 4: " + canaryList},
		{"whole placeholder", "canary: ${TANDEM_TEST_SECRET}", "line 4: " + canaryList},
		{"whole empty placeholder", "canary: ${TANDEM_TEST_EMPTY}", "line 4: " + canaryList},
		{"alias to itself", "canary: &steps [*steps]", "line 4: " + canaryValue},
		{"goes down", "canary: [50%, 10%]", "line 4: " + canaryUp},
		{"same twice", "canary:\n    - 10%\n    - 10%", "line 6: " + canaryUp},
		{"each line", "canary:\n    - 50%\n    - 100%\n    - 10%", "line 6: " + canaryValue + "\nline 7: " + canaryUp},
		{"unset placeholder", "canary: [$TANDEM_TEST_NONE]", "line 4: canary uses ${TANDEM_TEST_NONE}, but TANDEM_TEST_NONE is not set"},
		{"empty placeholder", "canary: [$TANDEM_TEST_EMPTY]", "line 4: " + canaryValue},
		{"empty default", `canary: ["${TANDEM_TEST_NONE:-}"]`, "line 4: " + canaryValue},
		{"secret", "canary: [$TANDEM_TEST_SECRET]", "line 4: " + canaryValue},
		{"set twice", "canary: [10%]\n  canary: [20%]", `line 5: mapping key "canary" already defined at line 4`},

		{"bake 0s", "canary: [10%]\n  bake: 0s", "line 5: " + canaryBake},
		{"auto off", "canary: [10%]\n  rollback:\n    auto: false", "line 6: " + canaryAuto},
		{"short bake", "canary: [10%]\n  bake: 1m", "line 5: bake is too short for rollback.failed_checks, with one check every 30s (default bake: 5m)"},
		{"bad value still counts", "canary: 10%\n  bake: 0s", "line 4: " + canaryList + "\nline 5: " + canaryBake},
		{"several", "canary: [10%, 5%]\n  bake: 0s\n  rollback: {auto: false}", "line 4: " + canaryUp + "\nline 5: " + canaryBake + "\nline 6: " + canaryAuto},

		{"bad bake", "canary: [10%]\n  bake: soon", "line 5: bake must be a duration such as 5m or 30s"},
		{"negative bake", "canary: [10%]\n  bake: -1m", "line 5: bake must not be negative"},
		{"bad auto", "canary: [10%]\n  rollback: {auto: no}", "line 5: rollback.auto must be true or false"},
		{"unset auto", "canary: [10%]\n  rollback: {auto: $TANDEM_TEST_NONE}", "line 5: rollback.auto uses ${TANDEM_TEST_NONE}, but TANDEM_TEST_NONE is not set"},

		{"no canary", "bake: 0s\n  rollback: {auto: false}", ""},
		{"empty canary", "canary: []\n  bake: 0s\n  rollback: {auto: false}", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := loadProblems(t, withRoute(tt.extra))
			if got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
			if strings.Contains(got, "hunter2") {
				t.Error("the error shows the secret")
			}
		})
	}
}

func TestLoadCanaryRoutes(t *testing.T) {
	const canary = top + "  canary: [10%]\n" // services start on line 5
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{"no services", canary, "line 4: " + canaryRoute},
		{"no route", canary + "services:\n  web: {image: example.com/web}", "line 4: " + canaryRoute},
		{"one of two has a route", canary + "services:\n  web:\n    x-tandem: {route: app.example.com, port: 80, health_path: /}\n  db: {}", ""},
		// Only the real mistake is reported.
		{"bad route", canary + "services:\n  web:\n    x-tandem: {route: app, port: 80, health_path: /}", "line 7: service web: route must be a domain such as app.example.com"},
		{"misspelled route", canary + "services:\n  web:\n    x-tandem: {rout: app.example.com}", `line 7: service web: unknown setting "rout" in x-tandem`},
		{"unreadable services", canary + "services: [web]", "line 5: services must be a block of services"},
		{"include", canary + "include: [other.yml]", "line 5: include is not supported yet"},
		// The settings could not all be read, so nothing is called missing.
		{"unread file", "x-tandem:\n  app: a\n  server: s\n  canary: [10%]\n  bake: 0s\n  bake: 0s", `line 6: mapping key "bake" already defined at line 5`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := loadProblems(t, tt.content); got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
		})
	}
}

// { cannot be used in an unquoted value inside [ ], so YAML stops before Tandem
// can read the file. Quotes or a block list work.
func TestLoadCanaryUnquotedPlaceholder(t *testing.T) {
	path := writeCompose(t, withRoute("canary: [${TANDEM_TEST_NONE:-10%}, 50%]"))
	_, err := Load(path)
	want := "parse " + path + ": yaml: line 3: did not find expected ',' or ']'"
	if err == nil || err.Error() != want {
		t.Errorf("got error %v, want %q", err, want)
	}
}
