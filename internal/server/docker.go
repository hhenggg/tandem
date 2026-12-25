package server

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// minDocker is the oldest major version of Docker that Tandem works with.
const minDocker = 28

// scriptStart begins every script. run runs a command as root. It is a function
// because zsh, unlike sh, does not split a variable such as $sudo into words.
const scriptStart = `set -e
run() { if [ "$(id -u)" = 0 ]; then "$@"; else sudo -n "$@"; fi; }
run true || { echo "the user must be root, or able to use sudo without a password" >&2; exit 1; }
`

// checkScript prints the lines that Check reads. version has its own line so
// that set -e stops the script when Docker is not running.
const checkScript = scriptStart + `. /etc/os-release
echo "system $ID"
if command -v docker >/dev/null; then
	version=$(run docker version --format '{{.Server.Version}}')
	echo "docker $version"
	run docker ps --filter 'name=^tandem-traefik$' --format 'traefik {{.State}}'
fi
run ss -Hltnp '( sport = :80 or sport = :443 )'
`

// installScript follows https://docs.docker.com/engine/install/ubuntu.
// apt waits when Ubuntu is busy updating itself. --no-remove makes it stop
// instead of removing packages that the user has.
const installScript = scriptStart + `apt() { run env DEBIAN_FRONTEND=noninteractive apt-get -qq -o DPkg::Lock::Timeout=300 "$@"; }
apt update
apt install -y ca-certificates curl
run install -m 0755 -d /etc/apt/keyrings
run curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
run chmod a+r /etc/apt/keyrings/docker.asc
. /etc/os-release
run tee /etc/apt/sources.list.d/docker.sources >/dev/null <<EOF
Types: deb
URIs: https://download.docker.com/linux/ubuntu
Suites: $VERSION_CODENAME
Components: stable
Architectures: $(dpkg --print-architecture)
Signed-By: /etc/apt/keyrings/docker.asc
EOF
apt update
apt install -y --no-remove docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
`

// processName finds the first process in a line of ss, such as
// users:(("nginx",pid=1857,fd=3)).
var processName = regexp.MustCompile(`users:\(\("([^"]+)"`)

// Check checks that the server at address is ready for Tandem. It returns the
// Docker version, which is "" when Docker is not installed.
func Check(address string) (string, error) {
	out, err := Run(address, checkScript)
	if err != nil {
		return "", err
	}

	var system, version string
	installed := false
	traefik := false            // whether Tandem's own Traefik runs
	used := map[string]string{} // port -> process name, "" when not known
	for line := range strings.SplitSeq(out, "\n") {
		first, rest, _ := strings.Cut(line, " ")
		switch first {
		case "system":
			system = rest
		case "docker":
			version, installed = rest, true
		case "traefik":
			traefik = true
		case "LISTEN":
			// The fourth field is the local address, such as 0.0.0.0:80 or [::]:80.
			fields := strings.Fields(line)
			if len(fields) < 4 {
				continue
			}
			port := fields[3][strings.LastIndex(fields[3], ":")+1:]
			if used[port] == "" {
				used[port] = ""
				if match := processName.FindStringSubmatch(line); match != nil {
					used[port] = match[1]
				}
			}
		}
	}

	var problems []error
	if installed {
		text, _, _ := strings.Cut(version, ".")
		major, err := strconv.Atoi(text)
		if err != nil {
			problems = append(problems, fmt.Errorf("cannot read the Docker version %q", version))
		} else if major < minDocker {
			problems = append(problems, fmt.Errorf("docker %s is too old, Tandem needs %d or newer. Upgrade it first", version, minDocker))
		}
	} else if system != "ubuntu" {
		problems = append(problems, errors.New("docker is not installed, and Tandem can install it only on Ubuntu. See https://docs.docker.com/engine/install/"))
	}
	for _, port := range []string{"80", "443"} {
		process, busy := used[port]
		// Docker holds the ports of a container through docker-proxy.
		if !busy || (traefik && process == "docker-proxy") {
			continue
		}
		if process != "" {
			process = " by " + process
		}
		problems = append(problems, fmt.Errorf("port %s is already used%s", port, process))
	}
	if len(problems) > 0 {
		return "", fmt.Errorf("problems on %s:\n%w", address, errors.Join(problems...))
	}
	return version, nil
}

// InstallDocker installs Docker on the server at address, which must run Ubuntu.
func InstallDocker(address string) error {
	_, err := Run(address, installScript)
	return err
}
