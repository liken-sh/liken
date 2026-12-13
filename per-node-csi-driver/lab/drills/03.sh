#!/usr/bin/env bash
# Drill 03: the driver refuses to mount a volume whose handle is invalid.
# The pod that mounts the volume never runs, and its Events give the
# reason.
set -euo pipefail

LAB="$(cd "$(dirname "$0")/.." && pwd)"
KUBECTL="$LAB/kubectl"

IMAGE="${IMAGE:-debian:sid-slim}"
NAMESPACE=drill-03
VOLUME=drill-03-store
# The driver uses the handle as a directory name in the store, so it
# accepts only a DNS-1123 subdomain name. A capital letter and a slash
# both break that rule.
HANDLE='Bad/Handle'

EVENT_DEADLINE="${EVENT_DEADLINE:-240}"
CALL_TIMEOUT="${CALL_TIMEOUT:-30s}"

kube() {
	"$KUBECTL" --request-timeout="$CALL_TIMEOUT" "$@"
}

cleanup() {
	local status=$?
	kube delete namespace "$NAMESPACE" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	kube delete persistentvolume "$VOLUME" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	return "$status"
}
trap cleanup EXIT

wait_for_refusal() (
	local uid stream watcher
	uid="$(kube get -n "$NAMESPACE" pod/reader -o jsonpath='{.metadata.uid}')"
	# The driver can refuse the mount before we start watching. Include
	# existing Events and match the message on the reader's own refusal.
	exec {stream}< <(exec timeout --kill-after=2 "$EVENT_DEADLINE" "$KUBECTL" \
		get events -n "$NAMESPACE" --watch \
		--field-selector="involvedObject.uid=$uid,reason=PerNodeVolumeRefused" \
		-o jsonpath='{.message}{"\n"}')
	watcher=$!
	trap 'kill "$watcher" 2>/dev/null || true; wait "$watcher" 2>/dev/null || true' EXIT
	if grep -Fm1 'DNS-1123 subdomain name' <&"$stream"; then
		return 0
	fi
	echo "drill 03: no PerNodeVolumeRefused Event mentioned DNS-1123 for pod/reader within ${EVENT_DEADLINE}s" >&2
	kube get events -n "$NAMESPACE" --sort-by=.lastTimestamp >&2 || true
	echo "drill 03: FAIL" >&2
	return 1
)

echo "drill 03: the node"
kube get nodes

echo "drill 03: a volume whose handle the driver refuses"
kube create namespace "$NAMESPACE" >/dev/null 2>&1 || true
kube apply -f - >/dev/null <<YAML
apiVersion: v1
kind: PersistentVolume
metadata:
  name: $VOLUME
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
    volumeHandle: "$HANDLE"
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
  name: reader
  namespace: $NAMESPACE
spec:
  restartPolicy: Never
  tolerations:
    - operator: Exists
  containers:
    - name: reader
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

echo "drill 03: the pod's Events give the reason"
wait_for_refusal

phase="$(kube get -n "$NAMESPACE" pod/reader -o jsonpath='{.status.phase}')"
if [ "$phase" = "Running" ]; then
	echo "drill 03: the pod is running, and it must not be" >&2
	echo "drill 03: FAIL" >&2
	exit 1
fi
echo "drill 03: the pod stays $phase"

kube get events -n "$NAMESPACE" --sort-by=.lastTimestamp | grep PerNode

echo "drill 03: PASS"
