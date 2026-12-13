#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR/..
# Drill 07. A ReadOnlyMany claim on a repository of the host's forge.
#
# Two pods in one namespace mount the claim, and a push reaches both
# within the pull interval. A write in a pod fails, and the volume of a
# pod that does not set readOnly on it fails to mount. After the
# driver's node pod is deleted, its replacement keeps serving the volume
# and follows the next push. When the last pod that uses the volume is
# deleted, the driver deletes the volume's tree from the node's store.
# With the forge stopped, a claim with offline: refuse fails to mount
# until the forge returns.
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
NAMESPACE=drill-07
PULL="${PULL:-15s}"
# The node's store keeps one tree for each volume handle, and each run
# creates the forge's repository again, so every run uses new handles.
RUN="$(date +%s)"
HANDLE="drill-07-$RUN"
OFFLINE_HANDLE="drill-07-offline-$RUN"
# The driver's store. deploy/node.yaml mounts this host directory at the
# same path in the driver container.
STORE=/var/lib/liken/pod-storage/git-csi

# The deadline of each wait, in seconds, and the timeout of each kubectl
# request.
READY_DEADLINE="${READY_DEADLINE:-240}"
REACH_DEADLINE="${REACH_DEADLINE:-180}"
EVENT_DEADLINE="${EVENT_DEADLINE:-180}"
STORE_DEADLINE="${STORE_DEADLINE:-180}"
CALL_TIMEOUT="${CALL_TIMEOUT:-30s}"

kube() {
	"$KUBECTL" --request-timeout="$CALL_TIMEOUT" "$@"
}

# Runs on exit, whether the drill passes or fails, and starts the forge
# again in case the drill stopped it.
cleanup() {
	local status=$?
	kube delete namespace "$NAMESPACE" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	kube delete persistentvolume "$HANDLE" "$OFFLINE_HANDLE" \
		--ignore-not-found --wait=false >/dev/null 2>&1 || true
	rm -rf "$LAB/guests/drill-07"
	make -C "$LAB" forge >/dev/null 2>&1 || true
	return "$status"
}
trap cleanup EXIT

# Prints the name of the driver's node pod. The lab has one node, so
# there is one such pod.
driver_pod() {
	kube get pods -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node \
		-o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true
}

# Creates a ReadOnlyMany PersistentVolume and the PersistentVolumeClaim
# that binds it.
claim() {
	local handle="$1" name="$2" offline="$3"
	kube apply -f - >/dev/null <<YAML
apiVersion: v1
kind: PersistentVolume
metadata:
  name: $handle
spec:
  capacity: {storage: 1Gi}
  accessModes: [ReadOnlyMany]
  persistentVolumeReclaimPolicy: Retain
  storageClassName: ""
  csi:
    driver: git.liken.sh
    volumeHandle: $handle
    readOnly: true
    volumeAttributes:
      url: $GUEST_FORGE
      ref: main
      pull: $PULL
      offline: $offline
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: $name
  namespace: $NAMESPACE
spec:
  accessModes: [ReadOnlyMany]
  storageClassName: ""
  volumeName: $handle
  resources: {requests: {storage: 1Gi}}
YAML
}

# Creates a pod that mounts the claim. The driver fails the mount when
# the pod does not set readOnly on the volume, because the kubelet then
# mounts the volume into the pod read-write.
reader() {
	local name="$1" claimName="$2" readOnly="${3:-true}"
	kube apply -n "$NAMESPACE" -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $name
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
  volumes:
    - name: hello
      persistentVolumeClaim:
        claimName: $claimName
        readOnly: $readOnly
YAML
}

# Commits a new greeting to the forge's repository and pushes it.
push() {
	local greeting="$1"
	rm -rf "$LAB/guests/drill-07"
	git clone --quiet "$HOST_FORGE" "$LAB/guests/drill-07"
	sed -i "s/^greeting: .*/greeting: $greeting/" "$LAB/guests/drill-07/greeting.yaml"
	git -C "$LAB/guests/drill-07" add greeting.yaml
	git -C "$LAB/guests/drill-07" -c user.name=lab -c user.email=lab@liken.sh \
		commit --quiet -m "$greeting"
	git -C "$LAB/guests/drill-07" push --quiet origin main
}

echo "drill 07: the node"
kube get nodes

echo "drill 07: the forge, with hello on it"
make -C "$LAB" forge
make -C "$LAB" repo NAME=hello

echo "drill 07: a ReadOnlyMany claim and two pods that mount it"
kube create namespace "$NAMESPACE" >/dev/null 2>&1 || true
claim "$HANDLE" hello refuse
reader reader-a hello
reader reader-b hello
for name in reader-a reader-b; do
	kube wait -n "$NAMESPACE" --for=condition=Ready "pod/$name" --timeout="${READY_DEADLINE}s"
done
watch_greeting "$NAMESPACE" reader-a hello
watch_greeting "$NAMESPACE" reader-b hello

echo "drill 07: a push to the forge reaches both pods inside $PULL"
push goodbye
watch_greeting "$NAMESPACE" reader-a goodbye
watch_greeting "$NAMESPACE" reader-b goodbye

echo "drill 07: a write in one pod fails"
# Keep the negative assertion in the pod. A failed exec proves nothing
# about whether the mount is read-only.
kube exec -n "$NAMESPACE" reader-a -- sh -c \
	'test -r /hello/greeting.yaml && ! echo no > /hello/written.yaml'
echo "drill 07: the mount is read-only"

echo "drill 07: a pod that does not ask for read-only is refused"
reader writer hello false
wait_for_event "$NAMESPACE" '^GitVolumeRefused readOnly:' "involvedObject.kind=Pod,involvedObject.name=writer"
phase="$(kube get -n "$NAMESPACE" pod/writer -o jsonpath='{.status.phase}')"
if [ "$phase" = Running ]; then
	echo "drill 07: the writer pod is running, and it must not be" >&2
	exit 1
fi
kube delete pod -n "$NAMESPACE" writer --wait=false >/dev/null

echo "drill 07: the driver's node pod is deleted"
kube delete pod -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node --timeout="${READY_DEADLINE}s"
kube rollout status -n "$DRIVER_NAMESPACE" daemonset/git-csi-driver-node \
	--timeout="${READY_DEADLINE}s"
watch_greeting "$NAMESPACE" reader-a goodbye
watch_greeting "$NAMESPACE" reader-b goodbye

echo "drill 07: a second push reaches both pods through the new driver pod"
push hello-again
watch_greeting "$NAMESPACE" reader-a hello-again
watch_greeting "$NAMESPACE" reader-b hello-again

echo "drill 07: both pods are deleted, and the store has no tree"
kube delete -n "$NAMESPACE" pod/reader-a pod/reader-b --timeout="${READY_DEADLINE}s"
pod="$(driver_pod)"
watch_match "$STORE_DEADLINE" "Unstaged the volume.*volume=$HANDLE$" \
	"$KUBECTL" logs -n "$DRIVER_NAMESPACE" "$pod" -c driver --tail=-1 -f
# The driver image has a shell but no ls. A failed exec must fail the drill.
# shellcheck disable=SC2016 # The remote shell expands the arguments.
kube exec -n "$DRIVER_NAMESPACE" "$pod" -c driver -- \
	sh -c 'test -d "$1" && test ! -e "$1/$2"' sh "$STORE/volumes" "$HANDLE"
echo "drill 07: the store has no tree for $HANDLE"

echo "drill 07: the forge stops, and a claim with offline refuse stays refused"
make -C "$LAB" forge-stop
claim "$OFFLINE_HANDLE" offline refuse
reader reader-c offline
wait_for_event "$NAMESPACE" '^GitVolumeRefused git fetch ' \
	"involvedObject.kind=PersistentVolumeClaim,involvedObject.name=offline"
phase="$(kube get -n "$NAMESPACE" pod/reader-c -o jsonpath='{.status.phase}')"
if [ "$phase" = Running ]; then
	echo "drill 07: the refused pod is running, and it must not be" >&2
	exit 1
fi

echo "drill 07: the forge returns, and the refused pod starts"
make -C "$LAB" forge
kube wait -n "$NAMESPACE" --for=condition=Ready pod/reader-c --timeout="${READY_DEADLINE}s"
watch_greeting "$NAMESPACE" reader-c hello-again

# kubectl top needs a metrics server. The drill passes without one.
echo "drill 07: the plugin's memory"
kube top pod -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node ||
	echo "drill 07: no metrics server in this lab"

echo "drill 07: passed"
