# Init proves a Machine before it tries the network

Open bug, recorded and reproduced in unit tests on 2026-12-14 at
`b673d51a1`.

A follower with a working network can lose its last working
`Machine` manifest as soon as storage succeeds. If the staged edit
names an interface that cannot reach the cluster, a reboot can
select the same edit again. Both OS slots read the same
`proven.yaml` on the `machineState` partition.

Init also marks the image's seed manifest proven on a first install,
which powers off before trying the network.

On 2026-12-14 the storage part of [milestone 110b](../110b-separate-boot-from-supervision.md)
fixed the separate late-disk case. The regression in
[`manifestlate_test.go`](../../init/manifestlate_test.go) checks
that a disk attaching during discovery supplies its original manifest.
This leaves the proof point for a staged change or first seed open.

## Evidence

- On storage success, `settleStorage` calls `settleManifests`
  in [manifests.go](../../init/manifests.go). `Promote` replaces
  `proven.yaml` with the staged file. For a seed, `WriteProven`
  writes the first copy (`machine/staging.go:179-206`).
- In [main.go](../../init/main.go), `prepareBoot` finishes before
  `runInstaller` powers off or `runOrdinaryBoot` reaches `bringUpNetwork`.

## The reproduction

Run two cases of `TestBootStorageManifests` in package `main`
under `liken/init`. Call `settleStorage(".")` with the fake mounts below.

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

| Case | Before calling `settleStorage(".")` |
| --- | --- |
| `staged` | Call `store.WriteProven(a)` and `store.WriteStaged(b)`. |
| `seed` | Leave the manifest store empty. |

Require `settleStorage(".")` to succeed and assert that
`store.LoadProven()` does not return B before network setup.
Both cases returned B. The tests used fake mounts and stopped before network
setup. They did not exercise a failed join or an OS rollback.

```text
=== RUN   TestBootStorageManifests/staged
boot_storage_test.go:56: Staged became proven before network setup
=== RUN   TestBootStorageManifests/seed
boot_storage_test.go:56: Seed became proven before network setup
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

What proves a network edit works, and what should a first boot or
an intentionally offline machine record? Init could keep the previous manifest while trying the new one, as
it does for a `Cluster` document (`init/cluster.go:13-21`).

The operator could confirm the exact manifest hash after this boot
rejoins and reports its own `Node`. A local deadline could allow one
recovery attempt when a working fallback exists. An API outage alone
must not cause repeated reboots. Track disk growth separately because
restoring a manifest cannot shrink a filesystem.
