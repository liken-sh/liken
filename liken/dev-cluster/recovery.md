# Interrupt an upgrade and check recovery

Run each case under both UEFI and BIOS. Start in `liken/` with the
[upgrade drill](upgrade.md). Use a fresh lab and log directory for
each case, including each fault. Substitute the build below where
specified. Never publish these builds. Keep the overall deadline,
watches and cleanup from that drill, including on a missed trigger.
Use Bash and stop if a command fails. Run
`timeout --foreground -k 7m 105m dev-cluster/fleet.sh manual` after
clearing the disposable disks. It runs `upgrade.sh baseline` and
opens a shell. Exit that shell to restore policies before stopping
the guests. Confirm it cleared the target before releasing any held
machine. Report any failed cleanup.

Only `node-4` may take a turn. Leave the others on `Manual` until
cleanup, except when rolling the whole fleet back. Save the starting state.

```bash
timeout 30 dev-cluster/kubectl get machine node-4 -o json >"$logs/before.json"
```

When a step says to target the candidate, run
`dev-cluster/upgrade.sh target` once. From the Machine watch, save
the `node-4` event with a `status.pending` entry whose `condition` is
`VersionConverged`. Recover its full hash from the recording
after staging and before checking a cut or rejection.

```bash
attempted=$(jq -ers '
    [.[] | select(.object.metadata.name=="node-4") |
     .object.status.pending[]? | select(.condition=="VersionConverged") |
     .hash] | unique | select(length==1) | .[0] | select(length>0)' "$logs/machines.jsonl")
```

This identifies the staged `SystemRelease` record. The catalog digest
identifies the separate `release.yaml` file. Allow 20 minutes per
follower transition, including recovery. Stop on an unexpected boot,
write to the proven slot, missing evidence or a missed deadline.

## Prove the drill detects an incompatible operator

Run this case first. Give `new` an unused lab version. Overlay the
startup check for this build alone. Confirm the old DaemonSet has no
mount at `/drill-required`. Use a log path without spaces for Go flags.

```bash
sed '/fmt.Println(component, machine.Version)/a\
    if _, err := os.Stat("/drill-required"); err != nil { fatal("missing mount /drill-required: %v", err) }
' machine-operator/main.go >"$logs/main.go"
grep -F 'missing mount /drill-required' "$logs/main.go"
jq -n --arg src "$PWD/machine-operator/main.go" --arg dst "$logs/main.go" \
    '{Replace:{($src):$dst}}' >"$logs/overlay.json"
GOFLAGS="-overlay=$logs/overlay.json" timeout 3000 make release VERSION="$new" \
    >"$logs/release.log" 2>&1
```

Target the candidate and start `dev-cluster/upgrade.sh mixed`. On B
the operator can briefly show `Ready` before it exits. Check
`trial-node-4.log` for the candidate version and the missing mount.
If the drill missed the log, use another terminal with the same
environment to capture it after the container restarts.

```bash
timeout 30 dev-cluster/kubectl -n liken-system get pods \
    -l app.kubernetes.io/name=liken-machine-operator \
    --field-selector spec.nodeName=node-4 -o json >"$logs/blocked.json"
pod=$(jq -er --arg old "$old" '
    .items | select(length == 1) | .[0]
    | select(.metadata.annotations["liken.sh/os-version"] == $old)
    | select(all(.spec.containers[].volumeMounts[]?; .mountPath != "/drill-required"))
    | .metadata.name' "$logs/blocked.json")
timeout 30 dev-cluster/kubectl -n liken-system logs "$pod" -c operator \
    --previous >"$logs/blocked.log"
grep -F "liken-machine-operator $new" "$logs/blocked.log"
grep -F 'missing mount /drill-required' "$logs/blocked.log"
```

Require the old template, candidate image ID and both log lines.
Save the full pod status showing a nonzero exit on B. Check the
container ID and time because `lastState` can still describe A.
Require `spec.renewTime` on the `node-4` `Lease` in `liken-system`
to stay unchanged while `node-5` renews twice. The mixed drill must
fail on this follower before releasing a leader. A timeout alone
doesn't identify a missing mount. Save the diagnosis and clean up.
Repeat the full upgrade drill on fresh disks with the compatible
build and a different serial.

## Interrupt a download

The server logs a GET only after it finishes. Watch the file instead.
Even a machine on `Manual` downloads the artifacts. Catch the fifth
open so all five transfers have had a chance to start. In a second
terminal run the following command. Once `inotifywait` reports
`Watches established`, target the candidate in the first terminal.

```bash
timeout 600 bash -ec '
    exec 3< <(exec inotifywait -m -e open "releases/dist/$new/liken.sqfs")
    reader=$!
    trap "kill $reader" EXIT
    for n in {1..5}; do read -r event <&3; echo "$event"; done
    dev-cluster/guests.sh stop serve
' >"$logs/opens.log"
```

Require `VersionConverged=False` with `DownloadRetrying` on `node-4`
and an interrupted read such as `writing liken.sqfs: unexpected EOF`.
If it only saw a connection refusal, repeat from a fresh baseline.
Within three minutes require a later retry time and two heartbeat
renewals while the server is down. The boot time must stay unchanged
and B must remain unstaged. Restart with
`dev-cluster/guests.sh start serve`. Check the served digests again.
Require a successful GET for the artifact, promotion and the second
boot described below.

## Cut power after arming B

The release on A writes the files and selects B. Run this case with
the published baseline as A to measure the first upgrade. To test a
fix in the writer, also install the fixed build as A and target a
second build with a different serial as B. Check both the GRUB or
UEFI selection and the target files. A valid BootNext can select a
slot that lacks the deployment archive. [Milestone 110b](../plans/completed/110b-separate-boot-from-supervision.md)
records the two failures seen with the old writer.

In another terminal run this watcher before targeting the candidate.
Use the same exported variables. The serial log must belong to this
run alone. GNU `tail` uses inotify on a local filesystem.

```bash
timeout 1200 bash -ec '
    exec 3< <(exec tail -n +1 -f "$logs/node-4.log")
    reader=$!
    trap "kill $reader" EXIT
    grep -am1 -F "so the next boot tries release $new on slot B once" <&3
    dev-cluster/guests.sh cut node-4
'
cp "$logs/node-4.log" "$logs/at-cut.log"
```

Check the end of `at-cut.log`. If a read-only remount, kernel restart
or another boot followed the arm, repeat with fresh disks. Confirm
QEMU exited before reading any image. Keep the copies private. The
state disk contains the cluster identity.

```bash
guest=dev-cluster/guests/node-4
for disk in state boot; do
    timeout 180 qemu-img convert -O raw "$guest/$disk.qcow2" "$logs/$disk.raw"
    sfdisk --json "$logs/$disk.raw" >"$logs/$disk.gpt"
done
read -r start size < <(jq -er '.partitiontable | select(.sectorsize == 512)
    | .partitions[] | select(.name == "liken:machineState")
    | [.start,.size] | @tsv' "$logs/state.gpt")
dd if="$logs/state.raw" of="$logs/machine.ext4" bs=512 skip="$start" count="$size"
timeout 60 e2fsck -p -E journal_only "$logs/machine.ext4" || test "$?" = 1
for file in attempted staged.yaml proven.yaml; do
    debugfs -R "cat /system/$file" "$logs/machine.ext4" >"$logs/$file"
    test -s "$logs/$file"
done
sha256sum "$logs/staged.yaml"
cat "$logs/attempted" "$logs/staged.yaml" "$logs/proven.yaml"
```

The journal replay touches only the extracted copy. An exit code of
1 means `e2fsck` corrected errors. Save its output. Check for
proven A, staged B with the candidate version and digest, and a
staged SHA-256 matching both `attempted` and the pending hash. Check
`boot.gpt` for `liken:bootHome`, `liken:systemA` and `liken:systemB`
at partitions 2, 3 and 4 before using those numbers.

```bash
grub-fstest "$logs/boot.raw" cmp '(loop0,gpt3)/release.yaml' \
    "releases/dist/$old/release.yaml"
grub-fstest "$logs/boot.raw" cmp '(loop0,gpt4)/release.yaml' \
    "releases/dist/$new/release.yaml"
if [[ $firmware == bios ]]; then
    grub-fstest "$logs/boot.raw" cp '(loop0,gpt2)/grub/grubenv' "$logs/grubenv"
    grub-editenv "$logs/grubenv" list >"$logs/arm"
else
    cp "$guest/OVMF_VARS.fd" "$logs/OVMF_VARS.fd"
    package=$(awk '$1=="VIRT_FIRMWARE" {print $3}' dev-cluster/Makefile)
    timeout 60 uvx --from "$package" virt-fw-vars -i "$logs/OVMF_VARS.fd" -p >"$logs/arm"
fi
cat "$logs/arm"
```

Expect `try_slot=B` and `default_slot=A`, or `BootNext` naming
`liken slot B` and `BootOrder` starting with `liken slot A`. Match
entry numbers to descriptions and the serial log. Preserve any
discrepancy. Restart with `dev-cluster/guests.sh start node-4` on
the original disks and variable store. The first kernel command
line after the cut must contain `liken.slot=B`. A lost arm, including
[A rejecting B without B running](../plans/open-problems/a-power-cut-before-the-arm-can-reject-an-untried-release.md),
fails even if the machine later recovers. Check promotion and the
second boot.

## Check promotion and a second disk boot

Require the trial line for `$new` on B, the operator log
`promoted release $new on slot B to the proven record`, B first in
`status.firmware.bootOrder`, a renewed heartbeat, Ready on B and
return of the turn. Save these records before stopping the guest.

```bash
dev-cluster/guests.sh stop node-4
dev-cluster/guests.sh start node-4
```

Require a new `status.boot.time`, the same slot and version, a
renewing heartbeat, Ready and no new trial or rejection. Stopping
QEMU directly checks which slot the firmware prefers without giving
`init` another opportunity to repair the boot order on shutdown.

## Recover from a failed trial

Build once per fault with a distinct `new` each time. Run each of
`fault=panic`, `fault=switch-root` and `fault=wedge-k3s`.

```bash
timeout 3000 make release VERSION="$new" FAULT="$fault" >"$logs/release.log" 2>&1
```

Target the faulted build. Keep serving it. Leave the target and all
persistent files in place through the second boot. Never run `mixed`
or wait for convergence to the faulted build.

1. Require the arm, then `liken.slot=B` on the kernel command line.
   For `panic`, require `this release panics at startup`, a kernel
   panic and the ten-second kernel reset. The panic precedes slot
   discovery. For `switch-root`, require `interrupted before moving
   boot mounts` and a reset before k3s starts. For `wedge-k3s`, require `not starting k3s, and staying
   up`, then `was not promoted within 10m0s` and a local reboot.
2. Require a disk boot on A, the old version and a fresh heartbeat.
   Save the rejection using the command below. Set `attempted` to
   the pending hash captured before B booted.
3. Repeat the stop and start above. Require a later boot time, the
   same rejection including timestamp, renewed heartbeat, and A
   again with no intervening B boot. Compare the two manifest hashes
   with the proven documents from before the trial. Reject seed
   fallback or parse errors. Expect the Machine to remain Blocked.

```bash
timeout 30 dev-cluster/kubectl get machine node-4 -o json >"$logs/fallback.json"
jq -e --arg hash "$attempted" --arg old "$old" --slurpfile before "$logs/before.json" '
    $before[0].status.boot as $start |
    .status | .version.liken == $old and .boot.slot == "A" and
    .boot.time != $start.time and
    (.boot.manifestHash | length) > 0 and .boot.manifestHash == $start.manifestHash and
    (.boot.clusterManifestHash | length) > 0 and
    .boot.clusterManifestHash == $start.clusterManifestHash and
    .boot.manifestSource == "Proven" and .boot.clusterManifestSource == "Proven" and
    any(.conditions[]; .type == "VersionConverged" and .status == "False"
        and .reason == "RejectedLastBoot") and
    (.boot.systemRejection | .hash == $hash and (.reason | length) > 0
        and (.rejectedAt | length) > 0)' "$logs/fallback.json"
```

## Roll the fleet back deliberately

In a separate compatible run, target the candidate and complete
`dev-cluster/upgrade.sh mixed`. Keep both releases available. Save
the applied document hashes, boot times and pod identities after all
five promotions. Start fresh watches before changing only the target.

```bash
timeout 30 dev-cluster/kubectl patch cluster lab --type=merge \
    -p "$(jq -nc --arg v "$old" '{spec:{version:$v}}')"
```

Allow 40 minutes. Reconnect the watches when the forwarded API
restarts. Require each machine to take and return its turn, boot A
with the old image, read its persistent Machine and Cluster
documents, promote the older release, renew its heartbeat and reach
Ready with `VersionConverged=True`. Compare the boot sources and
hashes to the saved state. Account for any staged document by its
hash and promotion.

If the steward replaced the pod that promoted A, match the trial
line for `$old` on A with `the operator promoted release $old` in
that same boot's serial log. `init` prints this only after reading
the matching proven release from disk. Require the original disks,
the verified old image ID and matching proven `Machine` and `Cluster`
hashes even when the replacement pod starts successfully.

A seed fallback, a reinstall, a restored snapshot or an additional
patch invalidates the result. Finish with the
[upgrade drill cleanup](upgrade.md).
