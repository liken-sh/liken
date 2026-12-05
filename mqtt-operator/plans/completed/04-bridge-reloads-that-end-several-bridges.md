# 04, Bridge reloads that end several bridges

Proposed and built on 2026-12-04. It works around two faults of
Mosquitto 2.1.4, and the workaround goes when a Mosquitto release
fixes them. A fix for upstream is written and not yet sent. The drill
on the `lab` fleet has not run. A review on the same day found faults
in the scripts of the broker's pod and in this plan's account of a
restart, and "Corrections on 2026-12-04" at the end records them.
On 2026-12-05 the maintainer decided to keep the workaround and not
to send the fix upstream now. This plan does not include the fix.

On 2026-12-05, [plan 07](07-retained-messages-on-a-volume.md) gave a
`Broker` an optional volume. A broker with one runs with
`persistence true`, and Mosquitto saves its retained messages when the
reloader's restart stops it, so the restart keeps them.

[Plan 02](02-bridges.md) gives each `Bridge` a connection whose name
ends with a digest of its settings, and the `reloader` sends Mosquitto
a SIGHUP after each change, so that Mosquitto replaces only the
bridge that changed. This plan changes how Mosquitto reads the
bridges and what the reloader sends.

## The problem

`bridge__reload()` in `src/bridge.c` of Mosquitto 2.1.4 runs on each
SIGHUP, and it has two faults.

- **One SIGHUP that ends two or more bridges skips one of them.** The
  function destroys each bridge whose connection name left the
  configuration, in a loop over the array of bridges from the start.
  `bridge__cleanup()` moves the last bridge of the array into the
  slot of the destroyed one, and the loop then goes on to the next
  slot. So the moved bridge is not checked. When that bridge is also
  gone from the configuration, it keeps its connection and its old
  settings, and its successor does not start, or starts beside it and
  shares its context. The next SIGHUP that changes that bridge stops
  Mosquitto with a segmentation fault, exit code 139.
- **A SIGHUP whose read of the configuration fails still runs
  `bridge__reload()`.** When a bridge runs, that stops Mosquitto with
  a segmentation fault.

The operator causes both. A Mosquitto bridge ends when its connection
name leaves the configuration, and the name changes with each change
of the `Bridge`. One write of the `Secret` `<broker>-bridges` renames
several connections when a credentials `Secret` that several `Bridge`s
use changes, when the address or the port of a remote `Broker`
changes, or when a release of the operator changes the text that it
writes. The kubelet writes the `Secret` into the pod only at its next
sync of the pod, so two writes that each rename one connection can
reach Mosquitto as one change, such as a `kubectl apply` of two
`Bridge`s.

The second fault came from `include_dir /mosquitto/bridges`, with one
key `<bridge>.conf` for each `Bridge`. When the kubelet removes a key
of a `Secret`, it renames `..data` first and removes the key's link
after (`AtomicWriter.Write` in `pkg/volume/util/atomic_writer.go`).
The reloader sends SIGHUP on the rename, so Mosquitto's read in that
time can find a link to no file and fail.

Runs of `eclipse-mosquitto:2.1.4-alpine` in Docker on 2026-12-04
showed each fault. With two, three, and four bridges renamed in one
SIGHUP, one old bridge stayed connected and copied its old topics,
and a later change to it stopped Mosquitto with exit code 139. In one
run of the kubelet's sequence of writes against `include_dir`, 20 of
81 reloads failed to open a removed key's file. A failed read with a
bridge running stopped Mosquitto.

## The design

**One file.** The operator writes every `Bridge` of a local `Broker`
as one connection in the key `bridges.conf` of the `Secret`, in the
order of the `Bridge`s' names, with a blank line between connections.
The text of each connection does not change. The CA of an external
remote end is still its own key, `<bridge>-ca.crt`. The `Secret` has
`bridges.conf` also when the `Broker` has no `Bridge`, so the link of
the key exists from the pod's start and the kubelet never removes it.

**A copy that Mosquitto reads.** `mosquitto.conf` has
`include_dir /mosquitto/loaded`, a memory `emptyDir` of the pod.
Mosquitto has no setting that includes one file. Mosquitto's
container copies `bridges.conf` there as it starts, and then runs
Mosquitto in the same process. The reloader replaces the copy before
each SIGHUP. Each copy is written under a name that does not end in
`.conf` and renamed over the last one, so Mosquitto never reads a
link or half a file. The copy is in memory because it contains the
remote ends' passwords, as the `Secret`'s volume does.

**A restart when a SIGHUP would end more than one bridge.** The copy
is the file that Mosquitto read last, or reads at its next start or
SIGHUP. When the kubelet writes the `Secret`, the reloader counts the
connections of the copy that the new `bridges.conf` lacks. With none
or one, it copies the file and sends SIGHUP, as before. With two or
more, it sends Mosquitto SIGTERM, and the kubelet starts the
container again. Mosquitto then reads the new file as it starts, and
no bridge survives from the old configuration. A single rename, an
addition, and a deletion keep the SIGHUP and the broker's clients.

A restart disconnects every client of the broker for the time that
Mosquitto takes to stop and start, and the broker loses its retained
messages, because it runs with `persistence false`. Each client
publishes its retained state again when it connects:
`media-operator`'s `Bus` from `onConnect`, the `media-screen` crate
from `connected()`, and `library-operator`'s reports on their next
pass. A work list of `library-operator` is published once, so a
restart clears it, its videos stay in the gap, and the next library
`Job` lists them again (`worklist.go`). The pod, its certificate, and
its address stay.

The reloader also waits before each SIGHUP until Mosquitto catches
the signal, because a SIGHUP before Mosquitto sets its handler stops
the process, and the reloader can send one right after a restart.
After 5 seconds it stops Mosquitto, which then reads every file as it
starts. The reloader acts on the rename of `..data` and on an
overflow of the inotify queue, and no longer on a link that the
kubelet adds or removes, because the links of `bridges.conf`,
`tls.crt`, and `tls.key` never change. Mosquitto reads a bridge's CA
file only when the bridge connects, and tries again after a failed
connection.

When a Mosquitto release fixes `bridge__reload()`, the restart goes,
and the reloader sends SIGHUP for every change again. The one file
and the copy can stay, because they cost nothing.

## Alternatives set aside

- **The operator compares two writes, and a change of the pod
  template replaces the pod.** The operator would put a new value in
  an annotation of the template when one write of the `Secret` drops
  two or more connection names. The kubelet can apply two writes in
  one update of the volume, and the operator cannot see which version
  the pod has. So it misses two `Bridge`s changed a short time apart.
  A comparison against the last replacement of the pod would replace
  it for two single changes months apart. A replacement also waits
  for a new certificate from the signer.
- **The reloader withholds SIGHUP while a link of `<bridge>.conf`
  points to no file.** A run on 2026-12-04 showed that this stops the
  failed reads, but it does not help the first fault, and a withheld
  SIGHUP needs a later event to send it.
- **A Mosquitto image with the fix.** The fix is written and not yet
  sent upstream. A patch on Mosquitto is a build that `liken` keeps
  until upstream releases the fix.
- **Stable connection names and `bridge_reload_type immediate`.**
  Plan 02 set this aside, because each SIGHUP for a renewed
  certificate would then reconnect every bridge, and a deletion of
  two bridges still ends two at once.

## How the work was proved

The Go tests check that the `Secret` has one key `bridges.conf` with
a connection for each `Bridge` in the order of their names, that a
`Broker` with no `Bridge` has an empty `bridges.conf`, and that the
pod mounts the memory volume, copies the file before Mosquitto starts,
and gives the reloader the three directories. The tests start no
container, so they do not run the script.

A drill on 2026-12-04 ran the operator's rendered `bridges.conf`, the
command of Mosquitto's container, and the reloader's script in
`eclipse-mosquitto:2.1.4-alpine`. A pause container held the PID
namespace, the Mosquitto container had Docker's `--restart always` in
place of the kubelet's restart, and a program repeated the kubelet's
`AtomicWriter.Write` sequence on the `Secret`'s directory.
`mosquitto.conf` had the operator's settings with a plaintext
listener in place of the mutual TLS one. The remote end was a second
Mosquitto.

| Step | Reloader | Mosquitto | Copied to the remote end |
|---|---|---|---|
| three bridges at start | SIGHUP | running | each bridge's topic |
| one bridge renamed | SIGHUP | running | the new topic, not the old one |
| two bridges renamed in one write | SIGTERM | restarted once | the new topics only |
| one bridge renamed after the restart | SIGHUP | running | the new topic only |
| a bridge added with a key of its own | SIGHUP | running | each bridge's topic |
| that bridge deleted, its key removed after the rename | SIGHUP | running | the remaining topics |
| three bridges renamed in one write | SIGTERM | restarted once more | the new topics only |

Mosquitto's log had no error and no failed read. Two further runs
alternated the last two steps 60 times with 50 ms, and 20 times with
1 s, between the rename of `..data` and the removal of the old link.
Each write got one SIGHUP and one reload, with no failed read and no
restart.

The drill also showed that a renamed bridge's old state topic keeps
its retained `1`. `bridge__destroy()` in `src/bridge.c` sends the
remote end a DISCONNECT and publishes nothing on the local topic.
Mosquitto publishes the local `0` only as it starts a connection, in
`bridge__connect_step1()`. The operator reads only the topic of the
current connection name, so the old topic changes no condition. A
restart of Mosquitto clears it.

## Corrections on 2026-12-04

A restart can stop the broker for much longer than the time that
Mosquitto takes to start. "A restart when a SIGHUP would end more
than one bridge" above, and the commit that built this plan, describe
only that time. The kubelet backs off the restarts of a container.
The first restart after the reloader's `SIGTERM` is immediate. When
the container stops again less than 10 minutes after the kubelet
started it, the kubelet waits 10 seconds from the stop before it
starts the container. Each later stop in that time doubles the wait,
to 20, 40, 80, and 160 seconds, and then 300 seconds for each stop
after that. During the wait, the container's state is `Waiting` with
the reason `CrashLoopBackOff`, the kubelet posts a `BackOff` `Event`,
and the broker has no clients. The source of Kubernetes v1.37.3, the
version of `liken/k3s/VERSION`, shows this:

- `pkg/kubelet/kuberuntime/kuberuntime_manager.go`, `doBackOff()`,
  checks the time since the container's `FinishedAt` against the
  current back-off, and returns `ErrCrashLoopBackOff` with a
  `BackOff` `Event` while that time is shorter. Otherwise it calls
  `Next()` and the container starts.
- `Next()` and `IsInBackOffSince()` in
  `k8s.io/client-go/util/flowcontrol/backoff.go` v0.37.2 start a
  container's back-off at the initial value, double it at each later
  call, and limit it to the maximum. The kubelet's maximum jitter is
  0.
- `pkg/kubelet/kubelet.go` makes the back-off with
  `newCrashLoopBackOff()`, from `initialCrashLoopBackOff` (10 seconds)
  and `MaxCrashLoopBackOff` (300 seconds). Its `HasExpiredFunc` resets
  a container's back-off when the stop comes more than 600 seconds
  after the kubelet last started the container.
- `pkg/features/kube_features.go` has `ReduceDefaultCrashLoopBackOffDecay`
  as alpha and off by default, so the 1-second start and the
  60-second maximum of that gate do not apply. It has
  `KubeletCrashLoopBackOffMax` as beta and on, and
  `pkg/kubelet/apis/config/v1beta1/defaults.go` sets its
  `maxContainerRestartPeriod` to 300 seconds when the kubelet's
  configuration does not set it. `liken` sets neither.

The reloader's comment and the manual's guide to changing a bridge
describe the back-off.

The same review found faults in the reloader's script and in the
command of Mosquitto's container, and they are fixed:

- **A `SIGHUP` could reach a Mosquitto with no handler.** The check
  for a handler passed when `pidof` found no process, and the signal
  went to the processes of a second `pidof`. When the kubelet started
  Mosquitto between the two, the `SIGHUP` ended it. In
  `eclipse-mosquitto:2.1.4-alpine`, with Mosquitto started between
  the two calls of `pidof`, the `SIGHUP` ended Mosquitto in each of 3
  runs. The reloader now waits until a process runs and each one
  catches `SIGHUP`, and signals the processes that it checked. With
  that change, Mosquitto kept running in each of 3 runs.
- **The reloader counted the connections of one read of
  `bridges.conf` and copied a second read.** A write of the kubelet
  between the two reads gave Mosquitto a version that the reloader
  did not count. A run that swapped `..data` between the reads sent a
  `SIGHUP` that ended two bridges. The reloader now copies the file
  first and counts the connections of the copy, and the same run
  stopped Mosquitto in place of the `SIGHUP`.
- **Mosquitto's container stopped when the `Secret` had no
  `bridges.conf`.** A broker's pod can start with a `Secret` that an
  earlier release wrote, which has a key for each `Bridge` and no
  `bridges.conf`. The command of Mosquitto's container stopped with
  `cp: can't stat '/mosquitto/bridges/bridges.conf'`, and the kubelet
  would start it again until the operator wrote the new `Secret`.
  Mosquitto's container now starts Mosquitto with an empty copy and no
  bridge. When the kubelet writes the operator's new `Secret`, the
  reloader loads it on the rename of `..data`.

The drill above ran again with the fixed scripts, as the kubelet
expands them, from a `Secret` with the key `b1.conf` and no
`bridges.conf`. Mosquitto started with no bridge. The write of
`bridges.conf` with three bridges got one `SIGHUP`, and each bridge
connected and copied its topic. Each step of the table above then gave
the same result as before, and Mosquitto's log had no error and no
failed read, with 6 reloads and 3 starts.
