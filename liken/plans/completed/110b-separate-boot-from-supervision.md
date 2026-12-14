# 110b, Separate boot from supervision

Milestone 110b. Proposed and built on 2026-12-14.
**Do not roll out until the remaining 110a recovery drills pass.**
No preparation release is required. Test upgrades from the previous
release and boot its slot again before adopting 110c.

[Startup](../../init/main.go) dispatches report, install and ordinary
boot. [Host preparation](../../init/prepare.go) runs once. The
[host supervisor](../../init/host.go) keeps watches, leases and queues
alive across k3s exits. The child owns its log drain. Shutdown gives it
one second before proceeding. A blocked disk write can finish later.

An installed boot can grow a recognized partition. Missing roles stop
the boot. Only a [deliberate install](111-one-install.md) may reclaim
the declared disks on installed machines. The [direct kernel boot
case](../open-problems/init-can-format-or-wipe-a-disk-after-a-failed-check.md)
remains open.

For a network edit with a working fallback, init leaves the previous
Machine proven. It records the candidate as rejected before trying it
so even an older slot boots the previous settings after interruption.
The machine operator must read this node's current boot ID from the
API and match the running bytes. After ten minutes without proof,
init rejects the edit and requests one reboot. A first seed has no API deadline.
A standalone machine can save its seed offline and later prove a
staged edit through its own local API. See the [store](../../machine/networktrial.go)
and [operator](../../machine-operator/networktrial.go).

The release deadline starts before network waits. Init checks the
trial again before resetting. BIOS writes now flush the boot device.
A [cut before the arm](../open-problems/a-power-cut-before-the-arm-can-reject-an-untried-release.md)
can still make a release look tried. UEFI classifies BootNext against
the proven slot even if BootOrder changes.

## Verification

During the installer change the QEMU smokes reached Ready in 15 seconds
under UEFI, 14 under BIOS and 15 on the UEFI hardware shape. Reinstall
reclaimed three disposable disks and installed slot A on both firmware
types. The final Go suite covers late disks, delayed Wi-Fi, promotion
at expiry, trial interruption, DHCP renewal and expiry, child I/O
and fallback with an older reader.

On 2026-12-14, `make test` passed. We ran the [five-machine
upgrade](../../dev-cluster/upgrade.md) twice on fresh disks, once
under UEFI and once under BIOS. Both runs started from the published
release and used the same local candidate built on `db36d7cb8`
with the 110b changes. The digests identify the served `release.yaml`.

| Build | Version | SHA-256 |
| --- | --- | --- |
| Published | 2026.12.13-001 | `20704218150afde9744ffb68ba6bd4b713773bbda8c2f277b21ef93817a62155` |
| Local candidate | 2026.12.14-911 | `ee0d8ddefd45fb65b3668d4926a341d56b14aa1d9e83ff60ebff460ae9e510df` |

A follower ran the new image under the old template. After a leader
updated the template, a held follower ran the old image under the new
template without rebooting. On both firmware types all five machines
finished Ready on B with matching operator images, renewed Node leases
and no remaining turn. These leases show that the kubelets rejoined.
The DHCP tests used a fake clock.

The final fresh installs reached Ready in 15 seconds under UEFI,
13 under BIOS and 15 on the UEFI hardware shape. All three reported
the kernel settings and applied every k3s manifest. The simulated
hardware report also wrote a proposal to the stick.

The candidate still needs the interruption, power cut, panic, wedged
k3s, incompatible operator, missing image, interrupted root switch and
deliberate downgrade drills. Check lease expiry and bad network edits
on guests too. No physical machine was tested.

> [!WARNING]
> **Release gate. This can ship in one OS release.** Capture the
> 110a baseline first. No preparation release, operator update or new
> disk format may be necessary to boot the previous slot. Compare the
> candidate with that baseline before rollout. We recommend running
> this version in the fleet before adopting a new handoff.

## Original proposal

Today a reader has to follow both `main` and `clusterLife` in
[`init/main.go`](../../init/main.go) to see which work runs again when k3s exits.
This part of [`liken` milestone 110](../110-refactor-the-boot-path.md)
will give each boot path a visible end and separate the host's
lifetime from a child's. The result will run with today's operators,
persistent state and the explicit wipe option on older media. See
[111](111-one-install.md) before changing unattended installs.

## Fix the boot failures before moving each path

Each fix will have its own decision and regression tests. Compare
the split below with the corrected behavior. If a fix requires a new
reader on the other slot, stage that change separately under the
compatibility rules in milestone 110.

1. Reproduce the disk probe and reinstall failures.
   Require evidence that a disk is safe to claim or resume. Short
   reads, failed probes and unknown contents must leave data intact.
   Before reinstall wipes anything, check every disk, layout and
   payload. Fail a wipe and a reread in turn. Verify later disks stay
   untouched and the console identifies what already changed.
2. Reopen the store in the staged, seed and late-disk cases from
   Machine proof.
   Preserve the last working bytes through disk discovery and a failed
   join. Decide how to prove the exact network edit and recover locally,
   including first installation and intentional offline use. Test a bad
   interface, an API outage and a fallback boot. Require recovery without
   a reboot loop or a seed overwriting an existing manifest.
3. Fix trial recovery.
   Block Wi-Fi and fail subscriptions across the ten-minute deadline.
   Require one reset for an unproven trial even before k3s starts.
   Promote B and stage A before one wake. Confirm B stays preferred
   without a reset, including at expiry. Decide how to handle unreadable
   evidence. Run the missing-image and interrupted root-switch drills
   separately from install, report and self-test. Correct the guidance
   on local timeouts and what an offline radio can report.
4. Test child I/O
   with a late supplicant attachment and a blocked final k3s log write.
   Require no surviving attachment, the final line on a normal exit,
   and bounded shutdown when a descendant holds the pipe open.
5. Repeat the DHCP lease test
   across a k3s restart. Exercise renewal, rebinding, expiry and a
   changed address. Check the kernel configuration and reported facts.
   Decide how k3s follows the change and prove the host can recover
   without the API. Check that the host stops using an expired address.

The firmware work will also cover the BIOS writes.
Cut guest power after arming, changing the default and repairing
`grub.cfg` in separate runs. Check the actual next slot, subsequent
default, rejection and bootable configuration on disk. Distinguish an
interruption before the arm from a lost write after reported success.
On UEFI, change `BootOrder` and check that `status.firmware.bootNext`
still distinguishes a pin to the proven slot
from a pending trial.

## Split the paths in execution order

Each step will keep the existing calls in order. Ordinary Go calls in
`init` will show the dependencies. A second process or a service
manager would have to transfer open connections and child ownership.

1. Keep the startup fault and PID check ahead of `maybeSwitchRoot`.
   Preserve the re-exec marker and test the agreed failure path for
   each boot mode.
   Skip the root switch for reports and either installer flag.
   Refuse the legacy flag alone before storage setup.
   After mounting essentials, redirect output before starting the
   one reaper. Start it before any child. Mount EFI variables and
   load the OS modules before choosing the path.
2. Give report precedence even with conflicting flags. It will write
   the proposal and end before storage settlement. The installer
   will check the seed `Cluster` before touching disks and reclaim
   the declared disks before settlement. Apply the `liken.slot`
   override on ordinary boots. Installation will keep its prompts
   and power off. Preserve `failBoot`'s identity and storage messages,
   failure record and installer wait.
3. Share partition creation and mounting. Installation must keep
   the checked seed. Only ordinary boots may choose an on-disk
   configuration. Keep the read-only
   peek and unmount in `manifests.go`. Try staged then proven, using
   the seed only when neither candidate is usable at selection.
   If staged storage fails and proven is available, tear down, record
   rejection and retry with proven. An exhausted attempt will still
   fail the boot. Carry the chosen bytes, parsed document, source
   and hash alongside the mounted roles and resulting boot record.
   Preserve the distinction between the selected source and what
   `settleManifests` records after a successful promotion.
4. On ordinary boot, collect crash and failure records, observe
   firmware order through the existing actuator and settle the
   release before choosing the `Cluster` and registry credentials.
   Apply declared modules, serial attachments, features, hostname,
   sysctls, request sizes and limits before the world report and
   network setup. Keep reporting connections even after a network
   error. Only here will a failed `os.Stat(k3sBinary)` take the
   self-test power-off path on a self-test image. An installed trial
   missing k3s will need its recovery path. One-shot k3s still starts k3s.
5. Finish preparation once. Settle image imports, write k3s and
   registry settings, persist the node password and handle former
   leader state. Keep the initial clock step, resolver, mounts, logs
   and hardware snapshot before publishing boot facts, the running
   `Machine` and then the running `Cluster`. Preserve the current
   handling of each error, including failures that only log.

## What will survive a k3s restart

Pass each consumer only what it will keep. Networking will retain the
connections and radio session. Clock discipline and the leader's time
responder will share the prepared clock. The module loader will keep
the boot settings, attachment state and module results. Restart
handling will retain the running configuration and credential identity.
Recovery will keep the actuator and the trial selected at boot.
Installer choices and discarded storage candidates will end at boot.

Keep the existing component guards and start order, including the
hardware, disk link and serial watches. Keep the intent queues,
module loader and restart state alive across child exits. Today
`provingWatch` starts after networking and clock setup, before the
`wedge-k3s` fault. The split will preserve the earlier deadline
established by the trial fix and keep recovery available before
supervision starts.

Keep the notify socket and first-ready callback outside the child
loop. `k3ssupervisor.go` will retain stop deadlines, retry delays and
one-shot shutdown. Only readiness from the current child will finish
a pending restart. Only the first readiness on a leader will start
its node report. Preserve work that runs at each k3s start, including
[leader manifest handling](101-a-leader-applies-its-manifests-once-at-each-k3s-start.md).

## How to check the split

Before each move, capture the outcomes on the original code. Extend
`cmdline_test.go`, `reportboot_test.go` and `install_test.go` for
overlapping flags and a bad seed. Check that the machine disks stay
unchanged. Use the temporary mounts and stores in
`manifestpeek_test.go` and `manifests_test.go` to compare selected
bytes, rejection, published source and files after a failed promotion.
Capture the original promotion of a staged document or seed before
networking. After the fix, assert the agreed proof point instead.

Use `startSupervisor` in `k3ssupervisor_test.go` with the fake clock.
Exit a child during a restart, send readiness from the old PID, then
from its replacement. Check the running files and facts before and
after readiness. Keep the original trial deadline across the restart
and check that a reboot can still interrupt a stuck child. Run
`make -C liken test` and compare the UEFI and BIOS boot, restart and
fallback observations from [`liken` milestone 110a](110a-test-boot-and-upgrade-recovery.md).

Stop at any changed disk write, proof point, deadline, message or
terminal action. Undo the affected move and reproduce the difference
separately. The completed split will require no migration or new file
protocol. Booting the previous slot will use the same files. Close each
case with its fix and regression evidence as described in milestone 110.
