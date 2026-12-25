# Says for each routed service how it did since the last check, from Traefik's
# metrics. The files come with part=old (the old release, just before the
# switch), part=before (the previous check) and part=now. Each line printed is
# "verdict service reason", and the verdict is instant, bad, good or few.
function label(name) {
	if (!match($0, "[{,]" name "=\"[^\"]*\"")) return ""
	return substr($0, RSTART + length(name) + 3, RLENGTH - length(name) - 4)
}

/^traefik_service_requests_total[{]/ {
	service = label("service")
	total[part, service] += $NF
	if (label("code") ~ /^5/) errors[part, service] += $NF
}

/^traefik_service_request_duration_seconds_bucket[{]/ {
	le = label("le")
	bucket[part, label("service"), le] += $NF
	if (le != "+Inf") bounds[le] = le + 0
}

# p95 is the time that 95% of the requests stayed within, in seconds. With
# since set to 1, only the requests after the previous check count.
function p95(part, service, since,    want, low, below, i, le, count) {
	want = 0.95 * (bucket[part, service, "+Inf"] - since * bucket["before", service, "+Inf"])
	for (i = 1; i <= size; i++) {
		le = sorted[i]
		count = bucket[part, service, le] - since * bucket["before", service, le]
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
	for (i = 1; i <= n; i++) {
		name = names[i]
		service = new name "@file"
		# A lower total means Traefik restarted, so it counts from 0 again.
		since = (total["now", service] >= total["before", service]) ? 1 : 0
		requests = total["now", service] - since * total["before", service]
		if (requests < min) {
			print "few", name
			continue
		}
		failed = errors["now", service] - since * errors["before", service]
		rate = 100 * failed / requests
		if (rate > fail) {
			printf "%s %s %s: %.1f%% of %d requests failed\n", (rate > instant ? "instant" : "bad"), name, name, rate, requests
			continue
		}
		was = old name "@file"
		if (total["old", was] >= min) {
			slow = p95("now", service, since)
			usual = p95("old", was, 0)
			# Below 50 ms, a difference is mostly noise.
			if (slow > latency * usual && slow - usual > 0.05) {
				printf "bad %s %s: slow, 95%% of requests took up to %.0f ms, %.0f ms before\n", name, name, slow * 1000, usual * 1000
				continue
			}
		}
		print "good", name
	}
}
