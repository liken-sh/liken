#!/usr/bin/env bash
# The node DaemonSet has no Service, so the API server proxies the
# request to its pod.
driver_metrics() {
	local endpoint
	endpoint="$(kube get pods -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node \
		-o jsonpath='{.items[0].metadata.name}{":"}{.items[0].spec.containers[?(@.name=="driver")].ports[?(@.name=="metrics")].containerPort}')" || return 1
	[[ $endpoint == ?*:[0-9]* ]] || return 1
	kube get --raw "/api/v1/namespaces/$DRIVER_NAMESPACE/pods/$endpoint/proxy/metrics"
}

# The HTTP endpoint has no change feed. The driver can post an Event
# before it sets the gauge, so retry the scrape until the deadline.
wait_for_metric() {
	local pattern="$1" seconds="$2" what="$3" limit
	limit=$((SECONDS + seconds))
	while ((SECONDS < limit)); do
		if driver_metrics | grep -E -- "${pattern}$" >/dev/null; then
			echo "$NAMESPACE metrics report $what"
			return 0
		fi
		sleep 3
	done
	echo "$NAMESPACE metrics did not report $what within ${seconds}s" >&2
	driver_metrics | grep git_csi >&2 || true
	driver_log | tail -n 40 >&2
	return 1
}

# A missing counter starts at zero. A failed scrape fails the drill.
demanded_pulls() {
	driver_metrics | awk -v ns="namespace=\"$NAMESPACE\"" -v vol="volume=\"$HANDLE\"" '
		/^git_csi_demanded_pulls_total\{/ && index($0, ns) && index($0, vol) { value = $NF }
		END { print value + 0 }'
}
