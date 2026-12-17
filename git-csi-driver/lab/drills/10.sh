#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR/..
# Drill 10. A ReadOnlyMany claim with pull on-demand on the forge's
# repository. A push alone does not change what the pod reads. An
# annotation on the PersistentVolume makes the driver pull within
# seconds, and twenty annotations in a burst cause one pull, or two.
# After the driver pod is deleted, its replacement pulls once with no
# annotation. A claim with pull set to never ignores the annotation. An
# inline volume with pull on-demand is refused.
set -euo pipefail

LAB="$(cd "$(dirname "$0")/.." && pwd)"
KUBECTL="$LAB/kubectl"
source "$LAB/drills/events.sh"
source "$LAB/drills/greeting.sh"
source "$LAB/drills/metrics.sh"

# The forge is a git daemon on the host. 10.0.2.2 is the host as a QEMU
# guest sees it on user-mode networking.
GUEST_FORGE="git://10.0.2.2:9418/hello.git"
# The host pushes to the same daemon on its loopback address.
HOST_FORGE="${HOST_FORGE:-git://127.0.0.1:9418/hello.git}"

# The reader image is already in the lab's image store, so the drill
# does not wait on a registry.
IMAGE="${IMAGE:-debian:sid-slim}"
DRIVER_NAMESPACE="${DRIVER_NAMESPACE:-liken-system}"
NAMESPACE=drill-10
DEMAND_ANNOTATION=git.liken.sh/pull-requested-at
# The node's store keeps a tree for each volume handle, and `make repo`
# creates the forge's repository again on every run, so each handle
# includes the run's start time.
RUN="$(date +%s)"
HANDLE="drill-10-$RUN"
NEVER_HANDLE="drill-10-never-$RUN"
WORK="$LAB/guests/drill-10"

# The greeting that each push in this drill writes, in order.
FIRST=hello
SECOND=goodbye
THIRD=hello-again
FOURTH=hello-once-more
FIFTH=hello-at-last

# Every wait in this drill gives up after a deadline in seconds.
READY_DEADLINE="${READY_DEADLINE:-240}"
REACH_DEADLINE="${REACH_DEADLINE:-180}"
DEMAND_DEADLINE="${DEMAND_DEADLINE:-30}"
EVENT_DEADLINE="${EVENT_DEADLINE:-180}"
HOLD_DEADLINE="${HOLD_DEADLINE:-60}"
BURST_DEADLINE="${BURST_DEADLINE:-5}"
# Longer than --demand-min-interval, so a pull that the interval
# delays has run before the counter is read.
SETTLE_SECONDS="${SETTLE_SECONDS:-15}"
BURST=20
CALL_TIMEOUT="${CALL_TIMEOUT:-30s}"

kube() {
	"$KUBECTL" --request-timeout="$CALL_TIMEOUT" "$@"
}

cleanup() {
	local status=$?
	kube delete namespace "$NAMESPACE" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	kube delete persistentvolume "$HANDLE" "$NEVER_HANDLE" \
		--ignore-not-found --wait=false >/dev/null 2>&1 || true
	rm -rf "$WORK"
	make -C "$LAB" forge >/dev/null 2>&1 || true
	return "$status"
}
trap cleanup EXIT

# fail prints the step that failed with the cluster's Events and the
# driver log, then exits.
fail() {
	local step="$1" text="$2"
	echo "drill 10: step $step failed: $text" >&2
	kube get events -n "$NAMESPACE" --sort-by=.lastTimestamp >&2 || true
	driver_log | tail -n 40 >&2
	exit 1
}

driver_log() {
	kube logs -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node -c driver --tail=-1 2>/dev/null || true
}

# moves counts the driver log lines that report a pull moving this
# volume's published tree to a new commit.
moves() {
	driver_log | grep -cE "The tree of the volume moved.*volume=$HANDLE " || true
}

# claim creates a ReadOnlyMany PersistentVolume on the forge's
# repository and the claim that binds it. Neither names a
# VolumeAttributesClass, because a read-only volume has no push policy.
claim() {
	local handle="$1" name="$2" pull="$3"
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
      pull: $pull
      offline: refuse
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

reader() {
	local name="$1" claimName="$2"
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
        readOnly: true
YAML
}

# inline_reader runs a pod with an inline volume that sets pull
# on-demand. An inline volume has no PersistentVolume to annotate, so
# the driver refuses that setting.
inline_reader() {
	local name="$1"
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
          readOnly: true
  volumes:
    - name: hello
      csi:
        driver: git.liken.sh
        readOnly: true
        volumeAttributes:
          url: $GUEST_FORGE
          ref: main
          pull: on-demand
          offline: refuse
YAML
}

running() {
	kube get -n "$NAMESPACE" "pod/$1" -o jsonpath='{.status.phase}' 2>/dev/null |
		grep Running >/dev/null
}

# push commits the greeting and pushes it to the forge's git daemon,
# which the lab starts with receive-pack enabled.
push() {
	local greeting="$1"
	rm -rf "$WORK"
	git clone --quiet "$HOST_FORGE" "$WORK"
	sed -i "s/^greeting: .*/greeting: $greeting/" "$WORK/greeting.yaml"
	git -C "$WORK" add greeting.yaml
	git -C "$WORK" -c user.name=lab -c user.email=lab@liken.sh commit --quiet -m "$greeting"
	git -C "$WORK" push --quiet origin main
	echo "drill 10: the forge has $greeting"
}

# demand sets the annotation that requests a pull. The value has
# nanoseconds, so each call in a burst writes a different value.
demand() {
	local handle="$1"
	kube annotate persistentvolume "$handle" \
		"$DEMAND_ANNOTATION=$(date -u +%FT%T.%NZ)" --overwrite >/dev/null
}

echo "drill 10: the node"
kube get nodes

echo "drill 10: the forge, with hello on it"
make -C "$LAB" forge
make -C "$LAB" repo NAME=hello
kube create namespace "$NAMESPACE" >/dev/null 2>&1 || true

echo "drill 10: step 1, a ReadOnlyMany claim with pull on-demand, and a reader pod"
claim "$HANDLE" hello on-demand
reader reader hello
kube wait -n "$NAMESPACE" --for=condition=Ready pod/reader --timeout="${READY_DEADLINE}s" ||
	fail 1 "the reader pod was not Ready within ${READY_DEADLINE}s"
watch_greeting "$NAMESPACE" reader "$FIRST" ||
	fail 1 "the pod reads the greeting"

echo "drill 10: step 2, a push, and the pod still reads the old greeting"
push "$SECOND"
watch_greeting "$NAMESPACE" reader "$FIRST" "$HOLD_DEADLINE" hold ||
	fail 2 "the pod still reads the old greeting, because nothing demanded a pull"

echo "drill 10: step 3, an annotation on the PersistentVolume"
demand "$HANDLE"
watch_greeting "$NAMESPACE" reader "$SECOND" "$DEMAND_DEADLINE" ||
	fail 3 "the pod reads the new greeting within ${DEMAND_DEADLINE} seconds"

# The drill reads each count before and after the burst, so the
# difference is what the burst added. The pull that follows the restart
# in step 5 comes after this step reads the counts.
echo "drill 10: step 4, twenty demands inside ${BURST_DEADLINE} seconds"
before_moves="$(moves)"
before_pulls="$(demanded_pulls)"
push "$THIRD"
started="$(date +%s)"
requests=()
for _ in $(seq 1 "$BURST"); do
	demand "$HANDLE" &
	requests+=("$!")
done
failed=0
for pid in "${requests[@]}"; do
	wait "$pid" || failed=$((failed + 1))
done
if (( failed )); then
	fail 4 "$failed of $BURST requests failed"
fi
burst=$(($(date +%s) - started))
echo "drill 10: $BURST demands ran for ${burst}s"
if [ "$burst" -gt "$BURST_DEADLINE" ]; then
	fail 4 "the $BURST annotations were written within $BURST_DEADLINE seconds"
fi
watch_greeting "$NAMESPACE" reader "$THIRD" ||
	fail 4 "the demanded pull reaches the pod"
watch_greeting "$NAMESPACE" reader "$THIRD" "$SETTLE_SECONDS" hold
moved=$(($(moves) - before_moves))
pulled=$(($(demanded_pulls) - before_pulls))
echo "drill 10: the burst moved the tree $moved times and pulled $pulled times"
if [ "$moved" -ne 1 ]; then
	fail 4 "one pull of the burst moved the tree"
fi
if [ "$pulled" -lt 1 ] || [ "$pulled" -gt 2 ]; then
	fail 4 "the driver counted one pull, or two, inside --demand-min-interval"
fi

echo "drill 10: step 5, the driver pod is deleted, and the new one pulls with no annotation"
push "$FOURTH"
kube delete pod -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node \
	--timeout="${READY_DEADLINE}s" ||
	fail 5 "the driver pod on the node is deleted"
kube rollout status -n "$DRIVER_NAMESPACE" daemonset/git-csi-driver-node \
	--timeout="${READY_DEADLINE}s" ||
	fail 5 "the new driver pod is ready"
watch_greeting "$NAMESPACE" reader "$FOURTH" ||
	fail 5 "the pod reads the third greeting without an annotation"

echo "drill 10: step 6, a second claim with pull never on the same repository"
claim "$NEVER_HANDLE" never never
reader reader-never never
kube wait -n "$NAMESPACE" --for=condition=Ready pod/reader-never \
	--timeout="${READY_DEADLINE}s" ||
	fail 6 "the second reader pod was not Ready within ${READY_DEADLINE}s"
watch_greeting "$NAMESPACE" reader-never "$FOURTH" ||
	fail 6 "the second pod reads what it staged"
push "$FIFTH"
demand "$NEVER_HANDLE"
watch_greeting "$NAMESPACE" reader-never "$FOURTH" "$HOLD_DEADLINE" hold ||
	fail 6 "its pod never reads the new greeting"

echo "drill 10: step 7, an inline volume with pull on-demand is refused"
inline_reader inline
wait_for_event "$NAMESPACE" 'an inline volume has none' 'involvedObject.kind=Pod,involvedObject.name=inline' ||
	fail 7 "the stage is refused, and the pod's Event gives the reason"
if running inline; then
	fail 7 "the refused pod is not running"
fi

echo "drill 10: passed"
