package server

import (
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	const (
		ubuntu = "system ubuntu\n"
		ready  = ubuntu + "docker 29.9.3\n"
		nginx  = `LISTEN 0      4096   0.0.0.0:80 0.0.0.0:* users:(("nginx",pid=1857,fd=3),("systemd",pid=1,fd=105))` + "\n" +
			`LISTEN 0      4096   [::]:80 [::]:* users:(("nginx",pid=1857,fd=4))` + "\n"
		caddy    = `LISTEN 0      4096   *:443 *:* users:(("caddy",pid=900,fd=7))` + "\n"
		noName   = "LISTEN 0      4096   127.0.0.1:443 0.0.0.0:*\n"
		running  = ready + "traefik running\n"
		proxy80  = `LISTEN 0      4096   0.0.0.0:80 0.0.0.0:* users:(("docker-proxy",pid=2001,fd=7))` + "\n"
		proxy443 = `LISTEN 0      4096   [::]:443 [::]:* users:(("docker-proxy",pid=2002,fd=7))` + "\n"
		problems = "problems on my-server:\n"
		debian   = "docker is not installed, and Tandem can install it only on Ubuntu. See https://docs.docker.com/engine/install/"
		tooOld   = " is too old, Tandem needs 28 or newer. Upgrade it first"
	)
	tests := []struct {
		name    string
		output  string
		want    string
		wantErr string
	}{
		{"ready", ready, "29.9.3", ""},
		{"oldest allowed", ubuntu + "docker 28.0.0\n", "28.0.0", ""},
		{"missing on Ubuntu", ubuntu, "", ""},
		{"missing on Debian", "system debian\n", "", problems + debian},
		{"old", ubuntu + "docker 27.5.1\n", "", problems + "docker 27.5.1" + tooOld},
		{"old with suffix", ubuntu + "docker 20.10.24+dfsg1\n", "", problems + "docker 20.10.24+dfsg1" + tooOld},
		{"both ports", ready + caddy + nginx, "", problems + "port 80 is already used by nginx\nport 443 is already used by caddy"},
		{"no process name", ready + noName, "", problems + "port 443 is already used"},
		{"our Traefik", running + proxy80 + proxy443, "29.9.3", ""},
		{"another container", ready + proxy80, "", problems + "port 80 is already used by docker-proxy"},
		{"our Traefik and nginx", running + proxy80 + strings.ReplaceAll(nginx, ":80 ", ":443 "), "", problems + "port 443 is already used by nginx"},
		{"unreadable version", ubuntu + "docker \n", "", problems + `cannot read the Docker version ""`},
		{"several", "system debian\n" + nginx + noName, "", problems + debian + "\nport 80 is already used by nginx\nport 443 is already used"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FAKE_STDOUT", tt.output)
			fakeSSH(t, `printf %s "$FAKE_STDOUT"`)

			got, err := Check("my-server")
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if got != tt.want || gotErr != tt.wantErr {
				t.Errorf("got %q and error %q, want %q and %q", got, gotErr, tt.want, tt.wantErr)
			}
		})
	}
}
