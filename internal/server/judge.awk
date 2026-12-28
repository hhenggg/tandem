# Says for each routed service how it did since the last check, from Traefik's
# metrics. The files come with part=old (the old release, just before the
# switch), part=before (the previous check) and part=now. Each line printed is
# "verdict service reason", and the verdict is instant, bad, good or few.
#
# Optional: shared=1 means both releases get traffic now (split is taken by awk).
# The old release, number old_number, is then compared over the same time, and
# speed since part=start, the metrics when this step began, once both have
# speed_min requests. next_file gets what the next check must use as
# part=before. With one of these it may also print "good service
# speed-not-judged", and a shared run "reset - " when Traefik restarted, so that
# part=start has to be emptied.
function label(name) {
	if (!match($0, "[{,]" name "=\"[^\"]*\"")) return ""
	return substr($0, RSTART + length(name) + 3, RLENGTH - length(name) - 4)
}

/^traefik_service_requests_total[{]/ {
	service = label("service")
	total[part, service] += $NF
	if (label("code") ~ /^5/) errors[part, service] += $NF
	keep(service)
}

/^traefik_service_request_duration_seconds_bucket[{]/ {
	le = label("le")
	bucket[part, label("service"), le] += $NF
	if (le != "+Inf") bounds[le] = le + 0
	keep(label("service"))
}

function keep(service) {
	line[part, service, ++lines[part, service]] = $0
}

# Traefik counts from 0 again after a restart. part=start can be newer than
# part=before, which is kept while there are too few requests.
function went_down(service) {
	return total["now", service] < total["before", service] ||
		(shared && total["now", service] < total["start", service])
}

function write(part, service,    i) {
	for (i = 1; i <= lines[part, service]; i++) print line[part, service, i] > next_file
}

# p95 is the time that 95% of the requests stayed within, in seconds. Only the
# requests after the metrics from count, or all when from is "".
function p95(part, service, from,    want, low, below, i, le, count) {
	want = 0.95 * (bucket[part, service, "+Inf"] - bucket[from, service, "+Inf"])
	for (i = 1; i <= size; i++) {
		le = sorted[i]
		count = bucket[part, service, le] - bucket[from, service, le]
		if (count >= want && count > below) return low + (le - low) * (want - below) / (count - below)
		low = le + 0
		below = count
	}
	return low # slower than the highest bound
}

END {
	for (le in bounds) {
		for (i = ++size; i > 1 && sorted[i - 1] + 0 > bounds[le]; i--) sorted[i] = sorted[i - 1]
		sorted[i] = le
	}
	n = split(services, names, " ")
	# Creates the file, also when there is nothing to write.
	if (next_file != "") printf "" > next_file
	# One counter that went down means all of them started again. The old release
	# only counts while it gets traffic: without any, its counters can be dropped.
	for (i = 1; i <= n; i++)
		if (went_down(new names[i] "@file") || (shared && went_down(old names[i] "@file"))) restarted = 1
	if (shared && restarted) print "reset - "
	for (i = 1; i <= n; i++) {
		name = names[i]
		service = new name "@file"
		was = old name "@file"
		# A lower total means Traefik restarted, so it counts from 0 again.
		since = (total["now", service] >= total["before", service] && !(shared && restarted)) ? 1 : 0
		requests = total["now", service] - since * total["before", service]
		if (next_file != "") {
			# With too few requests the starting point stays, so that they add
			# up. After a restart it is too high, and nothing means 0.
			keep_from = requests < min ? "before" : "now"
			if (requests >= min || !restarted) {
				write(keep_from, service)
				write(keep_from, was)
			}
		}
		if (requests < min) {
			print "few", name
			continue
		}
		failed = errors["now", service] - since * errors["before", service]
		rate = 100 * failed / requests
		if (rate > fail) {
			printf "%s %s %s: %.1f%% of %d requests failed", (rate > instant ? "instant" : "bad"), name, name, rate, requests
			others = total["now", was] - since * total["before", was]
			if (shared && others > 0)
				printf " (release %s: %.1f%%)", old_number, 100 * (errors["now", was] - since * errors["before", was]) / others
			print ""
			continue
		}
		if (shared) {
			from = restarted ? "" : "start"
			if (bucket["now", service, "+Inf"] - bucket[from, service, "+Inf"] < speed_min ||
				bucket["now", was, "+Inf"] - bucket[from, was, "+Inf"] < speed_min) {
				print "good", name, "speed-not-judged"
				continue
			}
			slow = p95("now", service, from)
			usual = p95("now", was, from)
			when = "in release " old_number
		} else if (total["old", was] >= min) {
			slow = p95("now", service, since ? "before" : "")
			usual = p95("old", was, "")
			when = "before"
		} else {
			# Only the watcher of a canary, which sets next_file, reads the last word.
			print "good", name (next_file != "" ? " speed-not-judged" : "")
			continue
		}
		# Below 50 ms, a difference is mostly noise.
		if (slow > latency * usual && slow - usual > 0.05) {
			printf "bad %s %s: slow, 95%% of requests took up to %.0f ms, %.0f ms %s\n", name, name, slow * 1000, usual * 1000, when
			continue
		}
		print "good", name
	}
}
