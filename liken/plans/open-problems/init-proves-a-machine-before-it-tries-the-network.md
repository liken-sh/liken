# Init proves a Machine before it tries the network

Open bug, recorded and reproduced in unit tests on 2026-12-14 at
`b673d51a1`.

A follower with a working network can lose its last working
`Machine` manifest as soon as storage succeeds. If the staged edit
names an interface that cannot reach the cluster, a reboot can
select the same edit again. Both OS slots read the same
`proven.yaml` on the `machineState` partition.

Init also marks the image's seed manifest proven on a first install,
which powers off before trying the network. If the state disk
attaches after init looks for manifests, init mistakes an existing
installation for a first boot. It can overwrite the disk's proven
manifest with the seed without ever reading it.

## Evidence

- `loadManifestCandidates` in `init/manifests.go:85-98` returns no
  candidates if the partition is absent or the ext4 probe fails.
  `settleStorage` chooses the seed when the list is empty
  (`init/manifests.go:309-322`).
- Only then does `reconcileStorage` call `awaitStorageDevices` and
  `recognizeRoles` in `init/storage.go:258-266`. A late partition
  can satisfy the seed's storage declaration.
- On storage success, `settleStorage` calls `settleManifests`
  (`init/manifests.go:327-339,363-386`). `Promote` replaces
  `proven.yaml` with the staged file. For a seed, `WriteProven`
  writes the same path even if it exists (`machine/staging.go:179-206`).
- In `init/main.go:139-172,289-300`, `main` finishes installation
  and powers off or, on an ordinary boot, proceeds to
  `bringUpNetwork` and `clusterLife` after that write.

## The reproduction

Run three cases of `TestBootStorageManifests` in package `main`
under `liken/init`. Use a Go test overlay with a copy of
`init/manifests.go` that replaces `machine.MachineManifestDir` with
`"."` and `machine.MachineStateDir` with `manifestPeekPoint`. This
lets both mounts see the same temporary directory.

1. In each `synctest.Test`, call `t.Chdir(t.TempDir())`,
   `fakeCmdline(t, "liken.machine=node-1")` and
   `store, _ := machineStateDisk(t)`. Set
   `roleMounts[machine.MachineStateRole] = roleMount{path: manifestPeekPoint}`
   and restore it in cleanup.
2. Use `writeSysfs` to set `vda/size` and `vda/vda1/size` under
   `sysBlock` to `2097152` and `131072` sectors. Link the file from
   `diskFile(t, claimedTable(claimedSectors), claimedSectors)` to
   `vda` under `devRoot`. Call
   `ext4Device(t, devRoot, "vda1", machine.MachineStateRole, 16384)`.
3. Make A and B from the `stagedWithMachineState` fixture in
   `manifestpeek_test.go`. Append
   `"  network: {interfaces: [{name: eth0}]}\n"` for A and the
   same line with `eth1` for B. Write B to `node-1.yaml` in every
   case.

| Case | Before calling `settleStorage()` |
| --- | --- |
| `staged` | Call `store.WriteProven(a)` and `store.WriteStaged(b)`. |
| `seed` | Leave the manifest store empty. |
| `late` | Call `store.WriteProven(a)`. Move `sysBlock/vda` outside the fake sysfs tree. Set `events := fakeBlockUevents(t)`. Start a goroutine that calls `synctest.Wait()`, moves the directory back once storage is waiting and calls `events.wake()`. |

Require `settleStorage()` to succeed and assert that
`store.LoadProven()` does not return B before network setup.
All three cases returned B. The late case printed both disk wait
messages. The tests used fake mounts and stopped before network
setup. They did not exercise a failed join or an OS rollback.

```text
=== RUN   TestBootStorageManifests/staged
boot_storage_test.go:56: Staged became proven before network setup
=== RUN   TestBootStorageManifests/seed
boot_storage_test.go:56: Seed became proven before network setup
=== RUN   TestBootStorageManifests/late
liken: storage: waiting for the declared disks to attach
liken: storage: the declared disks attached
liken: storage: the seed manifest is now proven (119e31576a67)
boot_storage_test.go:56: Seed became proven before network setup
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

What proves a network edit works, and what should a first boot or
an intentionally offline machine record? Init could repeat discovery
after the device wait and create a seed file only if none exists.
It could keep the previous manifest while trying the new one, as
it does for a `Cluster` document (`init/cluster.go:13-21`).

The operator could confirm the exact manifest hash after this boot
rejoins and reports its own `Node`. A local deadline could allow one
recovery attempt when a working fallback exists. An API outage alone
must not cause repeated reboots. Track disk growth separately because
restoring a manifest cannot shrink a filesystem.
