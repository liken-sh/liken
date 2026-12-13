#!/usr/bin/env bash
# Drill 05: the driver reports how many bytes a volume uses. The
# kubelet's stats summary includes the volume's used bytes, because the
# driver implements NodeGetVolumeStats, and the node plugin's metrics
# port serves per_node_csi_copy_bytes for the same volume.
set -euo pipefail

LAB="$(cd "$(dirname "$0")/.." && pwd)"
KUBECTL="$LAB/kubectl"

IMAGE="${IMAGE:-debian:sid-slim}"
NODE="${NODE:-node-1}"
DRIVER_NAMESPACE="${DRIVER_NAMESPACE:-liken-system}"
NAMESPACE=drill-05
HANDLE=drill-05-store

READY_DEADLINE="${READY_DEADLINE:-240}"
# The kubelet refreshes a volume's stats about once a minute, so the
# deadline is several minutes.
STATS_DEADLINE="${STATS_DEADLINE:-360}"
CALL_TIMEOUT="${CALL_TIMEOUT:-30s}"

kube() {
	"$KUBECTL" --request-timeout="$CALL_TIMEOUT" "$@"
}

cleanup() {
	local status=$?
	kube delete namespace "$NAMESPACE" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	kube delete persistentvolume "$HANDLE" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	return "$status"
}
trap cleanup EXIT

# used_bytes prints the used bytes that the kubelet's stats summary
# reports for the claim, or 0 when the summary has no entry for it yet.
used_bytes() {
	kube get --raw "/api/v1/nodes/$NODE/proxy/stats/summary" 2>/dev/null |
		python3 -c '
import json, sys
summary = json.load(sys.stdin)
for pod in summary.get("pods", []):
    for volume in pod.get("volume", []):
        claim = volume.get("pvcRef", {})
        if claim.get("namespace") == sys.argv[1] and claim.get("name") == "store":
            print(volume.get("usedBytes", 0))
            raise SystemExit
print(0)
' "$NAMESPACE"
}

# The kubelet's stats summary has no watch, so retry the request
# until it reports used bytes or the deadline passes.
wait_for_stats() {
	local deadline used
	deadline=$(($(date +%s) + STATS_DEADLINE))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		used="$(used_bytes || echo 0)"
		if [ "${used:-0}" -eq 1048576 ]; then
			echo "drill 05: the kubelet reports $used bytes used"
			return 0
		fi
		sleep 5
	done
	echo "drill 05: the kubelet did not report 1048576 bytes within ${STATS_DEADLINE}s" >&2
	echo "drill 05: FAIL" >&2
	return 1
}

echo "drill 05: the node"
kube get nodes

echo "drill 05: the volume, its claim, and a pod that fills it"
kube create namespace "$NAMESPACE" >/dev/null 2>&1 || true
kube apply -f - >/dev/null <<YAML
apiVersion: v1
kind: PersistentVolume
metadata:
  name: $HANDLE
spec:
  storageClassName: per-node
  accessModes: [ReadWriteMany]
  capacity: {storage: 1Gi}
  persistentVolumeReclaimPolicy: Retain
  claimRef:
    namespace: $NAMESPACE
    name: store
  csi:
    driver: per-node.liken.sh
    volumeHandle: $HANDLE
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: store
  namespace: $NAMESPACE
spec:
  storageClassName: per-node
  accessModes: [ReadWriteMany]
  resources: {requests: {storage: 1Gi}}
---
apiVersion: v1
kind: Pod
metadata:
  name: writer
  namespace: $NAMESPACE
spec:
  restartPolicy: Never
  tolerations:
    - operator: Exists
  containers:
    - name: writer
      image: $IMAGE
      command: ["sh", "-c", "trap 'exit 0' TERM; sleep infinity & wait"]
      volumeMounts:
        - name: data
          mountPath: /data
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: store
YAML
kube wait -n "$NAMESPACE" --for=condition=Ready pod/writer --timeout="${READY_DEADLINE}s"

echo "drill 05: the pod writes a megabyte"
kube exec -n "$NAMESPACE" writer -- \
	dd if=/dev/zero of=/data/block bs=1024 count=1024 status=none

echo "drill 05: the kubelet's stats summary reports the copy"
wait_for_stats

echo "drill 05: the plugin's metrics port responds"
plugin="$(kube get pods -n "$DRIVER_NAMESPACE" -l app=per-node-csi-driver-node \
	-o jsonpath='{.items[0].metadata.name}')"
metrics="$(kube get --raw \
	"/api/v1/namespaces/$DRIVER_NAMESPACE/pods/$plugin:9200/proxy/metrics")"
if ! awk -v series="per_node_csi_copy_bytes{volume=\"$HANDLE\"}" '
	$1 == series && $2 == 1048576 { print; found = 1 }
	END { exit !found }
' <<<"$metrics"; then
	echo "drill 05: the metrics port did not report 1048576 bytes for $HANDLE" >&2
	grep per_node_csi_copy_bytes <<<"$metrics" >&2 || true
	echo "drill 05: FAIL" >&2
	exit 1
fi

echo "drill 05: PASS"
