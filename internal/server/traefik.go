package server

import (
	_ "embed" // for go:embed
	"strings"
)

// traefikCompose is the compose file that runs Traefik on the server, with
// TLS_EMAIL in place of the email address. It must end with a newline, so that
// EOF in the script below is on its own line.
//
//go:embed traefik.yaml
var traefikCompose string

// traefikScript returns the script that starts Traefik. Compose leaves a
// container that already matches the file alone, so running the script again
// changes nothing. The quotes around EOF stop the shell from changing the file.
// The certificates folder holds private keys, so only root can open it.
func traefikScript(email string) string {
	return scriptStart + `run mkdir -p /var/lib/tandem/traefik/routes
run install -d -m 700 /var/lib/tandem/traefik/certificates
run tee /var/lib/tandem/traefik/compose.yaml >/dev/null <<'EOF'
` + strings.ReplaceAll(traefikCompose, "TLS_EMAIL", email) + `EOF
run docker compose --progress quiet -f /var/lib/tandem/traefik/compose.yaml up -d --wait --wait-timeout 90
` + joinFunction + `# A new Traefik container has lost the networks of the apps, so join them again.
networks=$(run docker network ls -q --filter label=tandem.traefik)
for network in $networks; do
	join "$network" tandem-traefik
done
`
}

// StartTraefik makes sure that Traefik runs on the server at address. email is
// for Let's Encrypt, and must be checked already, as it goes into the script.
func StartTraefik(address, email string) error {
	_, err := Run(address, traefikScript(email))
	return err
}
