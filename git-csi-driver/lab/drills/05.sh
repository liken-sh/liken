#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR/..
# Drill 05. A writeable volume against the host forge. A
# VolumeAttributesClass arms the volume, and the driver commits and
# pushes what the pod writes. A claim moved to another class takes the
# new policy without a plugin restart. The ignore list and
# commit.maxFileSize keep files out of the commit. A pod deleted before
# the push timer fires still pushes, at unpublish. A new volume handle on
# the same repository restores the file modes and the empty directory.
set -euo pipefail

LAB="$(cd "$(dirname "$0")/.." && pwd)"
KUBECTL="$LAB/kubectl"
source "$LAB/drills/events.sh"
source "$LAB/drills/forge.sh"
source "$LAB/drills/metrics.sh"

# The forge is a git daemon on the host. 10.0.2.2 is the host as a QEMU
# guest sees it on user-mode networking.
GUEST_FORGE="git://10.0.2.2:9418/hello.git"
FORGE="$LAB/forge/hello.git"

# The writer image is already in the lab's image store, so the drill
# does not wait on a registry.
IMAGE="${IMAGE:-debian:sid-slim}"
DRIVER_NAMESPACE="${DRIVER_NAMESPACE:-liken-system}"
NAMESPACE=drill-05
# The node's store keeps a work tree for each volume handle, and
# `make repo` creates the forge's repository again on every run. A
# handle from an earlier run would find that run's tree and push commits
# the new repository does not have, so each handle includes the run's
# start time.
RUN="$(date +%s)"
HANDLE="drill-05-$RUN"
# The restore volume uses a handle the node has never seen, on the same
# repository.
RESTORE_HANDLE="drill-05-restore-$RUN"
CLASS=drill-05
SECOND_CLASS=drill-05-eager

# Every wait in this drill gives up after a deadline in seconds.
READY_DEADLINE="${READY_DEADLINE:-240}"
ARMED_DEADLINE="${ARMED_DEADLINE:-180}"
PUSH_DEADLINE="${PUSH_DEADLINE:-180}"
EVENT_DEADLINE="${EVENT_DEADLINE:-180}"
CALL_TIMEOUT="${CALL_TIMEOUT:-30s}"

kube() {
	"$KUBECTL" --request-timeout="$CALL_TIMEOUT" "$@"
}

cleanup() {
	local status=$?
	kube delete namespace "$NAMESPACE" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	kube delete persistentvolume "$HANDLE" "$RESTORE_HANDLE" \
		--ignore-not-found --wait=false >/dev/null 2>&1 || true
	kube delete volumeattributesclass "$CLASS" "$SECOND_CLASS" --ignore-not-found >/dev/null 2>&1 || true
	return "$status"
}
trap cleanup EXIT

driver_log() {
	kube logs -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node -c driver --tail=400 2>/dev/null || true
}

# driver_pod prints the node plugin pod's name and restart count, so the
# drill can tell whether the plugin restarted.
driver_pod() {
	kube get pods -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node \
		-o jsonpath='{.items[0].metadata.name}:{.items[0].status.containerStatuses[0].restartCount}' \
		2>/dev/null || true
}

has_subject() {
	git -C "$FORGE" log --format=%s -1 main | grep -Fx -- "$1" >/dev/null
}

wait_for_subject() {
	if ! wait_for_ref "$PUSH_DEADLINE" has_subject "$1"; then
		echo "drill 05: main did not reach '$1' within ${PUSH_DEADLINE}s" >&2
		git -C "$FORGE" log --oneline -5 main >&2 || true
		driver_log | tail -n 40 >&2
		return 1
	fi
}

echo "drill 05: the node"
kube get nodes

echo "drill 05: the forge, with hello on it"
make -C "$LAB" forge
make -C "$LAB" repo NAME=hello

echo "drill 05: the controller plugin"
kube rollout status -n "$DRIVER_NAMESPACE" deployment/git-csi-driver-controller \
	--timeout="${READY_DEADLINE}s"

echo "drill 05: the class"
kube apply -f - >/dev/null <<YAML
apiVersion: storage.k8s.io/v1
kind: VolumeAttributesClass
metadata:
  name: $CLASS
driverName: git.liken.sh
parameters:
  push.quiesce: 10s
  push.maxLatency: 5m
  commit.maxFileSize: 1Mi
  commit.author: The lab <lab@liken.sh>
  ignore: "*.log"
YAML

# volume creates a PersistentVolume on the host forge's repository and a
# claim that binds it and names the class.
volume() {
	kube apply -f - >/dev/null <<YAML
apiVersion: v1
kind: PersistentVolume
metadata:
  name: $1
spec:
  capacity: {storage: 1Gi}
  accessModes: [ReadWriteOncePod]
  persistentVolumeReclaimPolicy: Retain
  # The binder binds a claim to a volume only when both set the same
  # volumeAttributesClassName.
  volumeAttributesClassName: $CLASS
  csi:
    driver: git.liken.sh
    volumeHandle: $1
    volumeAttributes:
      url: $GUEST_FORGE
      ref: main
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: config
  namespace: $NAMESPACE
spec:
  volumeName: $1
  volumeAttributesClassName: $CLASS
  accessModes: [ReadWriteOncePod]
  resources: {requests: {storage: 1Gi}}
  storageClassName: ""
YAML
}

# writer runs a pod that mounts the claim and sleeps, so the drill can
# write into the volume with kubectl exec.
writer() {
	kube apply -n "$NAMESPACE" -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: writer
spec:
  restartPolicy: Never
  tolerations:
    - operator: Exists
  containers:
    - name: writer
      image: $IMAGE
      command: ["sh", "-c", "trap 'exit 0' TERM; sleep infinity & wait"]
      volumeMounts:
        - name: config
          mountPath: /config
  volumes:
    - name: config
      persistentVolumeClaim:
        claimName: config
YAML
	kube wait -n "$NAMESPACE" --for=condition=Ready pod/writer --timeout="${READY_DEADLINE}s"
}

echo "drill 05: the volume, its claim, and the class on the claim"
kube create namespace "$NAMESPACE" >/dev/null 2>&1 || true
volume "$HANDLE"

echo "drill 05: a pod that writes"
writer
kube exec -n "$NAMESPACE" writer -- sh -c 'cd /config && echo one > one.yaml'

echo "drill 05: the class arms the volume"
wait_for_metric "git_csi_armed\{claim=\"config\",namespace=\"$NAMESPACE\"\} 1" \
	"$ARMED_DEADLINE" "the volume armed"
wait_for_event "$NAMESPACE" "GitVolumeArmed" || true

echo "drill 05: the commit reaches the forge within the quiesce"
wait_for_subject "Update 1 paths"
git -C "$FORGE" log --format='%an <%ae> %s' -1 main
if ! git -C "$FORGE" log --format='%an <%ae>' -1 main | grep "The lab <lab@liken.sh>" >/dev/null; then
	echo "drill 05: the commit is not by the class's author" >&2
	exit 1
fi
wait_for_event "$NAMESPACE" "GitVolumePushed" || true

echo "drill 05: a changed class takes effect with no restart"
# The parameters of a VolumeAttributesClass are immutable, so the drill
# creates a second class and moves the claim to it. When the next commit
# has the second class's commit.author, the running plugin read the
# change.
before="$(driver_pod)"
kube apply -f - >/dev/null <<YAML
apiVersion: storage.k8s.io/v1
kind: VolumeAttributesClass
metadata:
  name: $SECOND_CLASS
driverName: git.liken.sh
parameters:
  push.quiesce: 5s
  push.maxLatency: 5m
  commit.maxFileSize: 1Mi
  commit.author: The lab again <lab@liken.sh>
  ignore: "*.log"
YAML
kube patch pvc config -n "$NAMESPACE" --type merge \
	-p "{\"spec\":{\"volumeAttributesClassName\":\"$SECOND_CLASS\"}}" >/dev/null
kube exec -n "$NAMESPACE" writer -- sh -c \
	'cd /config && echo two > two.yaml && echo three > three.yaml'
wait_for_subject "Update 2 paths"
git -C "$FORGE" log --format='%an <%ae> %s' -1 main
if ! git -C "$FORGE" log --format='%an' -1 main | grep "The lab again" >/dev/null; then
	echo "drill 05: the commit is not by the changed class's author" >&2
	exit 1
fi
after="$(driver_pod)"
if [ "$before" != "$after" ]; then
	echo "drill 05: the plugin was $before and is now $after, and it must not have restarted" >&2
	exit 1
fi
echo "drill 05: the plugin is still $after, and it uses the new class"
driver_log | grep -iE "committed|pushed" | tail -n 5

echo "drill 05: the ignore list keeps a path out"
# The push of the file written last proves the driver saw both files.
kube exec -n "$NAMESPACE" writer -- sh -c \
	'cd /config && echo noise > app.log && echo kept > kept.yaml'
wait_for_content main kept.yaml kept "$PUSH_DEADLINE"
if git -C "$FORGE" ls-tree -r --name-only main | grep '^app.log$' >/dev/null; then
	echo "drill 05: app.log reached the forge, and the ignore list must keep it out" >&2
	exit 1
fi
echo "drill 05: app.log is on no branch"

echo "drill 05: a file over the size guard is skipped"
kube exec -n "$NAMESPACE" writer -- sh -c \
	'cd /config && dd if=/dev/zero of=big.bin bs=1M count=2 status=none'
wait_for_metric "git_csi_skipped_files\{claim=\"config\",namespace=\"$NAMESPACE\"\} 1" \
	"$PUSH_DEADLINE" "one file over the size guard"
wait_for_event "$NAMESPACE" "GitVolumeFileSkipped" || true
kube get events -n "$NAMESPACE" --field-selector reason=GitVolumeFileSkipped \
	-o jsonpath='{.items[0].message}' || true
echo
if git -C "$FORGE" ls-tree -r --name-only main | grep '^big.bin$' >/dev/null; then
	echo "drill 05: big.bin reached the forge, and the size guard must keep it out" >&2
	exit 1
fi
echo "drill 05: big.bin is on no branch"

echo "drill 05: the modes and the empty directory a restore has to replay"
kube exec -n "$NAMESPACE" writer -- sh -c \
	'cd /config && echo secret > secret.yaml && chmod 600 secret.yaml && mkdir -p storage'
wait_for_content main secret.yaml secret "$PUSH_DEADLINE"

echo "drill 05: a pod deleted mid-timer pushes at unpublish"
kube exec -n "$NAMESPACE" writer -- sh -c 'cd /config && echo four > four.yaml'
kube delete -n "$NAMESPACE" pod/writer --timeout="${READY_DEADLINE}s"
wait_for_content main four.yaml four "$PUSH_DEADLINE"
echo "drill 05: four.yaml reached the forge at unpublish"

echo "drill 05: the metadata ref is on the forge"
git -C "$FORGE" show refs/git-csi/metadata:metadata

echo "drill 05: the claim and the volume are deleted"
kube delete -n "$NAMESPACE" pvc/config --timeout="${CALL_TIMEOUT}"
kube delete persistentvolume "$HANDLE" --timeout="${CALL_TIMEOUT}"

echo "drill 05: a volume made again from nothing restores the tree"
volume "$RESTORE_HANDLE"
writer
kube exec -n "$NAMESPACE" writer -- ls -la /config
found="$(kube exec -n "$NAMESPACE" writer -- stat -c '%a' /config/secret.yaml)"
if [ "$(echo "$found" | tr -d '[:space:]')" != "600" ]; then
	echo "drill 05: secret.yaml is $found on the restored volume, want 600" >&2
	exit 1
fi
if ! kube exec -n "$NAMESPACE" writer -- test -d /config/storage; then
	echo "drill 05: the empty directory did not return to the restored volume" >&2
	exit 1
fi
echo "drill 05: the restored tree has secret.yaml at 600 and the empty directory"

echo "drill 05: the plugin's memory"
kube top pod -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node ||
	echo "drill 05: no metrics server in this lab"

echo "drill 05: passed"
