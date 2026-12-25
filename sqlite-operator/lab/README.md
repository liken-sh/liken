# SQLite on the QEMU fleet

Run these commands from `sqlite-operator/lab` on a Linux laptop. Use a
dedicated checkout. The guests are disposable, and the instrument pods
are privileged. Never apply these manifests on another cluster.

## Before the first boot

The host needs Bash, Make, Go 1.27.5, KVM, QEMU for x86-64, OVMF
(the 4M files under `/usr/share/OVMF`), Docker with Buildx, kubectl,
jq, curl, GNU coreutils, util-linux including waitpid and sfdisk, and
e2fsprogs including debugfs. Run as an ordinary user with access to KVM
and Docker.

The five guests each get three vCPUs and 1 GiB RAM, **5 GiB total**
plus process overhead. This is the disk-boot budget of the liken lab.
The installer unpacks the release in RAM, so installation runs one
4 GiB guest at a time before any disk boot. Each guest has four sparse
4 GiB raw disks. Reserve space for the channel, registry, media and
failure images too. The three-guest option uses 3 GiB after installation.
Choose the size before the first boot and keep it for this state directory.

```sh
make test
# Optional for a smaller fleet
# export NODES=3
make up
make images
make drill DRILLS="install cuts rolling schema" CUTS=1
make down
```

The other drills are in the blocks below.

`make test` runs offline. The hooks of the component check the scripts
with ShellCheck: run `prek run shellcheck --all-files` in the directory of
the component.

`make up` resolves the public release channel once, or takes
`VERSION=yyyy.mm.dd-nnn` on first use. It downloads the matching CLI,
fetches the release by the digest of its release document, mints the
identity, packs the layer, installs the machines and waits for k3s,
Ready nodes and the running release. A second start reuses the disks.
An install that stopped in the middle starts again with new disks.

`cluster.yaml` turns on the feature `network-policy`, so the policy of the
operator is in force during every drill. On a cluster without the feature,
the API server accepts a `NetworkPolicy` and nothing enforces it. If you
turn the feature on in a running cluster, restart every machine: a follower
that restarted before the leader enforces no policy until then.

`make images` builds the lab programs and the root `sqlite-operator`
bake target. To use an existing local image, run
`make images OPERATOR_IMAGE=sqlite-operator:dev`. The loopback registry
serves the guest mirror at `10.0.2.2:19550`. `deploy.sh` names the
operator image by its digest, so after another `make images` the install
drill or `make deploy` rolls the new build out.

The install drill runs `make deploy`'s script. Run it first. After that,
choose any ordered list, or run a single script such as
`bash drills/restore.sh`. The runner stops at the first failure.
The 2+3 partition needs five guests. Keep `RATE` low for long campaigns. At two
transactions per second per node the host can record over four hours
of continuous load with all five writers answering every wait.
Use `RATE=1` for 500 boots in one run.

## Running in blocks

Run the blocks in this order. The first one is the shortest that shows
whether the operator works on a real cluster at all: an install, the
workload, one power cut, one restart of the agents, and a change of the
schema. Go on only when it passes.

```sh
# 1. Does it work?
make drill DRILLS="install cuts rolling schema" CUTS=1
# 2. Disks and power
make drill DRILLS="lie bit bit-early restore full clock kill-repair disk-fails flush-fails copy-waits"
# 3. Nodes and Databases that come and go
make drill DRILLS="drain-one drain-two drain-busy leave fill recreate remove-disk"
# 4. The network, and a node without its agent
make drill DRILLS="partition agent api"
# 5. The CA
make drill DRILLS="rotate-ca overlap-ca"
# 6. The night
make drill DRILLS=cuts CUTS=100 RATE=1
make drill DRILLS=mix MIX_SECONDS=3600 SEED=42
make drill DRILLS=renewal
make drill DRILLS=retire-ca
# A measurement, with nothing else on the host
make drill DRILLS=import
```

Blocks 1 to 5 are meant to take 30 to 60 minutes each. That is an estimate
from the waits in the scripts: `api` waits 10 minutes, `agent` 5, and
`overlap-ca` 10. In the night block, the mix takes an hour, `renewal` waits
up to 66 minutes, and `retire-ca` at least 71. The column `seconds` of the
summary has the real times. Move a drill to another block when they do not
fit.

A `make drill` stops at its first failure. The night has one command for
each drill, so the next one still runs. Paste the lines together, and read
all four summaries in the morning. Only `install` has a fixed place.
Everything after it can run in any order, and a block can run again alone.

`make down` stops the machines at any time, and `make up` starts them
again with the same disks and the same cluster. The machines have no
clean shutdown here: `make down` cuts their power, as the drills do. In
the middle of a drill, `make down` first ends the drill, and the summary
says `STOPPED`. A signal INT or TERM to `summary.sh` ends the drill and
leaves the machines running.

The file `state/dirty` exists while a drill runs, and stays when the drill
could not undo its changes. `make up`, and the next `make drill` when it
finds the file, then remove whatever a drill can leave: a dead guest, a
rule of the switch, a frozen or full disk, a wrong clock, a cordon, the
namespace and the labels, the settings and the CA of a certificate drill, and a replaced agent.

A drill that stopped starts from its beginning. Two drills are long because
of a count, so split them:

```sh
make drill DRILLS=cuts CUTS=50 RATE=1     # ten times for the 500 of a release
make drill DRILLS=mix MIX_SECONDS=900 SEED=43
```

Each block of cuts begins at the first node, so use a multiple of the
number of nodes. The default is 100 cuts, and an hour of the mix. Give
each block of the mix another seed.

The drills run one at a time, and `state/drill.lock` holds the others
back. They share the labels of the durable nodes, the one port of the
account, and the one rule of the switch. Most of them also stop a machine,
a link, or every agent, which the other drills would take for a failure.

## Files and addresses

All generated lab files are under the ignored `state/`, including the
admin key and images that can contain secrets. Never publish it.
`make down` keeps it. To start over, stop the lab and move that directory
aside. The command checks the PID, process arguments and absolute pidfile
before signalling each QEMU, recorder and switch. It removes the registry
by recorded container ID after checking its name. It needs no API access.

The scripts ignore the ambient kubeconfig. Each cluster call checks the
minted file's digest, local CA, context and exact loopback endpoint
`https://127.0.0.1:19543` and passes the file explicitly. A bad credential
stops the drill. The cluster NICs use the switch on loopback UDP
19570–19575. Each guest also has its own QEMU user network. The API
forward, registry, switch and account have separate ports from the
other repository labs. Only run one SQLite lab on a host.

## What the checker sees

Each writer is an ordinary non-root app with an inline CSI volume.
It uses the repository's version of modernc.org/sqlite, a pure Go
build independent of the agent's SQLite library. It inserts numbered
keys, updates them and deletes some of them. Half the operations target
eight contested keys. Set `CONFLICTS=false` for private keys only.
`RATE` sets the offered transactions per second per writer, from 1 to 100.

The account is a host process at `10.0.2.2:19551` from the guest.
It syncs each JSON line before answering. The writer reports its intent
with the previous version under the write lock, then reports the commit.
An intent covers the crash window between COMMIT and the second report.
An intent alone proves authorship only. Each socket reply records the
range, durable counter and overwritten keys. Up to 12 waits per writer
can be outstanding. When the agent is absent the writer continues to
commit. A cut can interrupt the report of a reply, so the durability
check covers only replies the host actually received.

The follower subscribes to `changed` and reads newer shadow rows,
including tombstones, restarting from zero at a site change. At the end
all writers pause and each survivor writes one final marker. Each app
waits for every marker and its follower's counter, then exports SQL rows,
lost records and the independent follower view. Before the export, each
app asks its agent with `catchUp`, and waits until its copy has every
durable edit. A missing notification
eventually returns the stale view for diagnosis. With coalesced events
the guarantee is equality at the end, not one notification per edit.

The writer also records each write that SQLite refused. Only the drills of
the CA require that there is none, and they print the longest time without
a commit on each node.

The checker prints four lines and exits nonzero on any violation.

* **agreement** compares keys, versions, values and tombstones.
* **durability** walks the recorded chain of parents from live rows,
  tombstones and lost versions. It requires every acknowledged edit to
  be reachable, even if a reply named an overwritten key. No replies fail
  the check. Parent links outlive the seven earlier runs in a shadow.
* **authorship** rejects rows missing from the account, including changed
  values with a known stamp and rows with no shadow.
* **follower** compares each follower's final rows and counter with SQL.

The summary TSV in `state/results/` points to each run's log, account,
image IDs, versions and snapshots. Its column `measured` has the times
that the drill took on the host's clock, such as `boot_to_caught_up`.
A time that a drill took several times shows as lowest/median/highest.
`first_durable` is the time from the creation of the writers until each one
committed, and node 1 had a durable answer. Replay a run with

```sh
dir=state/results/run-...
state/workload check "$dir/first.ndjson" "$dir"/node-*.json
```

Use `replacement.ndjson` after recreation. The recorder caps a line at
16 KiB and a run at 500,000 records or 256 MiB. Snapshots are limited to
32 MiB per node. Exceeding a limit fails the run.

On failure the exit trap collects status, Events, agent logs, database
directories, metrics, consoles and raw data and pod-log disks under `failure/`
before undoing faults. An unavailable guest or API can prevent live
exports. The host disk copies remain available then. A live copy made
during writes can be inconsistent. Check the error files as well.
The ordinary deadline is 30 minutes, API isolation gets 40 minutes,
renewal gets 90 minutes, `rotate-ca` and `overlap-ca` get 60, `retire-ca`
gets 150, the mix gets 30 minutes more than its length, and
cuts get 20 minutes plus 11 minutes per cut. Collection and recovery have separate bounds.

## Drills

Every drill uses a fresh namespace and Database and ends with the four
checks on every remaining writer.

| Script | Action and evidence |
|---|---|
| install | Apply the lab overlay and wait for real commits through every first mount and a durable reply. Then apply the example of the manual exactly as its page has it, and commit ten transactions of 500 rows in its pod. |
| rolling | Restart the node DaemonSet while clients write. Require progress, a completed rollout and a durable reply on every node. |
| drain-two | Drain the keeper on the first node with two eligible durable nodes. Verify eviction, continued writes and restored readiness after uncordoning. |
| drain-busy | Let four nodes write all the time and one be idle. Require `SafeToEvict` on every node within 60 seconds, again after 30 seconds of writes, and on each drained node. Drain the keeper from one node after the other while the writes go on. |
| drain-one | Repeat with one eligible node and one requested copy. Both drains select the keeper pods so they leave the control plane and writer DaemonSets running. |
| leave | Remove the last guest and delete its Node after an acknowledged write. Require that its `DatabaseCopy` goes. Check survivors without bringing its disk back until teardown. |
| fill | Remove the last Node before creating the Database. Let it join with no copy of that UID and require the earlier marker there. |
| api | Cut TCP 6443 between the sole leader and all other guests for ten minutes. Check remote writes during the outage and reboot the last guest. Its kernel must boot during isolation and the writer must return after healing. The host and leader retain local API access. |
| partition | Cut peer traffic between two and three nodes. Write the same key on both sides, require API readiness, heal and find the losing version. |
| cuts | Rotate SIGKILL through all guests immediately after fresh writes. Require a new boot and local commits after each cut. |
| lie | Discard the entire suffix after a frozen baseline, including an acknowledged, synchronously committed marker. Require its recovery. |
| bit | Checkpoint a durable marker, freeze and cut power, flip one bit in its ext4 data block. Require that the agent counts a repaired row, and then the original value. |
| bit-early | The same damage in 8 durable rows, with the power cut milliseconds after the last durable answer. A row may have no checksum on the disk at that time, and the log says how many had none. Require that every node has the right contents of all 8. |
| kill-repair | Fill the table, and flip one bit of a key in an index, which only the agent's own check finds. Kill the agent when it has reported the damage, when the damaged file is aside, when the agent has it open, and one second into the read. Require that each new start goes on with the repair, that the first report after a kill does not say `SafeToRemove`, and the original value on every node. The result is `NOT-HIT` when no kill came between the start and the end of the repair. |
| disk-fails | The same damage on a node that is cut off from the others and has an edit that no other node has. The sector with that edit in the damaged file then gives a read error. Require `DiskFailed`, and that the file stays and `SafeToRemove` stays `False`, also after the other nodes are back. Boot the node with a good sector, and let every flush fail while the agent repairs. After another boot with a disk that is well, require the edit on every node. |
| flush-fails | Let every flush of the data disk fail on a node that has an edit that no other node has. ext4 then takes no more writes. Require that a program gets an error of SQLite, that the pod can leave the node, that `SafeToRemove` stays `False` while the edit waits, that no edit of another node becomes durable when only this node could confirm it, `DiskFailed`, and at most one restart of the agent. Boot the node with a disk that is well, and require the edit on every node with no other step. |
| copy-waits | Three durable nodes with keepers. On one, damage the first page of the database, which has an edit that no other node has, and fill the disk with the reserve gone. The copy then waits for a person, with the reason `DamagedFileNotKept`. Require `EvictionSafe` with `node-2` at the end of its message, a drain of the second node, `EvictionSafe` `False` with the reason `CopyClosed` and a refused drain of the third while the second is away, and that drain once the second is back. Free the space, and require that the copy repairs itself, one allowed disruption, and the edit on every node. |
| remove-disk | Replace the disk of a durable node while the four others go on writing. Cordon the node, let its pods leave, and require `SafeToRemove` within 30 seconds. Then cut another durable node off, and require that no edit becomes durable through the cordoned one. Cut the power and make an empty file system on the disk. Require that the node gets a new copy, that edits become durable through it again after the uncordon, and that every edit with a durable answer is still there. |
| restore | Revert a non-keeper's data disk to an earlier snapshot after more acknowledgements. Require a new site. |
| full | Fill the dedicated filesystem. Require the condition `DiskFull`, and commits in the space that the agent gives up for them. Cut the node off from the others and write an edit there. Fill the rest too, require SQLITE_FULL, progress elsewhere, and `SafeToRemove` `False` because of the edits that wait. Cut the power, boot with the full disk, remove the fillers and require another acknowledgement, and the edit on every node. The kubelet has another disk here, so the drill does not show what it evicts when it shares the disk. |
| clock | Set the last guest one year behind and ahead. Verify timestamps on fresh private inserts and restore time after each change. A correction by time sync before the insert fails the test. |
| renewal | Request one-hour leaves. After the first served leaf expires, require a new serial from the same running agent, a fresh TLS 1.3 handshake and another acknowledgement. The CA stays the same, because it renews after two thirds of its lifetime. |
| rotate-ca | Follow the guide "The CA was compromised" twice during writes: once with the last guest off, once with it cut off from the API server only. Require that the four other agents link again under the new CA and refuse a leaf of the old one, and that the last node joins with nobody's help. In the second round it runs on with its old certificate, so require that it keeps writing and gets no durable answer until the cut heals. SQLite may refuse no write on a running node, and none may go 30 seconds without a commit. Needs five guests. |
| overlap-ca | Change the key type of the CA, which starts the ordinary rotation at once. Require durable answers on every node after each agent restarts, that both CAs are trusted, and the same rule for the writes. The old CA is still trusted at the end. |
| retire-ca | The same rotation with one-hour leaves, and then the wait until the operator retires the old CA. Require that the agents refuse a leaf of the old CA, and the same rule for the writes. |
| import | A measurement, for a quiet host. One program on node 1 commits a row every 200 ms and waits for exactly that edit. Each program is a pod of its own, and its numbers are in the log of the pod, so a connection that breaks loses none. Another one imports `ROWS` rows of 100 bytes, 200,000 by default, on node 1, on the other durable node, and on a node that is not durable, each time in one transaction, in transactions of 500, and in transactions of 500 with a wait for durable after every 5,000 rows. The log shows how long an edit waits for the lock of SQLite, and how long it takes from the start, from the lock, and from the commit until it is durable: the median, the 99th percentile, and the maximum before, during, and after each import. It also shows the time of the import and how many rows the imports before it added. The drill starts only when the k3s of each node uses less than 60 % of a CPU, and it shows the memory of the k3s server before and after. The same rows go into an ordinary SQLite file on the same disk first, and the log shows how many times as long each import takes. It also shows how long a durable answer takes when another program on the node takes the lock right after the commit and holds its transaction for 10 seconds. Require 99 % of the edits to be durable less than one second after they have the lock, before, during, and after each import that waits. The other imports and the wait for the lock are shown without a limit. |
| schema | Add a defaulted column with one guest away. Require writes of a non-default value before and after its return. |
| recreate | Remove the clients and Database and create a new UID under the same name. Start a separate account and reject old rows. |
| agent | Replace only the last agent container with an idle image for five minutes. Require local writes without acknowledgements and renewed durability afterward. |
| mix | For `MIX_SECONDS` choose power cuts, peer cuts, slow links and disk restores from Bash RANDOM seeded by SEED. Log each choice and check progress after recovery. Scheduling and disk timing vary between runs. |

`pull-cut` is in no block, because it tests liken and not the operator. It
pulls a new image on one node, cuts the power `PULL_CUT_SECONDS` after the pod
runs, 5 by default, and requires that another pod with this image runs after
the boot. containerd records an image as unpacked before its files are on the
disk, so the program can be an empty file then, and `exec format error` is all
that a pod gets from it. The other drills run `sync` on every node first, so
that this cannot stop them.

## What the faults mean

The switch classifies direct IPv4 TCP and the inner packet of flannel
VXLAN on UDP 8472. A peer cut drops TCP 8443 in both directions.
The reverse cut drops API traffic and leaves peers alone. A slow link
adds 120 ms one way and drops every tenth frame. Healing requires a
nonzero affected packet count. These are lab transport assumptions.

On liken the upper layer of the root filesystem lives in RAM. The
[storage roles](../../liken/init/storage.go) mount persistent pod data
at `/var/lib/liken/pod-storage`, and the deployment keeps its copies in
the directory `sqlite` there. The dedicated fourth disk has only that
storage role.

The [QEMU cache modes](https://www.qemu.org/docs/master/system/qemu-manpage.html)
control direct I/O, write caching and whether flushes reach storage.
The lab uses `cache=none` for direct I/O with flushes. SIGKILL loses
guest RAM and interrupts in-flight I/O. With `writeback`, the host page
cache survives a QEMU kill. With `unsafe`, QEMU can ignore a flush,
but a host write may still persist. Neither forces a particular loss.

`blkdebug` injects an I/O error. The drills `disk-fails` and
`flush-fails` put it under the data disk of a running guest over QMP, so
the kernel of the guest gets the error from its disk.
[blklogwrites](https://github.com/qemu/qemu/blob/master/block/blklogwrites.c)
records operations including flushes and FUA. Reconstructing a chosen
durable prefix from that log requires a separate replay tool.
[blkreplay](https://www.qemu.org/docs/master/system/replay.html) belongs
to deterministic VM execution replay. Instead, `fsfreeze` flushes ext4
and blocks writes while the host saves the last honest image. After
thaw, commits using SQLite FULL succeed and peers can confirm them.
Killing QEMU and replacing only this disk makes every later write
disappear, including synced ones. The older-image drill uses the same
mechanism at a different point in the workload.

No VM establishes how a physical flash controller orders writes, tears
sectors, wears out, retains data during a brownout or handles power loss
in its own cache. All guests share a host, clock source and storage.
