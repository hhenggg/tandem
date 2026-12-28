package server

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// canaryApp is release 4 of an app whose release 3 is live.
func canaryApp(routes ...Route) App {
	return App{Name: "shop", Release: 4, Previous: 3, Routes: routes}
}

var webRoute = Route{Service: "web", Domain: "app.example.com", Port: 3000}

// oldWeb is webRoute as release 3 has it.
var oldWeb = liveRoute{container: "shop-3-web", domain: "app.example.com", url: "http://shop-3-web:3000"}

// decodeYAML makes route files comparable without their layout.
func decodeYAML(t *testing.T, file []byte) map[string]any {
	t.Helper()
	var value map[string]any
	if err := yaml.Unmarshal(file, &value); err != nil {
		t.Fatalf("%v:\n%s", err, file)
	}
	return value
}

func checkCanaryFile(t *testing.T, app App, live []liveRoute, share int, want string) {
	t.Helper()
	got, err := canaryRouteFile(app, live, share)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decodeYAML(t, got), decodeYAML(t, []byte(want))) {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestLiveRoutes(t *testing.T) {
	// routeFile writes the live file, so it must be read as routeFile writes it.
	app := canaryApp(
		Route{Service: "web", Domain: "www.example.com", Port: 3000},
		Route{Service: "api", Domain: "api.example.com", Port: 8000},
	)
	app.Release = 3
	written, err := routeFile(app)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		file []byte
		want []liveRoute
	}{
		{"round trip, sorted by domain", written, []liveRoute{
			{"shop-3-api", "api.example.com", "http://shop-3-api:8000"},
			{"shop-3-web", "www.example.com", "http://shop-3-web:3000"},
		}},
		{"no file", nil, nil},
		{"other rules", []byte("http:\n  routers:\n    a:\n      rule: Path(`/x`)\n    b:\n      rule: Host(`a.example.com`) || Host(`b.example.com`)\n"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := liveRoutes(tt.file)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLiveRoutesRefuses(t *testing.T) {
	router := "http:\n  routers:\n    a:\n      rule: Host(`app.example.com`)\n"
	tests := []struct{ name, file, want string }{
		{"broken YAML", "http: [fake-secret", "not valid"},
		{"wrong type", "http: fake-secret", "not valid"},
		{"router without a service", router, "no service address"},
		{"unknown service", router + "      service: fake-secret\n", "no service address"},
		{"no servers", router + "      service: a\n  services:\n    a:\n      loadBalancer: {}\n", "no service address"},
		{"no url", router + "      service: a\n  services:\n    a:\n      loadBalancer: {servers: [{}]}\n", "no service address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := liveRoutes([]byte(tt.file))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want an error with %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "fake-secret") {
				t.Errorf("the error shows the file: %v", err)
			}
		})
	}
}

func TestCanaryRouteFile(t *testing.T) {
	checkCanaryFile(t, canaryApp(webRoute), []liveRoute{oldWeb}, 10, `
http:
  routers:
    shop-4-web:
      rule: Host(`+"`app.example.com`"+`)
      entryPoints: [websecure]
      service: shop-4_split-web
    shop-4_ready-10:
      rule: Path(`+"`/release/shop-4/10`"+`)
      entryPoints: [traefik]
      service: ping@internal
  services:
    shop-4_split-web:
      weighted:
        sticky: {cookie: {name: tandem, secure: true, httpOnly: true}}
        services:
          - {name: shop-4-web, weight: 10}
          - {name: shop-4_old-10-web, weight: 90}
    shop-4_old-10-web:
      weighted: {services: [{name: shop-3-web, weight: 1}]}
    shop-4-web: {loadBalancer: {servers: [{url: "http://shop-4-web:3000"}]}}
    shop-3-web: {loadBalancer: {servers: [{url: "http://shop-3-web:3000"}]}}
`)
}

func TestCanaryRouteFileRenamedService(t *testing.T) {
	old := liveRoute{container: "shop-3-frontend", domain: "app.example.com", url: "http://shop-3-frontend:80"}
	checkCanaryFile(t, canaryApp(webRoute), []liveRoute{old}, 50, `
http:
  routers:
    shop-4-web: {rule: Host(`+"`app.example.com`"+`), entryPoints: [websecure], service: shop-4_split-web}
    shop-4_ready-50: {rule: Path(`+"`/release/shop-4/50`"+`), entryPoints: [traefik], service: ping@internal}
  services:
    shop-4_split-web:
      weighted:
        sticky: {cookie: {name: tandem, secure: true, httpOnly: true}}
        services: [{name: shop-4-web, weight: 50}, {name: shop-4_old-50-web, weight: 50}]
    shop-4_old-50-web: {weighted: {services: [{name: shop-3-frontend, weight: 1}]}}
    shop-4-web: {loadBalancer: {servers: [{url: "http://shop-4-web:3000"}]}}
    shop-3-frontend: {loadBalancer: {servers: [{url: "http://shop-3-frontend:80"}]}}
`)
}

func TestCanaryRouteFileOneSidedDomains(t *testing.T) {
	tests := []struct {
		name string
		app  App
		live []liveRoute
		want string
	}{
		{"only in the new release", canaryApp(webRoute), nil, `
http:
  routers:
    shop-4-web: {rule: Host(` + "`app.example.com`" + `), entryPoints: [websecure], service: shop-4-web}
    shop-4_ready-10: {rule: Path(` + "`/release/shop-4/10`" + `), entryPoints: [traefik], service: ping@internal}
  services:
    shop-4-web: {loadBalancer: {servers: [{url: "http://shop-4-web:3000"}]}}
`},
		{"only in the live release", canaryApp(), []liveRoute{oldWeb}, `
http:
  routers:
    shop-3-web: {rule: Host(` + "`app.example.com`" + `), entryPoints: [websecure], service: shop-3-web}
    shop-4_ready-10: {rule: Path(` + "`/release/shop-4/10`" + `), entryPoints: [traefik], service: ping@internal}
  services:
    shop-3-web: {loadBalancer: {servers: [{url: "http://shop-3-web:3000"}]}}
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkCanaryFile(t, tt.app, tt.live, 10, tt.want)
		})
	}
}

func TestCanaryRouteFileSteps(t *testing.T) {
	wrappers := map[string]bool{}
	// Release 5 comes after release 4 failed, so release 3 is still the old one.
	for _, step := range []struct{ release, share int }{{4, 1}, {4, 10}, {4, 50}, {4, 99}, {5, 10}} {
		app, share := canaryApp(webRoute), step.share
		app.Release = step.release
		file, err := canaryRouteFile(app, []liveRoute{oldWeb}, share)
		if err != nil {
			t.Fatal(err)
		}
		var content struct {
			HTTP struct {
				Services map[string]struct {
					Weighted struct {
						Services []struct {
							Name   string
							Weight int
						}
					}
				}
			}
		}
		if err := yaml.Unmarshal(file, &content); err != nil {
			t.Fatal(err)
		}
		split := content.HTTP.Services[app.project(app.Release)+"_split-web"].Weighted.Services
		if len(split) != 2 || split[0].Weight != share || split[0].Weight+split[1].Weight != 100 {
			t.Fatalf("share %d: got %v", share, split)
		}
		// A name used in an earlier step or canary would keep its visitors on the old release.
		if wrappers[split[1].Name] {
			t.Errorf("share %d: %s is used already", share, split[1].Name)
		}
		wrappers[split[1].Name] = true
	}
}
