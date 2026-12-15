# Keep Flux running through the preparation release

Extend the [upgrade drill](upgrade.md) for [110e1](../plans/completed/110e1-prepare-the-flux-sync-transfer.md).
Each leader still supplies the `GitRepository` and `Kustomization`
to k3s. The elected cluster operator should report drift and leave
the objects alone.
**Keep `spec.fluxSyncTransfer` absent throughout this drill.**
For the activation candidate, continue with the [transfer drill](flux-activation.md) after the mixed upgrade.

## Give the lab a Git repository

Use `old=2026.12.14-002` and the preparation build as `new` in the
upgrade setup. Run it from `liken/` through clearing the disposable disks.
Substitute the steps below for running `fleet.sh`. Stop on any failure.
Use Git and Python 3 on the host. Check that port 18088 is free.

```bash
mkdir -p "$logs/repo/workload" "$logs/manifests"
git init -b main "$logs/repo"
cat >"$logs/repo/workload/proof.yaml" <<'EOF'
apiVersion: v1
kind: ConfigMap
metadata: {name: flux-proof, namespace: default}
data:
  revision: one
EOF
git -C "$logs/repo" add workload
git -C "$logs/repo" -c user.name=lab -c user.email=lab@example.com \
    commit --no-gpg-sign -m 'Plant the lab ConfigMap'
git clone --bare "$logs/repo" "$logs/repo.git"
cp -r dev-cluster/{cluster.yaml,machines} "$logs/manifests/"
sed -i '/^  features:$/a\
    flux:\
      repository: http://10.0.2.2:18088/repo.git\
      path: ./workload' "$logs/manifests/cluster.yaml"
```

Serve only Git reads over loopback. QEMU reaches the host at
`10.0.2.2`. Keep the deployment layer and identity private.

```bash
cat >"$logs/git.py" <<'PY'
import http.server, os, subprocess, urllib.parse
class Source(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        uri = urllib.parse.urlsplit(self.path)
        if uri.path not in ("/repo.git/info/refs", "/repo.git/git-upload-pack"):
            return self.send_error(404)
        data = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        env = dict(GIT_PROJECT_ROOT=os.environ["logs"], GIT_HTTP_EXPORT_ALL="1",
                   PATH_INFO=uri.path, QUERY_STRING=uri.query, REQUEST_METHOD=self.command,
                   CONTENT_TYPE=self.headers.get("Content-Type", ""), CONTENT_LENGTH=str(len(data)))
        out = subprocess.check_output(["git", "http-backend"], env=env, input=data, timeout=12)
        self.send_response_only(200)
        self.flush_headers()
        self.wfile.write(out)
    do_POST = do_GET
http.server.ThreadingHTTPServer(("127.0.0.1", 18088), Source).serve_forever()
PY
```

Use the old CLI to layer the copied manifests. In a temporary copy
of the fleet script, change the input to `media`. Keep the original
install loop and cleanup trap. Exit the lab shell to stop the guests
and the Git server.

```bash
install -m 700 "releases/dist/$old/liken" "$logs/cli"
timeout 120 "$logs/cli" layer "$logs/manifests" dev-cluster/identity "$logs/flux.cpio"
sed -e '/^cd /d' -e 's|^    dev-cluster/image/deployment.cpio |    "$logs/flux.cpio" |' \
    dev-cluster/fleet.sh >"$logs/fleet.sh"
grep -F '"$logs/flux.cpio" dev-cluster/image/old-install.cpio' "$logs/fleet.sh"
(
    timeout 115m python3 "$logs/git.py" >"$logs/git.log" 2>&1 &
    server=$!
    trap 'kill "$server" 2>/dev/null || true; wait "$server" || true' EXIT
    timeout --foreground -k 7m 105m bash "$logs/fleet.sh" manual
)
```

## Check the elected operator in both upgrade windows

In the lab shell, allow five minutes for `default/flux-proof` to
show `revision: one`. Save both `flux-system` objects and the workload
before moving the operator. Use the upgrade script's watch and OCI
digest functions to check the actual Lease holder at each stop.
The holder is the pod name followed by an underscore and a nonce.

```bash
k() { timeout 25 dev-cluster/kubectl --request-timeout=20s "$@"; }
export exercise="$logs/exercise"
cat >"$exercise" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
k=dev-cluster/kubectl ns=liken-system op=liken-cluster-operator uid='' last=''
source <(sed -n '/^observe() {/,/^}/p; /^image_ids() {/,/^}/p' dev-cluster/upgrade.sh |
    sed 's/liken-machine-operator/liken-cluster-operator/g')
api() { timeout 20 dev-cluster/kubectl -n "$ns" "$@"; }
node=$1 phase=$2
out=$logs/$phase
mkdir "$out"
case $phase in
    original|baseline) image=$old template=$old ;;
    new-image) image=$new template=$old ;;
    new-template) image=$old template=$new ;;
    refreshed|release) image=$new template=$new ;;
esac
if [[ $phase != original ]]; then
    patch=$(jq -nc --arg n "$node" '{spec:{template:{spec:{nodeSelector:{
        "kubernetes.io/hostname": (if $n=="" then null else $n end)}}}}}')
    api patch deployment "$op" --type=merge -p "$patch"
    timeout 95 dev-cluster/kubectl -n "$ns" rollout status deployment/"$op" --timeout=85s
fi
pod=$(api get pods -l app="$op" -o json |
    jq -er '[.items[]|select(.metadata.deletionTimestamp==null)]|select(length==1)|.[0].metadata.name')
deadline=$((SECONDS+50))
observe "$phase-holder" "((.spec.holderIdentity // \"\")|split(\"_\")[0])==\"$pod\"" \
    leases --field-selector "metadata.name=$op"
api get pod "$pod" -o json >"$out/pod"
api logs "$pod" >"$out/log"
grep -Fx "$op $image" "$out/log"
image_ids "$image" >"$out/ids"
jq -e --arg n "$node" --arg v "$template" --rawfile ids "$out/ids" '
    ($n=="" or .spec.nodeName==$n) and .metadata.annotations["liken.sh/os-version"]==$v
    and (.status.containerStatuses[0].imageID|split("@")[-1] as $id|
         ($id!="") and ($ids|split("\n")|index($id)!=null))' "$out/pod"
for kind in gitrepository kustomization; do
    timeout 20 dev-cluster/kubectl -n flux-system get "$kind" flux-system -o json >"$out/$kind"
done
timeout 20 dev-cluster/kubectl -n default get cm flux-proof -o json >"$out/cm"
jq -S '.metadata.uid,.spec,.status.lastAppliedRevision,.status.inventory.entries,.data.revision' \
    "$out"/{gitrepository,kustomization,cm} >"$out/evidence"
diff -u "$logs/original/evidence" "$out/evidence"
if [[ $phase == refreshed ]]; then
    timeout 50 "$k" wait cluster/lab --for=condition=FluxSyncReady --timeout=42s
fi
EOF
chmod +x "$exercise"
timeout 310 dev-cluster/kubectl -n default wait cm/flux-proof --for=create --timeout=300s
k -n default get cm flux-proof -o json | jq -e '.data.revision=="one"'
k -n flux-system get kustomization flux-system -o json |
    jq -e '.status.lastAppliedRevision and (.status.inventory.entries|length)==1'
timeout 180 "$exercise" '' original
timeout 180 "$exercise" node-4 baseline
timeout 240 dev-cluster/upgrade.sh target
timeout 2600 dev-cluster/upgrade.sh mixed
timeout 180 "$exercise" '' release
```

Match the turn grants in `clusters.jsonl` to the Lease and pod
records. Require the new binary with the old template on `node-4`,
then both new on `node-4`, then the old binary with the new template
on `node-5`. The last call removes the hostname selector. Stop if a
holder, turn, revision or inventory went unobserved.
If the upgrade stops early, remove only `kubernetes.io/hostname` from
the Deployment's `spec.template.spec.nodeSelector` before exiting.

## Separate observation from repair

Allow 90 seconds for `FluxSyncReady=True` on `cluster/lab`. Check
`status.fluxSyncTransfer.protocol` is `"1"` with no `approvedID`.
Match `podUID` there to the elected pod in `$logs/release/pod`.
All five Machines should report the incompatible fallback in slot A
under `status.fluxSyncTransfer.problem`.

```bash
timeout 100 dev-cluster/kubectl wait cluster/lab --for=condition=FluxSyncReady --timeout=90s
k get cluster lab -o json >"$logs/upgraded-cluster"
k get machines -o json >"$logs/upgraded-machines"
interval() {
    k -n flux-system patch kustomization flux-system --type=merge \
        -p "{\"spec\":{\"interval\":\"$1\"}}"
}
interval 9m0s
timeout 70 dev-cluster/kubectl wait cluster/lab --for=condition=FluxSyncReady=False --timeout=60s
k get cluster lab -o json >"$logs/drift"
sleep 15
k -n flux-system get kustomization flux-system -o json >"$logs/during-drift"
interval 10m0s
timeout 55 dev-cluster/kubectl wait cluster/lab --for=condition=FluxSyncReady --timeout=45s
```

Require `FluxSyncDiffers` naming `Kustomization.spec.interval`.
The saved object must still say `9m0s` with no
`liken.sh/flux-sync-term` annotation. Now change Git itself.

```bash
sed -i 's/revision: one/revision: two/' "$logs/repo/workload/proof.yaml"
git -C "$logs/repo" -c user.name=lab -c user.email=lab@example.com \
    commit --no-gpg-sign -am 'Change the lab ConfigMap'
git -C "$logs/repo" push ../repo.git main
k -n flux-system annotate gitrepository flux-system \
    reconcile.fluxcd.io/requestedAt="$(date +%s)" --overwrite
timeout 165 dev-cluster/kubectl -n default wait cm/flux-proof \
    --for=jsonpath='{.data.revision}'=two --timeout=150s
```

Save both objects and the ConfigMap again. Match `lastAppliedRevision`
to `git -C "$logs/repo" rev-parse HEAD`. All three UIDs, both sync
specs and the inventory must match `$logs/original`.

## Interrupt removal in this disposable lab only

Disable automatic reboots before removing Flux. Deny the operator
one permission and restore it even on failure.

```bash
(
    set -euo pipefail
    test "$(k get cluster lab -o jsonpath='{.metadata.uid}')" = "$(<"$logs/lab")"
    for node in node-{1..5}; do
        k patch machine "$node" --type=merge -p '{"spec":{"rebootPolicy":"Manual"}}'
    done
    role=liken-cluster-operator
    k get clusterrole "$role" -o json | jq '{rules}' >"$logs/rights"
    trap 'k patch clusterrole "$role" --type=merge --patch-file "$logs/rights"' EXIT
    jq '(.rules[]|select(.resources|index("kustomizations"))|.verbs)-=["patch"]' \
        "$logs/rights" >"$logs/denied"
    k patch clusterrole "$role" --type=merge --patch-file "$logs/denied"
    k patch cluster lab --type=merge -p '{"spec":{"features":{"flux":null}}}'
    timeout 155 dev-cluster/kubectl wait cluster/lab --for=condition=FluxTeardown=False --timeout=140s
    k get cluster lab -o json >"$logs/refusal"
    k -n flux-system get kustomization flux-system -o json >"$logs/blocked"
)
timeout 145 dev-cluster/kubectl wait --for=delete namespace/flux-system --timeout=130s
k -n default get cm flux-proof -o json
```

Require `FluxFinalizerPatchFailed` with HTTP 403 and the original
`finalizers.fluxcd.io` still on the blocked object. Confirm the role
rules match `$logs/rights`, the `FluxTeardown` condition clears and the
ConfigMap survives with its original UID and revision `two`. Exit
the lab shell and [check cleanup](upgrade.md#read-the-evidence-and-clean-up).
