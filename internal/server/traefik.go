package server

import _ "embed" // for go:embed

// traefikCompose is the compose file that runs Traefik on the server. It must
// end with a newline, so that EOF in the script below is on its own line.
//
//go:embed traefik.yaml
var traefikCompose string

// Compose leaves a container that already matches the file alone, so running
// this script again changes nothing. The quotes around EOF stop the shell from
// changing the file.
var traefikScript = scriptStart + `run mkdir -p /var/lib/tandem/traefik/routes
run tee /var/lib/tandem/traefik/compose.yaml >/dev/null <<'EOF'
` + traefikCompose + `EOF
run docker compose --progress quiet -f /var/lib/tandem/traefik/compose.yaml up -d --wait --wait-timeout 90
`

// StartTraefik makes sure that Traefik runs on the server at address.
func StartTraefik(address string) error {
	_, err := Run(address, traefikScript)
	return err
}
