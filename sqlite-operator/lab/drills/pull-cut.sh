#!/usr/bin/env bash
# Sourced by run.sh after the credential check. This drill tests liken, and not
# the operator, so no block of README.md has it.
# shellcheck disable=SC2154,SC2034
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then exec bash "$(dirname "$0")/../summary.sh" pull-cut; fi
wait_before_cut=${PULL_CUT_SECONDS:-5}
[[ $wait_before_cut =~ ^[0-9]{1,3}$ ]]
kube create namespace "$ns"
namespace_created=true

# The image has one layer, and no node has seen it. The bytes at the end make it
# new, and the program still runs with them.
mkdir "$out/image"
cp state/workload "$out/image/workload"
head -c 64 /dev/urandom >> "$out/image/workload"
printf 'FROM scratch\nCOPY --chmod=755 workload /workload\nENTRYPOINT ["/workload"]\n' > "$out/image/Dockerfile"
tag=pull-cut:${out##*-}
timeout --foreground 300 docker build -q -t "127.0.0.1:19550/$tag" "$out/image"
timeout --foreground 120 docker push -q "127.0.0.1:19550/$tag"

# start_pod uses the image that the node has, if it has one.
start_pod() {
    kube -n "$ns" apply -f - <<YAML
apiVersion: v1
kind: Pod
metadata: {name: $1}
spec:
  nodeName: node-2
  automountServiceAccountToken: false
  containers:
    - name: idle
      image: lab.registry:19550/$tag
      imagePullPolicy: IfNotPresent
      args: [idle]
      # Without a probe, a container that ends at once is Ready for a moment.
      readinessProbe:
        exec: {command: [/workload, "true"]}
        periodSeconds: 1
YAML
}
# Only the new image is at risk.
instrument 2 sync
start_pod before
kube -n "$ns" wait pod/before --for=condition=Ready --timeout=120s
kube -n "$ns" get events --field-selector involvedObject.name=before,reason=Pulled -o json | jq -r '.items[].message'
sleep "$wait_before_cut"
power_cut 2
guest 2 run
off=
ready 2
start_watch
# The pod of before can still look Ready from before the cut, so this one is new.
start_pod after
if ! kube -n "$ns" wait pod/after --for=condition=Ready --timeout=120s; then
    kube -n "$ns" logs pod/after || true
    exit 1
fi
took boot_to_pod
