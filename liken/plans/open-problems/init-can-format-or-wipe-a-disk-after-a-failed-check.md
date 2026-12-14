# Init can format or wipe a disk after a failed check

Open bug, recorded and reproduced in unit tests on 2026-12-14 at
`b673d51a1`.

A short read on an existing partition sends init down the same path
as a first boot that stopped between partitioning and formatting.
On a whole disk, plain install can accept unfamiliar data as blank.
The [install guide](../../docs/content/docs/guides/install.md#L235-L258)
promises that plain install refuses unfamiliar disks and preserves
existing data disks when replacing a system disk.

Even with explicit permission to wipe, reinstall can leave a partial
installation. If a declared disk never appears or a wipe fails, init
still wipes the next disk. It can discover too late that the layout
will not fit or that the release payload is corrupt.

## Evidence

- `hasExt4` in `init/ext4.go:25-36` and `HasFAT32` in
  `disks/fat32.go:294-305` return false on open or read errors.
  `needsFilesystem` inverts that result for a partition found by
  name. In `init/storage.go:444-481`, `mountRole` then calls
  `formatSlot` or runs `mke2fs`.
- `isBlank` in `init/claim.go:44-65` checks only for MBR, GPT and
  ext4 signatures in the first 2 KiB. If none match, `planClaim`
  can plan a partition table that `applyClaim` writes
  (`init/claim.go:182-211`).
- `reclaimManifestDisks` in `init/reinstall.go:67-99` continues
  after either `awaitDevice` or `blankDisk` fails. It returns no
  error to `main` in `init/main.go:117-160`. The cluster document
  check precedes the wipe. Layout planning in `reconcileStorage`
  (`init/storage.go:254-282`) and artifact verification in
  `installToDisk` (`init/install.go:73-89`) follow it.

## The reproduction

Use temporary tests in `liken/init`, package `main`. The first two
tests stopped at the decision. Neither ran a formatter or wrote a
partition table. The third zeroed regular files under `fakeMachine`'s
temporary device directory. No test used a real disk.

1. Write `[]byte("short read")` to a temporary file. Assert that
   `needsFilesystem(path, "ext4", false)` and
   `needsFilesystem(path, "vfat", false)` both return false.
2. Set `head := make([]byte, 2048)`, then
   `copy(head, "unknown filesystem with existing contents")`.
   Write it to a second file. Assert that `isBlank(path)` returns
   `false, nil`.
3. For reinstall, use a Go test overlay with a copy of
   `init/reinstall.go` that replaces `machine.MachineManifestDir`
   with `"."` and drops the unused `machine` import. In
   `synctest.Test`, call `t.Chdir(t.TempDir())` and
   `fakeCmdline(t, "liken.reinstall liken.machine=node-1")`.
   Write this seed to `node-1.yaml`.

```yaml
apiVersion: liken.sh/v1alpha1
kind: Machine
metadata: {name: node-1}
spec:
  storage:
    systemA: {device: /dev/disk/by-id/virtio-missing}
    systemB: {device: /dev/disk/by-id/virtio-vda}
    machineState: {device: /dev/disk/by-id/virtio-vdb}
```

With `sys, dev := fakeMachine(t)`, for each name `vda` and `vdb`
call `dir := fakeDisk(t, sys, name, "virtio2", "block", name)`.
Use `writeSysfs` to set `serial` to the name and `size` to `4096`
in `dir`, and write `keep` to the file named `name` in `dev`.
Call `reclaimManifestDisks()` and assert both files still contain
`keep`. The fake clock reaches the missing disk's deadline.
`blankDisk` writes zeros before the partition reread fails on a
regular file (`init/reinstall.go:127-150`).

```text
boot_storage_test.go:66: a failed superblock read selected mkfs on a found partition
boot_storage_test.go:69: a failed FAT read selected formatSlot on a found partition
boot_storage_test.go:84: classified a nonempty unknown header as blank
liken: reinstall: disk /dev/disk/by-id/virtio-missing did not attach within 30s
liken: reinstall: blanking /dev/disk/by-id/virtio-vda: re-reading the partition table: inappropriate ioctl for device
liken: reinstall: blanking /dev/disk/by-id/virtio-vdb: re-reading the partition table: inappropriate ioctl for device
boot_storage_test.go:27: vda starts with 00000000, want keep
boot_storage_test.go:27: vdb starts with 00000000, want keep
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

What evidence lets init resume an interrupted claim without asking
for a reinstall? Init could record the unfinished claim before
partitioning and clear it after verification, or require explicit
recovery for an existing role with an unknown filesystem.

Return probe errors to the caller. Plain install could use standard
filesystem and partition probes and refuse ambiguous disks. Even a
zero prefix cannot prove that a whole disk is unused. Reinstall could
resolve all disks, check layouts and verify the payload before the
first wipe, then stop on the first write or reread error and report
which disks already changed.
