# Transfer the live Flux sync objects

Use fresh disposable lab disks for each firmware. Follow the
[Flux drill](flux.md) through **Check the elected operator in both
upgrade windows**, with `old=2026.12.15-001` (preparation) and an
untagged activation build as `new`. Keep its Git server, lab shell,
`main` branch, `./workload` and `default/flux-proof`. Keep the
exercise hook enabled for the mixed upgrade. Stop before the drift
test. Run the following in the same lab shell. A failed assertion or
timeout ends the run. Keep the private logs.

## Record the request and hold a follower

Verify the API is the lab installed by this run. Use the UIDs from
before the upgrade. Holding one follower on Manual leaves time to
interrupt the transfer after other machines retire.

```bash
set -euo pipefail
test "$(k get cluster lab -o jsonpath='{.metadata.uid}')" = "$(<"$logs/lab")"
k get machines -o json >"$logs/before-request"
id=$(cat /proc/sys/kernel/random/uuid)
jq -n --arg id "$id" --slurpfile fleet "$logs/before-request" \
    --slurpfile src "$logs/original/gitrepository" --slurpfile sync "$logs/original/kustomization" '
    {spec:{fluxSyncTransfer:{id:$id,sourceUID:$src[0].metadata.uid,syncUID:$sync[0].metadata.uid,
      machines:($fleet[0].items|map({key:.metadata.name,value:.metadata.uid})|from_entries)}}}' \
    >"$logs/request"
jq -e '.spec.fluxSyncTransfer.machines|keys==["node-1","node-2","node-3","node-4","node-5"]' "$logs/request"
k patch machine node-5 --type=merge -p '{"spec":{"rebootPolicy":"Manual"}}'
wait_field() {
    timeout "$(($4+10))" dev-cluster/kubectl wait "$1" \
        "--for=jsonpath={$2}=$3" "--timeout=${4}s"
}
```

Before submitting the request, add two blockers in this disposable
lab. The extra Node has the operator's placement label and no
Machine. A suspended Kustomization in another namespace claims the
source in its inventory. Leave pruning off on this fixture.

```bash
k create -f - <<'YAML'
apiVersion: v1
kind: Node
metadata: {name: flux-drill-orphan, labels: {liken.sh/machine: "true"}}
spec: {unschedulable: true}
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata: {name: flux-drill-owner, namespace: default}
spec:
  suspend: true
  interval: 10m
  prune: false
  sourceRef: {kind: GitRepository, name: flux-system, namespace: flux-system}
YAML
k -n default patch kustomization flux-drill-owner --subresource=status --type=merge -p \
    '{"status":{"inventory":{"entries":[{"id":"flux-system_flux-system_source.toolkit.fluxcd.io_GitRepository","v":"v1"}]}}}'
k patch cluster lab --type=merge --patch-file "$logs/request"
blocked() {
    local k=dev-cluster/kubectl ns=liken-system uid="$1" last='' deadline=$((SECONDS+300))
    source <(sed -n '/^observe() {/,/^}/p' dev-cluster/upgrade.sh)
    observe refusal 'any(.status.conditions[]?; .type=="FluxSyncTransferReady" and
        .reason=="FluxTransferBlocked" and .message==$uid)' clusters --field-selector metadata.name=lab
    k get cluster lab -o json | jq -e '.status.fluxSyncTransfer.approvedID==null'
}
blocked 'the Node flux-drill-orphan can run the cluster operator but has no participating Machine'
k patch cluster lab --type=merge -p '{"spec":{"fluxSyncTransfer":null}}'
k get cluster lab -o json | jq -e '.spec.fluxSyncTransfer==null and .status.fluxSyncTransfer.approvedID==null'
k patch cluster lab --type=merge --patch-file "$logs/request"
k delete node flux-drill-orphan --wait=false
blocked 'the Kustomization default/flux-drill-owner inventories a sync object'
k -n default patch kustomization flux-drill-owner --subresource=status --type=merge \
    -p '{"status":{"inventory":null}}'
k -n default delete kustomization flux-drill-owner --wait=false
wait_field cluster/lab .status.fluxSyncTransfer.approvedID "$id" 300
for node in node-{1..4}; do
    wait_field machine/"$node" .status.fluxSyncTransfer.retiredID "$id" 600
done
held() {
    k get machine node-5 -o json | jq -e --arg id "$id" '
        .status.fluxSyncTransfer.checkedID==$id and .status.fluxSyncTransfer.retiredID==null'
    k get cluster lab -o json | jq -e --arg id "$id" '
        .status.fluxSyncTransfer | .approvedID==$id and .activeID==null and .adoptedID==null'
}
held
```

Attempt each edit with server-side dry run. Require the admission
message for each. A connection error proves nothing.

```bash
refused() {
    if k patch cluster lab --dry-run=server --type=merge -p "$1" >"$logs/denial" 2>&1; then
        return 1
    fi
    grep -F "$2" "$logs/denial"
}
refused '{"spec":{"fluxSyncTransfer":null}}' 'Keep the approved Flux sync transfer unchanged'
refused '{"spec":{"features":{"flux":null}}}' 'before changing leaders or features'
refused '{"spec":{"leaders":["node-1"]}}' 'before changing leaders or features'
k patch cluster lab --type=merge --dry-run=server -p "$(jq -nc --arg v "$old" '{spec:{version:$v}}')"
```

## Interrupt retirement and adoption

Read the actual holder before deleting its pod. Check the successor
still waits for the same follower. Then deny only the Kustomization
patch before releasing the follower. The source stamp supplies a
repeatable point between the writer's two patches. Restore RBAC on
exit, including on failure.

```bash
holder() {
    k -n liken-system get lease liken-cluster-operator -o json |
        jq -er '.spec.holderIdentity|split("_")[0]|select(length>0)'
}
replace_holder() {
    local previous
    previous=$(holder)
    k -n liken-system delete pod "$previous" --wait=false
    local k=dev-cluster/kubectl ns=liken-system uid="$previous" last='' deadline=$((SECONDS+120))
    source <(sed -n '/^observe() {/,/^}/p' dev-cluster/upgrade.sh)
    observe successor '((.spec.holderIdentity // "") | (split("_")[0] // "") | length > 0 and .!=$uid)' \
        leases --field-selector metadata.name=liken-cluster-operator
    test "$(holder)" = "$(jq -er '.spec.holderIdentity|split("_")[0]' "$logs/successor.json")"
}
replace_holder
held
(
    role=liken-cluster-operator
    k get clusterrole "$role" -o json | jq '{rules}' >"$logs/rights"
    trap 'k patch clusterrole "$role" --type=merge --patch-file "$logs/rights"' EXIT
    jq '(.rules[]|select(.resources|index("kustomizations"))|.verbs)-=["patch"]' \
        "$logs/rights" >"$logs/denied"
    k patch clusterrole "$role" --type=merge --patch-file "$logs/denied"
    subject=system:serviceaccount:liken-system:liken-cluster-operator
    rights() {
        k auth can-i --as="$subject" --as-group=system:authenticated \
            --as-group=system:serviceaccounts --as-group=system:serviceaccounts:liken-system \
            -n flux-system patch "$1/flux-system"
    }
    test "$(rights kustomizations.kustomize.toolkit.fluxcd.io)" = no
    test "$(rights gitrepositories.source.toolkit.fluxcd.io)" = yes
    k patch machine node-5 --type=merge -p '{"spec":{"rebootPolicy":"Auto"}}'
    wait_field cluster/lab .status.fluxSyncTransfer.activeID "$id" 600
    timeout 130 dev-cluster/kubectl -n flux-system wait gitrepository/flux-system \
        --for="jsonpath={.metadata.annotations.liken\\.sh/flux-sync-transfer}=$id" --timeout=120s
    k -n flux-system get kustomization flux-system -o json |
        jq -e '.metadata.annotations["liken.sh/flux-sync-transfer"]==null'
    replace_holder
)
wait_field cluster/lab .status.fluxSyncTransfer.adoptedID "$id" 180
k get machines -o json >"$logs/retired"
for node in node-{1..5}; do
    boot=$(jq -er --arg n "$node" '.items[]|select(.metadata.name==$n)|.status.fluxSyncTransfer.bootID' "$logs/retired")
    test "$(k -n liken-system get lease "$node" -o jsonpath='{.spec.holderIdentity}')" = "boot-$boot"
done
jq -e --arg id "$id" '(.items|length)==5 and all(.items[];
    .status.fluxSyncTransfer | .retiredID==$id and
    (.slotA|startswith("sha256:")) and (.slotB|startswith("sha256:")))' "$logs/retired"
```

## Advance Git and roll back

Run the Git commit, push, annotation and ConfigMap wait under
[Separate observation from repair](flux.md#separate-observation-from-repair),
starting at `sed -i`. Compare both live stamps to the elected term and
both UIDs and specs to the originals. Require the same inventory and
workload UID at the new Git revision.

```bash
check_pair() {
    local term commit
    term=$(k -n liken-system get lease liken-cluster-operator -o json |
        jq -r '[.metadata.uid,.spec.leaseTransitions]|join("/")')
    term+=/$(k get cluster lab -o json | jq -r '[.metadata.uid,.metadata.generation]|join("/")')
    for kind in gitrepository kustomization; do
        timeout 190 dev-cluster/kubectl -n flux-system wait "$kind/flux-system" \
            --for="jsonpath={.metadata.annotations.liken\.sh/flux-sync-term}=$term" --timeout=180s
        k -n flux-system get "$kind" flux-system -o json | jq -e \
            --slurpfile orig "$logs/original/$kind" --arg t "$term" --arg id "$id" '
            .metadata.uid==$orig[0].metadata.uid and .spec==$orig[0].spec and
            .metadata.annotations["liken.sh/flux-sync-term"]==$t and
            .metadata.annotations["liken.sh/flux-sync-transfer"]==$id'
    done
    commit=$(git -C "$logs/repo" rev-parse HEAD)
    timeout 160 dev-cluster/kubectl -n flux-system wait kustomization/flux-system \
        --for="jsonpath={.status.lastAppliedRevision}=main@sha1:$commit" --timeout=150s
    k -n flux-system get kustomization flux-system -o json | jq -e \
        --slurpfile orig "$logs/original/kustomization" --arg sha "$commit" '
        (.status.lastAppliedRevision|endswith($sha)) and .spec.prune and
        .status.inventory.entries==$orig[0].status.inventory.entries'
    k -n default get cm flux-proof -o json | jq -e --slurpfile orig "$logs/original/cm" '
        .metadata.uid==$orig[0].metadata.uid and .data.revision=="two"'
}
check_pair
for node in node-{1,3,4,5}; do
    k patch machine "$node" --type=merge -p '{"spec":{"rebootPolicy":"Manual"}}'
done
k patch cluster lab --type=merge -p "$(jq -nc --arg v "$old" '{spec:{version:$v}}')"
wait_field machine/node-2 .status.version.liken "$old" 900
wait_field machine/node-2 .status.phase Ready 180
boot=$(k get machine node-2 -o jsonpath='{.status.fluxSyncTransfer.bootID}')
check_pair
dev-cluster/guests.sh stop node-2
dev-cluster/guests.sh start node-2
k=dev-cluster/kubectl ns=liken-system uid=$boot last='' deadline=$((SECONDS+300))
source <(sed -n '/^observe() {/,/^}/p' dev-cluster/upgrade.sh)
observe older-restarted '(.status.fluxSyncTransfer.bootID // "") as $b |
    .status.phase=="Ready" and $b!="" and $b!=$uid and .status.fluxSyncTransfer.retiredID!=null' \
    machines --field-selector metadata.name=node-2
check_pair
for node in node-{1,3,4,5}; do
    k patch machine "$node" --type=merge -p '{"spec":{"rebootPolicy":"Auto"}}'
done
for node in node-{1..5}; do
    wait_field machine/"$node" .status.version.liken "$old" 900
    wait_field machine/"$node" .status.fluxSyncTransfer.retiredID "$id" 180
done
check_pair
```

On each rolled-back guest verify `flux-sync-retired` at the roots of
`/var/lib/liken/machine` and `/var/lib/liken/system/{a,b}` contains the request ID.
Check both
`/var/lib/rancher/k3s/server/manifests/flux-sync.yaml` and
`liken/flux-sync.yaml` underneath that manifests directory are absent.
Promote the two followers by adding them to the end of `spec.leaders`
as in [Add nodes](../docs/content/docs/guides/add-nodes.md). Wait up to
15 minutes for five Ready leaders. Restore the original three names
and wait for five Ready machines before the fleet cleanup trap runs.
Repeat the disk checks and
`check_pair` after each transition. Allow up to three minutes for
both stamps to reach a new generation or Lease term.

Finally run [Interrupt removal](flux.md#interrupt-removal-in-this-disposable-lab-only)
with pruning still enabled. Require the same workload UID and revision
after teardown, then exit the lab shell and check cleanup.

## Recovery runs on fresh disks

Use a separate lab with `old=2026.12.14-002` and the same candidate
to exercise an installed fallback outside the protocol. Finish the
mixed upgrade and submit the request above. Require a Machine's
`status.fluxSyncTransfer.problem` to name slot A, the Cluster to report
`FluxTransferBlocked` and all decision IDs to remain absent. An empty
slot B on a held preparation guest exercises a different refusal.

Test an incompatible join using a fresh guest and a current transferred
seed. Use the candidate installer with an incompatible release payload.
An old installer may predate these checks. Discard old media. Require refusal before k3s
starts and verify the live pair and workload still match. Use the
[recovery drills](recovery.md) for trial failures. On a disposable
disk copy, remove only the machineState decision with the guest off,
then boot the compatible fallback with the older proven document.
Require the slot guard to block k3s. Restore the decision from its
matching guard using the [recovery guide](../docs/content/docs/guides/troubleshoot.md)
and verify the acknowledgement on this boot. Also prove a cold start
and replacement of a missing core operator from the seed while the
registry is unavailable. Record each case separately.
