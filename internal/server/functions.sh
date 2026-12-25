# Shared by the deploy script and the watcher. Both set app, folder, routes and
# the notify settings. A function called in an "if" or before "||" runs without
# set -e, so each one checks its own commands.
say() {
	printf '%s\n' "$1" >&3 || true
	if [ -n "$log" ]; then printf '%s\n' "$1" >>"$log" || true; fi
}
stop() { printf '%s\n' "$1" >&2; exit 1; }
compose() { docker compose --progress quiet "$@"; }
# systemd must not get the lock, which is file 9.
ctl() { systemctl "$@" 9>&-; }

# put writes one line to a file, all at once.
put() { printf '%s\n' "$2" >"$1.tmp" && mv "$1.tmp" "$1"; }

# record adds a line to the history.
record() {
	printf '%s\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" >>"$folder/history"
}

# link puts the containers of a stateful service on a network.
# Arguments: service, network, then the --alias options.
link() {
	ids=$(compose -f "$folder/data.yaml" ps -q "$1") || return 1
	network=$2
	shift 2
	for id in $ids; do
		join "$@" "$network" "$id" || return 1
	done
}

# remove takes a release away, also one that was only half made. It must never
# delete named volumes, as all releases share them, so "down" has no -v. The one
# of "rm" deletes only unnamed volumes, which no other release can use.
remove() {
	file=$folder/release-$1.yaml
	if ! error=$(compose -f "$file" rm --stop --force -v 2>&1); then
		printf '%s\n' "$error" >&2
		return 1
	fi
	# Docker cannot delete a network that the database or Traefik is still on.
	for network in $(docker network ls -q --filter "label=com.docker.compose.project=$app-$1"); do
		for id in $(docker network inspect -f '{{range $id, $_ := .Containers}}{{$id}} {{end}}' "$network"); do
			docker network disconnect "$network" "$id" || return 1
		done
	done
	compose -f "$file" down --remove-orphans || return 1
	rm -f "${file:?}" "${folder:?}/health-${1:?}" "${folder:?}/links-${1:?}" \
		"${folder:?}/restarts-${1:?}" "${folder:?}/running-${1:?}"
}

# ask makes one request through Traefik's container. Arguments: domain, url.
ask() {
	docker exec tandem-traefik wget -q -T 5 -O /dev/null --header "Host: $1" "$2" </dev/null 2>/dev/null
}

# healthy waits until a service answers. Traefik asks, so this also shows that
# Traefik can reach it. Arguments: domain, url, message.
healthy() {
	end=$(($(date +%s) + 120))
	until ask "$1" "$2"; do
		if [ "$(date +%s)" -ge "$end" ]; then
			printf '%s\n' "$3" >&2
			return 1
		fi
		sleep 1
	done
}

# ready waits until Traefik uses the new route file.
ready() {
	end=$(($(date +%s) + 30))
	until docker exec tandem-traefik wget -q -T 2 -O /dev/null "$1" </dev/null 2>/dev/null; do
		[ "$(date +%s)" -lt "$end" ] || return 1
		sleep 0.2
	done
}

# escape makes text safe between quotes, in JSON and in a curl config.
escape() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'; }

# post sends one request. Its settings go in through stdin, as they hold secrets
# and ps shows arguments.
post() {
	printf '%s\n' "$1" | curl --config - -s -f -m 10 -o /dev/null >/dev/null 2>&1
}

# notify sends a message. A failure only warns.
notify() {
	if [ -n "$slack_url" ]; then
		body="{\"text\":\"$(escape "$1")\"}"
		request="url = \"$(escape "$slack_url")\"
header = \"Content-Type: application/json\"
data = \"$(escape "$body")\""
		post "$request" || post "$request" || say 'warning: could not send the Slack message'
	fi
	if [ -n "$telegram_token" ]; then
		request="url = \"https://api.telegram.org/bot$(escape "$telegram_token")/sendMessage\"
data-urlencode = \"chat_id=$(escape "$telegram_chat")\"
data-urlencode = \"text=$(escape "$1")\""
		post "$request" || post "$request" || say 'warning: could not send the Telegram message'
	fi
}
