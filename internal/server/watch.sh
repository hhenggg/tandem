# The watcher of one release. systemd runs "watch", and tandem rollback runs
# "rollback". Every step can be interrupted and run again. The variables above
# these functions describe the release; old is 0 when there is none before it.
trap '' PIPE
exec 3>&1 >&2
umask 077
log=$folder/watch.log
tab=$(printf '\t')

lock() {
	exec 9>"$folder/lock"
	flock 9 || exit 1
}

# remove_unit takes the watcher out of systemd.
remove_unit() {
	ctl disable "$unit" || true
	rm -f "${unit_file:?}"
	ctl daemon-reload || true
}

# end_watch removes what tells that there is work left.
end_watch() {
	rm -f "${folder:?}/rolling-back" "${folder:?}/watching"
	remove_unit
}

# problem keeps the first thing that is wrong in a check.
problem() { [ -n "$bad" ] || bad=$1; }

# containers looks for containers that restarted or are not well.
containers() {
	# index, as .State.Health is an error for a container without a healthcheck.
	format='{{.Id}} {{index .Config.Labels "com.docker.compose.service"}} {{.RestartCount}} {{.State.Status}} {{with index .State "Health"}}{{.Status}}{{else}}-{{end}} {{.State.ExitCode}}'
	# When Docker does not answer, that is not the fault of the release.
	if ! ids=$(docker ps -aq --filter "label=com.docker.compose.project=$app-$release"); then
		say 'warning: could not check the containers of this release'
		return
	fi
	if [ -z "$ids" ]; then
		problem "release $release has no containers"
		return
	fi
	if ! states=$(docker inspect -f "$format" $ids); then
		say 'warning: could not check the containers of this release'
		return
	fi
	: >"$folder/restart-counts.tmp"
	while read -r id service restarts status health code; do
		before=$(awk -v id="$id" '$1 == id { print $2 }' "$folder/restart-counts" 2>/dev/null)
		if [ "$restarts" -gt "${before:-0}" ]; then
			problem "$service restarted"
		elif [ "$health" = unhealthy ]; then
			problem "$service is unhealthy"
		elif [ "$status" != running ] && [ "$status $code" != "exited 0" ]; then
			# A container that ended well is a finished job.
			problem "$service is not running"
		fi
		printf '%s %s\n' "$id" "$restarts" >>"$folder/restart-counts.tmp"
	done <<END
$states
END
	mv "$folder/restart-counts.tmp" "$folder/restart-counts"
}

# health_paths asks each health_path of the release once.
health_paths() {
	[ -f "$folder/health-$release" ] || return 0
	while IFS=$tab read -r url domain; do
		[ -n "$url" ] || continue # the file of a release without any
		service=${url#"http://$app-$release-"}
		ask "$domain" "$url" || problem "${service%%:*}: no good answer from its health_path"
	done <"$folder/health-$release"
}

# check judges the release once. It sets bad to what is wrong, and instant when
# that cannot wait. suspects are the services that failed on their requests, and
# few those with too few requests to judge now.
check() {
	bad=
	instant=
	few=' '
	before=$folder/metrics
	[ -f "$before" ] || before=/dev/null
	old_metrics=$folder/baseline
	[ -f "$old_metrics" ] || old_metrics=/dev/null
	# Without an answer nothing counts as new requests.
	docker exec tandem-traefik wget -q -T 5 -O - http://127.0.0.1:8080/metrics </dev/null >"$folder/metrics.tmp" ||
		cat "$before" >"$folder/metrics.tmp"
	verdicts=$(awk -v new="$app-$release-" -v old="$app-$old-" -v services="$services" \
		-v min="$min_requests" -v fail="$fail_rate" -v instant="$instant_rate" -v latency="$latency" \
		"$judge" part=old "$old_metrics" part=before "$before" part=now "$folder/metrics.tmp") ||
		say 'warning: could not judge the requests of this release'
	slow=
	while read -r verdict service reason; do
		case $verdict in
		instant) [ -n "$instant" ] || instant=$reason ;;
		bad) [ -n "$slow" ] || slow=$reason ;;
		few) few="$few$service " ;;
		esac
		case $verdict in instant | bad) suspects="$suspects $service" ;; esac
	done <<END
$verdicts
END
	containers
	[ -z "$slow" ] || problem "$slow"
	health_paths
}

# fail_release acts on a bad release. Argument: the reason.
fail_release() {
	if [ "$auto" = true ]; then
		say "Release $release is failing: $1"
		put "$folder/rolling-back" "$1" || exit 1
	elif [ ! -f "$folder/warned" ]; then
		: >"$folder/warned"
		message="Release $release is failing: $1. Automatic rollback is off, run tandem rollback to go back."
		say "$message"
		notify "$app: $message"
	fi
}

# observe checks every 30 seconds until the time in the file watching, or until
# the release has to be rolled back.
observe() {
	deadline=$(cat "$folder/watching")
	failed=0
	suspects=
	# Note how often the containers have restarted so far.
	bad=
	[ -f "$folder/restart-counts" ] || containers
	while :; do
		left=$((deadline - $(date +%s)))
		[ "$left" -le 30 ] || left=30
		[ "$left" -le 0 ] || sleep "$left"
		check
		if [ -n "$instant" ]; then
			fail_release "$instant"
		elif [ -n "$bad" ]; then
			failed=$((failed + 1))
			if [ "$failed" -lt "$max_failed" ]; then
				say "Check failed ($failed of $max_failed): $bad"
			else
				fail_release "$bad"
			fi
		else
			# A service that failed and now has too few requests proves nothing.
			quiet=
			for service in $suspects; do
				case $few in *" $service "*) quiet=yes ;; esac
			done
			if [ -z "$quiet" ]; then
				failed=0
				suspects=
			fi
		fi
		# Saved only now, so that a restart judges these requests again.
		mv "$folder/metrics.tmp" "$folder/metrics"
		[ ! -f "$folder/rolling-back" ] || return 0
		[ "$(date +%s)" -lt "$deadline" ] || return 0
	done
}

# stop_old stops the old release and keeps it for a rollback. Restart policies
# are saved and turned off, or a reboot would start its containers again.
stop_old() {
	ids=$(docker ps -aq --filter "label=com.docker.compose.project=$app-$old") || return 1
	# A second run must not save the policies that are turned off already.
	if [ ! -f "$folder/restarts-$old" ] && [ -n "$ids" ]; then
		format='{{.Id}} {{.HostConfig.RestartPolicy.MaximumRetryCount}} {{.HostConfig.RestartPolicy.Name}}'
		states=$(docker inspect -f "$format" $ids) || return 1
		printf '%s\n' "$states" | awk '{
			policy = $3 == "" ? "no" : $3
			if (policy == "on-failure" && $2 > 0) policy = policy ":" $2
			print $1, policy
		}' >"$folder/restarts.tmp" || return 1
		mv "$folder/restarts.tmp" "$folder/restarts-$old" || return 1
	fi
	for id in $ids; do
		docker update --restart no "$id" >/dev/null || return 1
	done
	compose -f "$folder/release-$old.yaml" stop
}

# finish ends the watch of a release that stays.
finish() {
	if [ "$old" -gt 0 ] && [ -f "$folder/release-$old.yaml" ]; then
		stop_old || exit 1
		if [ -f "$folder/warned" ]; then
			say "The watch of release $release is over. Release $old is stopped, tandem rollback brings it back."
		elif [ "$bake" -gt 0 ]; then
			say "Release $release is good. Release $old is stopped, tandem rollback brings it back."
		else
			say "Release $old is stopped, tandem rollback brings it back."
		fi
	fi
	for file in "$folder"/release-*.yaml; do
		number=${file##*/release-}
		number=${number%.yaml}
		if [ "$number" != "$release" ] && [ "$number" != "$old" ]; then
			remove "$number" || say "warning: could not remove release $number, the next deploy tries again"
		fi
	done
	put "$folder/result" ok || exit 1
	# After the message that it is failing, this one would be misleading.
	[ -f "$folder/warned" ] || notify "$app: release $release is live"
	end_watch
}

# bring_back starts the old release again. why says what went wrong.
bring_back() {
	why="its containers did not start"
	if [ -f "$folder/restarts-$old" ]; then
		while read -r id policy; do
			docker update --restart "$policy" "$id" >/dev/null || return 1
		done <"$folder/restarts-$old"
	fi
	# The database may have been made again, which takes it off the networks.
	if [ -f "$folder/links-$old" ]; then . "$folder/links-$old" || return 1; fi
	if docker network inspect "$app-${old}_tandem-edge" >/dev/null 2>&1; then
		join "$app-${old}_tandem-edge" tandem-traefik || return 1
	fi
	# --no-deps keeps finished one-off jobs from running again. Without any
	# names, compose would start everything.
	running=$(cat "$folder/running-$old") || return 1
	if [ -n "$running" ]; then
		compose -f "$folder/release-$old.yaml" up -d --no-deps --no-recreate --pull never --wait --wait-timeout 120 $running || return 1
	fi
	[ -f "$folder/health-$old" ] || return 0
	while IFS=$tab read -r url domain; do
		[ -n "$url" ] || continue
		service=${url#"http://$app-$old-"}
		why="${service%%:*}: no good answer from its health_path"
		healthy "$domain" "$url" "$why" || return 1
	done <"$folder/health-$old"
}

# go_back sends the traffic to the old release and removes the new one.
go_back() {
	reason=$(cat "$folder/rolling-back")
	say "Going back to release $old..."
	if ! bring_back; then
		say "Could not go back to release $old: $why"
		put "$folder/result" "failed: could not go back to release $old: $why"
		record "release $release could not be rolled back to release $old: $why"
		notify "$app: could not go back to release $old, release $release is still live"
		end_watch
		exit 1
	fi
	rm -f "${folder:?}/restarts-${old:?}"
	# The routes go back before current does, as when a switch fails.
	if [ -f "$folder/routes-previous.yml" ]; then
		cp "$folder/routes-previous.yml" "$routes/$app.yml.tmp" || exit 1
		chmod 644 "$routes/$app.yml.tmp"
		mv "$routes/$app.yml.tmp" "$routes/$app.yml" || exit 1
		if ! ready "http://127.0.0.1:8080/release/$app-$old"; then
			say "Traefik did not take the old routes, trying again"
			# systemd runs the watcher again, which goes on from here.
			ctl start --no-block "$unit"
			exit 1
		fi
	else
		rm -f "${routes:?}/${app:?}.yml"
	fi
	put "$folder/current" "$old" || exit 1
	say "Release $old is live again."

	if [ -f "$folder/release-$release.yaml" ]; then
		say "The last log lines of release $release:"
		say "$(compose -f "$folder/release-$release.yaml" logs --tail 20 --no-color 2>&1)"
		if [ -n "$services" ]; then sleep "$drain"; fi
		remove "$release" || say "warning: could not remove release $release, the next deploy tries again"
	fi
	rm -f "${folder:?}/previous"
	grep -qF "release $release rolled back" "$folder/history" 2>/dev/null ||
		record "release $release rolled back to release $old: $reason"
	put "$folder/result" "rolled back: $reason" || exit 1
	notify "$app: release $release was rolled back to release $old. $reason"
	end_watch
}

watch() {
	if [ ! -f "$folder/watching" ]; then
		lock
		[ -f "$folder/watching" ] || remove_unit
		exit 0
	fi
	if [ ! -f "$folder/rolling-back" ] && [ "$old" -gt 0 ] && [ "$bake" -gt 0 ]; then
		observe
	fi
	# The bake gave the old release time to finish its requests, unless it is
	# shorter than the drain.
	if [ ! -f "$folder/rolling-back" ] && [ -f "$folder/routes-previous.yml" ] && [ "$drain" -gt "$bake" ]; then
		say "Giving release $old $drain_text to finish its open requests..."
		sleep $((drain - bake))
	fi
	lock
	# tandem rollback may have done the work while we waited.
	[ -f "$folder/watching" ] || exit 0
	if [ -f "$folder/rolling-back" ]; then go_back; else finish; fi
}

rollback() {
	exec 9>"$folder/lock"
	if ! flock -n 9; then
		[ ! -f "$folder/watching" ] || stop "release $release of $app is just finishing, try again in a moment"
		stop "another deploy of $app is running"
	fi
	current=$(cat "$folder/current")
	none="there is no earlier release of $app to go back to"
	[ "$old" -gt 0 ] || stop "$none"
	if [ -f "$folder/rolling-back" ]; then
		[ "$current" = "$release" ] || [ "$current" = "$old" ] || stop "$none"
	else
		[ "$current" = "$release" ] && [ -f "$folder/previous" ] || stop "$none"
	fi
	ctl stop "$unit" 2>/dev/null || true
	[ -f "$folder/rolling-back" ] || put "$folder/rolling-back" "you ran tandem rollback" || exit 1
	put "$folder/watching" "$(date +%s)" || exit 1
	# The unit finishes the rollback if the server restarts in the middle.
	cp "$folder/watch.service" "$unit_file" && ctl daemon-reload && ctl enable "$unit" || exit 1
	go_back
}

case $1 in
watch) watch ;;
rollback) rollback ;;
esac
