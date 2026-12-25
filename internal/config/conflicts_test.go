package config

import (
	"strings"
	"testing"
)

const tail = " is not on the server, and Tandem cannot copy files yet; use a full path such as /srv/data"

// problemsOf returns the lines of err after the "problems in <path>:" line.
func problemsOf(path string, err error) string {
	if err == nil {
		return ""
	}
	return strings.TrimPrefix(err.Error(), "problems in "+path+":\n")
}

func TestLoadUnsupported(t *testing.T) {
	const extends = "service web: extends is not supported yet"
	tests := []struct {
		name    string
		content string // starts on line 4
		wantErr string
	}{
		{"include", "include:\n  - other.yml", "line 4: include is not supported yet"},
		{"jobs", "jobs:\n  migrate: {image: a}", "line 4: jobs is not supported yet"},
		{"extends", "services:\n  web:\n    extends:\n      service: api", "line 6: " + extends},
		{"aliased service", "x-web: &web\n  extends: {service: api}\nservices:\n  web: *web", "line 5: " + extends},
		{"merged extends", "x-web: &web\n  extends: {service: api}\nservices:\n  web:\n    <<: *web", "line 5: " + extends},
		{"all left empty", "include:\njobs: ~\nservices:\n  web: {extends: }", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeCompose(t, top+tt.content)
			_, err := Load(path)
			if got := problemsOf(path, err); got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
		})
	}
}

// pair is a compose file with a release service web and a stateful service db,
// with one more setting each.
func pair(web, db string) string {
	return "services:\n  web:\n    image: a\n    " + web +
		"\n  db:\n    image: a\n    x-tandem: {role: stateful}\n    " + db
}

func TestSplitConflicts(t *testing.T) {
	other := func(service, setting, used string) string {
		return "service " + service + ": " + setting + " cannot use service " + used + ", because Tandem puts it in another file"
	}
	const (
		fixedName = "network front: a release service cannot use a network with a fixed name, because two releases would share it"
		addresses = "network front: a release service cannot use a network with fixed addresses, because two releases would clash"
		fromEnv   = ": environment is not supported, because Docker would look for the value on the server; use the service's environment instead"
		front     = "\nnetworks:\n  front: "
	)
	tests := []struct {
		name    string
		content string // after top
		wantErr string
	}{
		{"relative bind", pair("volumes: ['./nginx.conf:/c']", ""), "service web: ./nginx.conf" + tail},
		{"bind in home", pair("", "volumes: ['~/x:/c']"), "service db: ~/x" + tail},
		{"current folder", pair("volumes: ['.:/c']", ""), "service web: ." + tail},
		{"long bind", pair("volumes: [{type: bind, source: rel/x, target: /c}]", ""), "service web: rel/x" + tail},
		{"secret file", pair("secrets: [key]", "") + "\nsecrets:\n  key: {file: ./key.txt}", "secret key: ./key.txt" + tail},
		{"config file", pair("configs: [site]", "") + "\nconfigs:\n  site: {file: ~/site}", "config site: ~/site" + tail},
		{"secret environment", pair("secrets: [key]", "") + "\nsecrets:\n  key: {environment: KEY}", "secret key" + fromEnv},
		{"config environment", pair("", "configs: [site]") + "\nconfigs:\n  site: {environment: SITE}", "config site" + fromEnv},
		{"links", pair("links: ['db:alias']", ""), other("web", "links", "db")},
		{"links from stateful", pair("", "links: [web]"), other("db", "links", "web")},
		{"volumes_from", pair("volumes_from: ['db:ro']", ""), other("web", "volumes_from", "db")},
		{"network_mode", pair("network_mode: service:db", ""), other("web", "network_mode", "db")},
		{"pid", pair("pid: service:db", ""), other("web", "pid", "db")},
		{"ipc from stateful", pair("", "ipc: service:web"), other("db", "ipc", "web")},
		{"depends_on from stateful", pair("", "depends_on: [web]"), other("db", "depends_on", "web")},
		{"host network", pair("network_mode: host", ""), "service web: network_mode host is not supported, because two releases would use the same ports"},
		{"named network", pair("networks: [front]", "networks: [front]") + front + "{name: mine}", fixedName},
		{"external network", pair("networks: [front]", "") + front + "{external: true}", fixedName},
		{"named default network", pair("", "") + "\nnetworks:\n  default: {name: mine}",
			"network default: a release service cannot use a network with a fixed name, because two releases would share it"},
		{"fixed addresses", pair("networks: [front]", "") + front + "{ipam: {config: [{subnet: 10.1.0.0/24}]}}", addresses},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeCompose(t, top+tt.content)
			_, err := Split(path, "shop", "1")
			if got := problemsOf(path, err); got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
		})
	}
}

func TestSplitAllowed(t *testing.T) {
	two := func(web string) string {
		return "services:\n  api: {image: a}\n  web:\n    image: a\n    " + web
	}
	tests := []struct {
		name    string
		content string // after top
	}{
		{"absolute bind", pair("volumes: ['/srv/a:/a']", "volumes: ['/srv/b:/b']")},
		{"named volume and tmpfs", pair("volumes: [data:/a, {type: tmpfs, target: /t}]", "") + "\nvolumes:\n  data:"},
		{"database on an external network", pair("", "networks: [front]") + "\nnetworks:\n  front: {external: true}"},
		{"links between release services", two("links: [api]")},
		{"network_mode of a release service", two("network_mode: service:api")},
		{"volumes_from a container", pair("volumes_from: ['container:db:ro']", "")},
		{"config with content", pair("configs: [site]", "") + "\nconfigs:\n  site: {content: hello}"},
		{"depends_on the database", pair("depends_on: [db]", "")},
		{"host network for a database", pair("", "network_mode: host")},
		{"unused secret", pair("", "") + "\nsecrets:\n  key: {file: ./key.txt}"},
		{"inactive profile", pair("", "") + "\n  debug: {image: a, profiles: [debug], volumes: ['./x:/x']}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			split(t, writeCompose(t, top+tt.content))
		})
	}
}

func TestSplitConflictsInOrder(t *testing.T) {
	path := writeCompose(t, top+`
services:
  web:
    image: a
    volumes: ["./b:/b", "./a:/a"]
    links: [db]
    networks: [front, back]
    secrets: [key]
    configs: [site]
  db:
    image: a
    x-tandem: {role: stateful}
    depends_on: [api]
    volumes_from: [old]
  api: {image: a, network_mode: host}
  old: {image: a}
networks:
  front: {name: f, ipam: {config: [{subnet: 10.1.0.0/24}]}}
  back: {external: true}
secrets:
  key: {file: ./key}
configs:
  site: {environment: SITE}
`)
	const (
		another = ", because Tandem puts it in another file\n"
		name    = ": a release service cannot use a network with a fixed name, because two releases would share it\n"
	)
	want := "service api: network_mode host is not supported, because two releases would use the same ports\n" +
		"service db: volumes_from cannot use service old" + another +
		"service db: depends_on cannot use service api" + another +
		"service web: ./b" + tail + "\n" +
		"service web: ./a" + tail + "\n" +
		"service web: links cannot use service db" + another +
		"network back" + name +
		"network front" + name +
		"network front: a release service cannot use a network with fixed addresses, because two releases would clash\n" +
		"secret key: ./key" + tail + "\n" +
		"config site: environment is not supported, because Docker would look for the value on the server; use the service's environment instead"

	// Repeat, because a random map order would only fail some of the time.
	for range 20 {
		_, err := Split(path, "shop", "1")
		if got := problemsOf(path, err); got != want {
			t.Fatalf("got error %q, want %q", got, want)
		}
	}
}

func TestSplitHidesPathFromPlaceholder(t *testing.T) {
	t.Setenv("TANDEM_TEST_PATH", "./fake-secret-path")
	path := writeCompose(t, top+pair("volumes: ['${TANDEM_TEST_PATH}:/a']\n    secrets: [key]", "")+
		"\nsecrets:\n  key: {file: '${TANDEM_TEST_PATH}'}")

	_, err := Split(path, "shop", "1")
	want := "service web: a path" + tail + "\nsecret key: a path" + tail
	if got := problemsOf(path, err); got != want {
		t.Errorf("got error %q, want %q", got, want)
	}
}

func TestSplitRouteConflicts(t *testing.T) {
	const route = "x-tandem: {route: a.com, port: 80, health_path: /}"
	tests := []struct {
		name     string
		services string
		wantErr  string
	}{
		{"stateful", "  db: {image: a, x-tandem: {role: stateful, route: a.com, port: 80, health_path: /}}",
			"service db: a stateful service cannot have a route yet"},
		{"network_mode", "  web:\n    image: a\n    network_mode: bridge\n    " + route,
			"service web: a route cannot be used with network_mode"},
		{"network name", "  web: {image: a, networks: [tandem-edge]}\nnetworks:\n  tandem-edge:",
			"network tandem-edge: the name is used by Tandem, choose another one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeCompose(t, top+"services:\n"+tt.services)
			_, err := Split(path, "shop", "1")
			if got := problemsOf(path, err); got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
		})
	}
}
