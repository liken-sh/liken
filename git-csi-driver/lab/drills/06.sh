#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR/..
# Drill 06. Divergence and restore against the host forge. A
# conflicting push to the forge makes the driver push the volume to its
# side branch. After a person merges that branch on the forge, the next
# stage puts the volume back on its ref and deletes the side branch,
# which the driver reports as GitVolumeHealed. The same volume on a
# newly installed guest restores the tree with its file modes and its
# empty directory.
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
NAMESPACE=drill-06
# The node's store keeps a work tree for each volume handle, and
# `make repo` creates the forge's repository again on every run. A
# handle from an earlier run would find that run's tree and push commits
# the new repository does not have, so each handle includes the run's
# start time.
RUN="$(date +%s)"
HANDLE="drill-06-$RUN"
CLASS=drill-06
# The driver names a volume's side branch <ref>.<volume handle>.
SIDE="main.$HANDLE"

# Every wait in this drill gives up after a deadline in seconds.
READY_DEADLINE="${READY_DEADLINE:-240}"
ARMED_DEADLINE="${ARMED_DEADLINE:-180}"
PUSH_DEADLINE="${PUSH_DEADLINE:-180}"
EVENT_DEADLINE="${EVENT_DEADLINE:-180}"
HEAL_DEADLINE="${HEAL_DEADLINE:-240}"
INSTALL_DEADLINE="${INSTALL_DEADLINE:-900}"
CALL_TIMEOUT="${CALL_TIMEOUT:-30s}"

kube() {
	"$KUBECTL" --request-timeout="$CALL_TIMEOUT" "$@"
}

cleanup() {
	local status=$?
	kube delete namespace "$NAMESPACE" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	kube delete persistentvolume "$HANDLE" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	kube delete volumeattributesclass "$CLASS" --ignore-not-found >/dev/null 2>&1 || true
	rm -rf "$LAB/guests/drill-06-clone"
	return "$status"
}
trap cleanup EXIT

driver_log() {
	kube logs -n "$DRIVER_NAMESPACE" -l app=git-csi-driver-node -c driver --tail=400 2>/dev/null || true
}

# forge_clone clones the forge, so the drill can commit and merge as a
# person would.
forge_clone() {
	rm -rf "$LAB/guests/drill-06-clone"
	git clone --quiet "$FORGE" "$LAB/guests/drill-06-clone"
}

# class creates the VolumeAttributesClass that the claim names. Its
# push.quiesce is short, so a commit happens within seconds.
class() {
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
YAML
}

# volume creates a PersistentVolume on the host forge's repository and a
# claim that binds it and names the class.
volume() {
	kube apply -f - >/dev/null <<YAML
apiVersion: v1
kind: PersistentVolume
metadata:
  name: $HANDLE
spec:
  capacity: {storage: 1Gi}
  accessModes: [ReadWriteOncePod]
  persistentVolumeReclaimPolicy: Retain
  # The binder binds a claim to a volume only when both set the same
  # volumeAttributesClassName.
  volumeAttributesClassName: $CLASS
  csi:
    driver: git.liken.sh
    volumeHandle: $HANDLE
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
  volumeName: $HANDLE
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

echo "drill 06: the node"
kube get nodes

echo "drill 06: the forge, with hello on it"
make -C "$LAB" forge
make -C "$LAB" repo NAME=hello

echo "drill 06: the class, the volume, and its claim"
kube create namespace "$NAMESPACE" >/dev/null 2>&1 || true
class
volume

echo "drill 06: a pod that writes"
writer
kube exec -n "$NAMESPACE" writer -- sh -c \
	'cd /config && echo pod-one > one.yaml && echo secret > secret.yaml &&
	chmod 600 secret.yaml && mkdir -p storage'
wait_for_metric "git_csi_armed\{claim=\"config\",namespace=\"$NAMESPACE\"\} 1" \
	"$ARMED_DEADLINE" "the volume armed"
wait_for_content main one.yaml pod-one "$PUSH_DEADLINE"

echo "drill 06: a person pushes a conflicting change to the same file"
forge_clone
(
	cd "$LAB/guests/drill-06-clone"
	echo forge-one >one.yaml
	git -c user.name=lab -c user.email=lab@liken.sh commit --quiet -am "the forge writes one.yaml"
	git push --quiet origin main
)
git -C "$FORGE" log --oneline -1 main

echo "drill 06: the pod writes again and the driver's push is rejected"
kube exec -n "$NAMESPACE" writer -- sh -c 'cd /config && echo pod-two > one.yaml'
kube delete -n "$NAMESPACE" pod/writer --timeout="${READY_DEADLINE}s"

echo "drill 06: the volume diverges to its side branch"
wait_for_branch "$SIDE" there "$PUSH_DEADLINE"
wait_for_content "$SIDE" one.yaml pod-two "$PUSH_DEADLINE"
if git -C "$FORGE" show main:one.yaml | grep -xF pod-two >/dev/null; then
	echo "drill 06: main has the pod's work, which the rejected push should have kept off main" >&2
	exit 1
fi
echo "drill 06: main still has the forge's change"
wait_for_event "$NAMESPACE" "GitVolumeDiverged" || true

echo "drill 06: the volume is diverged in all three places"
writer
wait_for_metric "git_csi_diverged\{claim=\"config\",namespace=\"$NAMESPACE\"\} 1" \
	"$PUSH_DEADLINE" "the volume diverged"
driver_log | grep -iE "diverged" | tail -n 5

echo "drill 06: a person merges the side branch on the forge"
forge_clone
(
	cd "$LAB/guests/drill-06-clone"
	git -c user.name=lab -c user.email=lab@liken.sh \
		merge --quiet --no-ff -m "merge $SIDE" "origin/$SIDE" || {
		git checkout --theirs one.yaml
		git add one.yaml
		git -c user.name=lab -c user.email=lab@liken.sh commit --quiet -m "merge $SIDE"
	}
	git push --quiet origin main
)
git -C "$FORGE" log --oneline -3 main

echo "drill 06: the next stage returns the volume to main"
kube delete -n "$NAMESPACE" pod/writer --timeout="${READY_DEADLINE}s"
writer
wait_for_branch "$SIDE" gone "$HEAL_DEADLINE"
wait_for_metric "git_csi_diverged\{claim=\"config\",namespace=\"$NAMESPACE\"\} 0" \
	"$HEAL_DEADLINE" "the volume on main again"
wait_for_event "$NAMESPACE" "GitVolumeHealed" || true
found="$(kube exec -n "$NAMESPACE" writer -- cat /config/one.yaml | tr -d '[:space:]')"
if [ "$found" != "pod-two" ]; then
	echo "drill 06: the tree on main has $found in one.yaml, want pod-two" >&2
	exit 1
fi
echo "drill 06: the tree is on main and has the merged work"

echo "drill 06: the pod writes on main again"
kube exec -n "$NAMESPACE" writer -- sh -c 'cd /config && echo pod-three > three.yaml'
wait_for_content main three.yaml pod-three "$PUSH_DEADLINE"

echo "drill 06: the metadata ref is on the forge"
git -C "$FORGE" show refs/git-csi/metadata:metadata

echo "drill 06: a guest installed from nothing"
kube delete -n "$NAMESPACE" pod/writer --timeout="${READY_DEADLINE}s"
make -C "$LAB" stop
# This cleans guests/ only, so the forge and its history stay on the
# host for the restore to read.
make -C "$LAB" clean
timeout "$INSTALL_DEADLINE" make -C "$LAB" install
make -C "$LAB" run
make -C "$LAB" kubeconfig
make -C "$LAB" wait
make -C "$LAB" forge
make -C "$LAB" deploy
kube get nodes

echo "drill 06: the same volume on the new guest"
kube create namespace "$NAMESPACE" >/dev/null 2>&1 || true
class
volume
writer
kube exec -n "$NAMESPACE" writer -- ls -la /config

echo "drill 06: the restored tree has what the last push sent"
found="$(kube exec -n "$NAMESPACE" writer -- cat /config/three.yaml | tr -d '[:space:]')"
if [ "$found" != "pod-three" ]; then
	echo "drill 06: the restored tree has $found in three.yaml, want pod-three" >&2
	exit 1
fi
found="$(kube exec -n "$NAMESPACE" writer -- stat -c '%a' /config/secret.yaml | tr -d '[:space:]')"
if [ "$found" != "600" ]; then
	echo "drill 06: secret.yaml is $found on the restored volume, want 600" >&2
	exit 1
fi
if ! kube exec -n "$NAMESPACE" writer -- test -d /config/storage; then
	echo "drill 06: the empty directory did not return to the restored volume" >&2
	exit 1
fi
echo "drill 06: the restored tree has secret.yaml at 600 and the empty directory"

echo "drill 06: passed"
