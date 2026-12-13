#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR/..
# Drill 03. Two pods in two namespaces mount one repository inline.
#
# A push to the forge reaches both pods within the pull interval. With
# the forge stopped, a volume with offline: allowStale mounts the node's
# copy, and a volume with offline: refuse fails to mount until the
# forge returns.
set -euo pipefail

LAB="$(cd "$(dirname "$0")/.." && pwd)"
KUBECTL="$LAB/kubectl"
source "$LAB/drills/events.sh"
source "$LAB/drills/greeting.sh"

# The forge runs on the host. The guest reaches it at the gateway
# address of QEMU's user-mode network.
GUEST_FORGE="git://10.0.2.2:9418/hello.git"
HOST_FORGE="$LAB/forge/hello.git"

# An image that the lab has already pulled, so the drill does not wait
# on a registry.
IMAGE="${IMAGE:-debian:sid-slim}"
DRIVER_NAMESPACE="${DRIVER_NAMESPACE:-liken-system}"
PULL="${PULL:-15s}"

# The deadline of each wait, in seconds, and the timeout of each kubectl
# request.
READY_DEADLINE="${READY_DEADLINE:-240}"
REACH_DEADLINE="${REACH_DEADLINE:-180}"
EVENT_DEADLINE="${EVENT_DEADLINE:-180}"
CALL_TIMEOUT="${CALL_TIMEOUT:-30s}"

NAMESPACES=(drill-03-a drill-03-b drill-03-stale drill-03-refuse)
WORK="$LAB/guests/drill-03"

kube() {
	"$KUBECTL" --request-timeout="$CALL_TIMEOUT" "$@"
}

# Runs on exit, whether the drill passes or fails, and starts the forge
# again in case the drill stopped it.
cleanup() {
	local status=$?
	for namespace in "${NAMESPACES[@]}"; do
		kube delete namespace "$namespace" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	done
	rm -rf "$WORK"
	make -C "$LAB" forge >/dev/null 2>&1 || true
	return "$status"
}
trap cleanup EXIT

# Creates a namespace with a pod that mounts the repository as an
# inline CSI volume.
reader() {
	local namespace="$1" offline="$2"
	kube create namespace "$namespace" >/dev/null
	kube apply -n "$namespace" -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: reader
spec:
  restartPolicy: Never
  tolerations:
    - operator: Exists
  containers:
    - name: reader
      image: $IMAGE
      command: ["sh", "-c", "trap 'exit 0' TERM; sleep infinity & wait"]
      volumeMounts:
        - name: hello
          mountPath: /hello
          readOnly: true
  volumes:
    - name: hello
      csi:
        driver: git.liken.sh
        readOnly: true
        volumeAttributes:
          url: $GUEST_FORGE
          ref: main
          pull: $PULL
          offline: $offline
YAML
}

echo "drill 03: the node"
kube get nodes

echo "drill 03: the forge, with hello on it"
make -C "$LAB" forge
make -C "$LAB" repo NAME=hello

echo "drill 03: two pods in two namespaces"
reader drill-03-a refuse
reader drill-03-b refuse
for namespace in drill-03-a drill-03-b; do
	kube wait -n "$namespace" --for=condition=Ready pod/reader --timeout="${READY_DEADLINE}s"
done
watch_greeting drill-03-a reader hello
watch_greeting drill-03-b reader hello

echo "drill 03: a push to the forge"
rm -rf "$WORK"
git clone --quiet "$HOST_FORGE" "$WORK"
sed -i 's/^greeting: .*/greeting: goodbye/' "$WORK/greeting.yaml"
git -C "$WORK" add greeting.yaml
git -C "$WORK" -c user.name=lab -c user.email=lab@liken.sh commit --quiet -m "goodbye"
git -C "$WORK" push --quiet origin main

echo "drill 03: the push reaches both pods inside $PULL"
watch_greeting drill-03-a reader goodbye
watch_greeting drill-03-b reader goodbye

echo "drill 03: the forge stops"
make -C "$LAB" forge-stop

echo "drill 03: a stale publish starts, and a refused one does not"
reader drill-03-stale allowStale
reader drill-03-refuse refuse
kube wait -n drill-03-stale --for=condition=Ready pod/reader --timeout="${READY_DEADLINE}s"
watch_greeting drill-03-stale reader goodbye
wait_for_event drill-03-refuse '^GitVolumeRefused git fetch ' 'involvedObject.kind=Pod,involvedObject.name=reader'
phase="$(kube get -n drill-03-refuse pod/reader -o jsonpath='{.status.phase}')"
if [ "$phase" = Running ]; then
	echo "drill 03: the refused pod is running, and it must not be" >&2
	exit 1
fi

echo "drill 03: the forge returns"
make -C "$LAB" forge
kube wait -n drill-03-refuse --for=condition=Ready pod/reader --timeout="${READY_DEADLINE}s"
watch_greeting drill-03-refuse reader goodbye

# kubectl top needs a metrics server. The drill passes without one.
echo "drill 03: the plugin's memory"
kube top pod -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node ||
	echo "drill 03: no metrics server in this lab"

echo "drill 03: passed"
