# 110b, Separate boot from supervision

Milestone 110b. Proposed and built on 2026-12-14.
**First upgrade from 2026.12.13-001 requires stable power.**
No preparation release is required. The previous OS controls the
first reboot. Its power cut failures and the passing tests with
the fixed writer are [below](#which-release-prepares-the-next-boot).
Exercise the new release in the fleet before adopting 110c.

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
The initial DHCP tests used a fake clock.

The final fresh installs reached Ready in 15 seconds under UEFI,
13 under BIOS and 15 on the UEFI hardware shape. All three reported
the kernel settings and applied every k3s manifest. The simulated
hardware report also wrote a proposal to the stick.

## Recovery measurements on 2026-12-14

Each [case](../../dev-cluster/recovery.md) started on fresh disks
under UEFI and BIOS with five guests, four virtual CPUs per guest and
4096 MiB during installation, then 1024 MiB. The builds below used
`37c685230`. Builds 917 and 918 include the trial flush described
below. The two extra fault builds used Go overlays to require a pod
mount that the old template lacks or to look for a missing system
image. None of the trial builds was published.

| Local build | Version | SHA-256 of release.yaml |
| --- | --- | --- |
| Interrupted root switch | 2026.12.14-912 | `8e8d39a625dfbaea180f43ada6fb2d4ab6ee77e12858075e429adcb413963ab9` |
| Missing operator mount | 2026.12.14-913 | `a9eefe787649727d9b26367224b84f3b6778b5e68cf0930276b137c3b312c2ef` |
| Panic at startup | 2026.12.14-914 | `bfeb6cbcba1e43e75c31f6305bd284388beca58af02a9fb9bc377c486a005d6a` |
| Stalled k3s | 2026.12.14-915 | `e8368f8bc158125adb1cb461eec8a9a1716199160265ce97d16e1a28556ad7b4` |
| Missing system image | 2026.12.14-916 | `cdf8b5649d529e6153e3f1565d92dd3f7765ab906dc1a4fb06056899873473b5` |
| Flush before arming | 2026.12.14-917 | `e068063ced729954206144f0081b917e056d80dfb4ce119da621e9224a2bea89` |
| Second build with the same fix | 2026.12.14-918 | `1363b5c18e230e030384c84ab8fe9584251cf3df9dcdc0f2b722a722ac89e689` |

Under both firmware types the incompatible operator failed on the
first follower. The old template lacked the mount and the heartbeat
stopped. No leader upgraded. Interrupting the system image download
produced an unexpected EOF. The old release kept renewing its heartbeat
through retries. Restoring the server let B finish downloading, boot,
earn promotion and boot again.

A kernel panic caused a ten-second kernel reset. An interrupted root
switch and a missing image reset before k3s. With k3s stalled, init
requested a local reboot at 601 seconds on each firmware. In all
eight cases the guest booted A, tried B once and booted A twice.
Both boots of A after the trial had the same rejection, including
the attempted hash and timestamp, and the original Machine and
Cluster hashes.

### Which release prepares the next boot

**Keep the first upgrade from 2026.12.13-001 on stable power.**
That version prepares the slot and selects the next boot. Installing
an intermediate release would expose the same first transition.

Cutting power as soon as the old release reported success under UEFI
left BootNext set to B and the attempted hash on disk. B lacked
`release.yaml` and `deployment.cpio`. The EFI stub could not load
the initrd. A booted and rejected B. With the machine held on Manual
for 90 seconds after staging, B survived the same cut in one UEFI run.
A delay cannot guarantee a flush. Under BIOS the same hold left the
files intact but GRUB still had an empty `try_slot`. A rejected B
without trying it.

Init now verifies the deployment archive against its sidecar and
flushes the target filesystem before writing the attempted hash.
With 917 preparing 918, an immediate power cut after the arm left
the correct selection and files on both firmware types. The machine
booted B, promoted it and booted B again. Separate BIOS cuts after
writing the default and after repairing `grub.cfg` preserved both
changes and the next two boots of B.

### Network recovery on the five-machine fleet

After a full upgrade to 917 on both firmware types, a follower
promoted a valid network edit with the exact staged hash. The next
edit named only `eth404`, a nonexistent interface. K3s restarted
while the API was unreachable. The machine requested one reboot at
601.5 seconds on UEFI and 601.4 seconds on BIOS. It returned with
the preceding proven hash and the rejection of the attempted hash.
Restoring the original network through the API succeeded.

On a private QEMU link, a DHCP server issued an 80-second lease.
We observed renewal and stopped the server. The leased address,
gateway, nameservers and expiry disappeared from status while the
other interface kept renewing the Node lease. The server returned
with a different address. The guest acquired it without a change
in the kernel boot ID. Both firmware types passed.

### Deliberate downgrade

We repeated the five-machine upgrade from 2026.12.13-001 to 917
under each firmware. Changing only the target version back to
2026.12.13-001 gave every machine a turn. All five machines per run
booted A, promoted the old version and returned to Ready with the
same proven Machine and Cluster hashes. Each renewed its Node lease.
Neither run left a pending change or a reboot turn.

After the fix, fresh installs of 917 reached Ready in 10 seconds on
UEFI and 11 on BIOS. The hardware simulation took 16 seconds.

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
