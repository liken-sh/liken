# 105, A k3s restart ends when the new k3s is ready, and init waits on events

Milestone 105. Proposed and built on 2026-12-11. The drills under
"Drills" ran on the `lab` fleet on 2026-12-11, and "As built" gives
their results.

A k3s restart turn ends before the restarted k3s serves, so
`cluster-operator` gives the next machine its turn while the last one
is still down. This milestone makes `init` write the facts of a
restart only after k3s reports that it is ready. It also fixes these
faults:

- the other faults in how `init` stops k3s, acts on intents, and
  waits for state;
- the fault that lets `cluster-operator` grant a machine its turn
  again past the leader limit;
- a race in which `machine-operator` reboots on a turn that
  `cluster-operator` has already ended.

The commit that builds this milestone deletes these open problems
with `git rm`, and their evidence and tests are in this plan:

- A restart intent that init cannot delete restarts k3s again
  (`open-problems/a-restart-intent-that-init-cannot-delete-restarts-k3s-again.md`)
- Two waits have no bound after SIGKILL
  (`open-problems/two-waits-have-no-bound-after-sigkill.md`)
- The proving watchdog blocks its own shutdown
  (`open-problems/the-proving-watchdog-blocks-its-own-shutdown.md`)
- init reads state again on timers
  (`open-problems/init-reads-state-again-on-timers.md`)
- Two tests of init wait on the real clock
  (`open-problems/two-tests-of-init-wait-on-the-real-clock.md`)
- A turn granted again skips the budget and the leader limit
  (`open-problems/a-turn-granted-again-skips-the-budget-and-the-leader-limit.md`)

## The turn ends before k3s serves

`restartState.apply` (`init/restart.go:135-158`) writes the facts of
the restart while the old k3s still runs: the features, the
registries, the runtime, `boot/credentials`, `boot/restarts`, and
`boot/clusterManifest`, after it publishes the cluster document to
`/run/liken/cluster.yaml`. Only after `apply` returns does
`superviseK3s` stop k3s and start it again
(`init/supervisor.go:270-281`, `391-401`). So `machine-operator` can
read facts that match the staged documents while k3s is down. It
finds `boot/credentials` equal to the staged hash
(`machine-operator/registries.go:169-172`), sets
`CredentialsConverged` to `True`, and deletes its restart
`Disruption` (`machine-operator/requests.go:254-256`).
`cluster-operator` then revokes the turn
(`cluster-operator/rollout.go:229-236`). The machine's heartbeat
`Lease` stays fresh through a restart, because its stale-after time is
40 seconds, so nothing reads the machine as `Lost`. A reboot turn has
no such gap, because it ends only after the operator's pod runs again
on the new boot.

On a 10-machine cluster on 2026-12-11, two changes of the registry
credentials each restarted k3s on all 10 machines, 3 leaders
included, within 46 seconds. On 2 followers, k3s started while the
leader at the `Cluster`'s endpoint was down. k3s's embedded registry
checks its join token against the endpoint once, at start. The check
failed, and the registry never checked again (k3s-io/k3s#15029).
The registry then started its image state tracker again once a
second. Each start left one containerd event subscription open,
because of a fault in the embedded registry's sync loop. containerd
compiles its event filters again for each subscriber and each event,
so after some hours a burst of pod changes stopped containerd. Both
nodes went `NotReady` and had to be power-cycled. The `lab` fleet
reproduced it. Those upstream faults are not fixed here. This
milestone stops the turn from ending early, which is the part that
`liken` controls.

The same order breaks the trial of a restart. Milestone 103 found
that `machine-operator` promotes a restart's cluster document before
k3s has run under it, so the `attempted` marker protects nothing
([Promotion before the restart](103-the-next-boot-runs-the-cluster-document-that-the-machine-runs.md#promotion-before-the-restart)).

## The design

### k3s tells init when it is ready

k3s sends `READY=1` over the socket that `NOTIFY_SOCKET` names, the
service readiness protocol of systemd. A server sends it when its
etcd member and its API server are ready
(`pkg/cli/server/server.go:671-685` at `v1.37.3+k3s1`). An agent
sends it after it has started the kubelet and its network, when the
API server is ready (`pkg/agent/run.go:148-173`).

`init` opens a Unix datagram socket with `SO_PASSCRED`, and
`startK3s` sets `NOTIFY_SOCKET` in the environment of every k3s it
starts. Today `startK3s` leaves the environment unset when no memory
setting applies (`init/supervisor.go:372`), so it will always build
the environment. `init` accepts `READY=1` only from the pid of the
k3s it started last. A message from an earlier k3s, or from any
process that k3s starts before it clears `NOTIFY_SOCKET`
(`pkg/cli/server/server.go:542`), does not count. The message is an
event, so `init` needs no probe and no timer to find out that k3s is
ready.

k3s sends `READY=1` at once, before it is ready, when its
configuration sets `log`. k3s then starts itself again as a child to
write the log file, and the parent sends `READY=1` for the child
(`pkg/cli/cmds/log_linux.go:60-77`). `liken` sets no `log` key. A
comment in `image/etc/rancher/k3s/config.yaml` and `agent.yaml` will
say why, and a test will check that the shipped files and the drop-in
that `init` renders have no `log` key.

`READY=1` shows that k3s serves. It does not show that each part of
k3s works: the embedded registry's failure above happens after
`READY=1`.

### A restart writes its facts when the new k3s is ready

`apply` still renders the configuration while the old k3s runs, and
still writes the `attempted` marker for the cluster document. It no
longer writes facts, publishes the cluster document, or promotes the
staged credentials. Today `writeRegistriesConfig` promotes them as it
renders (`init/registries.go:196-201`). The supervisor keeps the
pending restart until the new k3s sends `READY=1`. Then it promotes
the staged credentials and writes the facts in the order that
milestone 103 set: the cluster document to `/run/liken/cluster.yaml`
first, and `boot/clusterManifest` last. `boot/restarts` counts the
restarts whose k3s became ready.

Until then the facts describe the previous run, and the staged
credentials stay staged. `machine-operator` sees drift, keeps
`CredentialsConverged` or `ClusterConverged` `False` with
`RestartRequested`, and keeps its `Disruption`. The phase is
`Updating`. `cluster-operator` does not count `Updating` as
available, so it keeps the machine out of service and does not end
the turn. No operator code changes for this.

- **A duplicate restart intent.** `machine-operator` writes a restart
  intent on each pass while its turn is granted and drift remains
  (`machine-operator/converge.go:221-224`, `staging.go:66-76`), so
  intents arrive throughout the wait. Each one must restart nothing.
  `stagedClusterDocument` already skips a document whose hash is in
  `attempted`. `stagedCredentials` (`init/restart.go:206`) compares
  nothing today. It will skip staged credentials whose hash is the
  hash of the credentials that `init` runs or is waiting to run. With
  the promotion moved to `READY=1`, the staged copy also stays in
  place, so the operator's pass finds its own bytes staged and stages
  nothing again (`machine-operator/registries.go:187`).
- **A newer staged document arrives during the wait.** `apply`
  applies it and restarts k3s again at once. The pending restart is
  replaced with the newer one.
- **A person reverts the change during the wait.** The desired
  document is then the one that the facts name, so the operator's
  condition turns `True`, and it deletes its `Disruption`. The turn
  does not end. `K3sRestartSettled` stays `False` with `WaitingForK3s`
  until `READY=1`, so the machine has the phase `Updating`, and
  `cluster-operator` reclaims a grant only from an available machine.
  The new k3s still starts under the reverted change. When it is
  ready, the facts show drift, and the operator requests a turn to
  apply the revert.
- **k3s exits before it is ready.** The supervisor starts k3s again
  with its usual backoff. The pending restart stays pending, and the
  first k3s that sends `READY=1` completes it, because it runs the
  same configuration.
- **A restart whose change does not affect readiness**, such as a
  feature toggle, still ends on `READY=1` from the new process,
  because every new k3s process sends one.
- **init itself restarts during the wait.** `superviseK3s` runs on
  `init`'s main goroutine in PID 1, so `init` cannot restart without
  the machine rebooting. The next boot writes every fact again and
  applies the staged credentials, as any boot does. A restart of the
  intent watch component scans the directory again, and the duplicate
  rule above applies.
- **The first boot.** The supervisor uses the same socket. `READY=1`
  starts the console tables below and writes no restart facts.

### A k3s that never becomes ready

`init` writes no facts and does not roll back. The turn stays granted
and the machine stays `Updating`, so after `rolloutStallAfter` (10
minutes) `cluster-operator` sets `Progressing` to `False` with
`RolloutStalled` and grants no other turn
(`cluster-operator/rollout.go:239`). A person decides, as for a
reboot that does not come back.

When the person reboots the machine, the boot path runs
`chooseCluster` (`init/cluster.go:64`). The staged cluster document
is in `attempted` and was never promoted, so the boot rejects it and
runs the proven copy, which is the document from before the restart.
That is the one-trial rule that milestone 20 describes, and that
milestone 103 found the restart path had lost. Credentials have no
trial rule, so the boot applies the staged credentials.

### Each restart intent is acted on once

`scanIntents` (`init/reboot.go:100`) sends a restart intent even when
it cannot delete the file, so each later scan restarts k3s again.
`init` will record the `RequestedAt` of the last restart intent that
it acted on, and will not act again on an intent with the same
`RequestedAt`. The record is in memory, because the intent directory
is on tmpfs and a reboot clears both. A delete that fails is reported
in the machine's status, as below.

### Every wait for a process to exit has a deadline

`stopK3s` (`init/supervisor.go:391`) waits with no bound after
SIGKILL (`init/supervisor.go:400`), and so does `stopSupplicant`
(`init/wireless.go:470`, `478`), which `endSupplicant`
(`init/wireless.go:288`) calls at bring-up. A process in
uninterruptible sleep, such as on hung storage, does not end on
SIGKILL, so a requested reboot never reaches the reboot syscall.
Each wait after SIGKILL will have a deadline: 30 seconds for k3s,
and 5 seconds for a supplicant.

- **On the reboot path**, a missed deadline is printed, and the
  reboot continues to `killEverything` and the reboot syscall.
- **On the restart path**, a missed deadline reports `K3sDidNotStop`
  in the machine's status, and `init` goes on waiting for the old k3s
  to exit, with no deadline. It starts the new k3s only after the old
  one has exited, and never while the old one runs. A storage hang
  often clears in a minute or two. In this state `init` ignores
  restart intents, and it still carries out a reboot intent. The
  restart is not ready, so the turn stalls after `rolloutStallAfter`
  as above, and a person can reboot the machine.

### The proving watchdog reboots through the supervisor

`provingWatch` calls `rebootMachine` from inside a machine-plane
component (`init/proving.go:255`). `rebootMachine` shuts the plane
down and waits for that same component, so every watchdog reboot
waits the full ten-second timeout, and the supervisor starts k3s
again during it. The watch will send its reboot intent on the channel
that carries the operator's reboot intents, and return. The send also
waits on the component's context, so a full channel cannot block the
plane's shutdown. The supervisor stops k3s with the bounded `stopK3s`
and reboots. The `wedge-k3s` fault path in `init/main.go:502-505`
waits with `select {}` and reads no channel. It will wait for a reboot
intent and reboot, so the fault drill still reboots.

### Waits use events, and a timer only as a deadline

Each wait below opens its subscription first, reads the state once,
and then reads it again on each event. Its timer stays only as the
deadline it already has.

- **`provingWatch`** (`init/proving.go:246`) reads the release store
  every 5 seconds (`init/proving.go:258`). It will read the store on
  each event of an inotify watch of the store's directory. The watch
  uses `machine.WatchDirMask` with `IN_DELETE` and `IN_MOVED_FROM`
  added to the mask of `WatchDir` (`machine/inotify.go:57`), because
  a withdrawn trial is removed with `os.Remove`
  (`ManifestStore.WithdrawStaged`, `machine/staging.go:265`), which
  raises neither `IN_MOVED_TO` nor `IN_CLOSE_WRITE`. Without them the
  watch would miss a withdrawal and reboot at `provingTimeout`,
  outside any turn. `provingTimeout` stays as its deadline.
- **The console tables.** `reportWhenReady` and `reportPods` run
  `k3s kubectl get` every 3 and 5 seconds (`init/supervisor.go:429`,
  `444`). On a leader they will start when k3s sends `READY=1`, and
  run `k3s kubectl get --watch --output-watch-events` for the nodes
  and then the pods, each for at most 5 minutes as now. A watch
  prints one line for each object that changes, so the report stores
  the last state of each object, and decides from those states when
  every pod is `Running` or `Completed`. kubectl can write a long
  first list in more than one write, so when the states look done,
  the report confirms them with a one-shot `k3s kubectl get`, whose
  output ends when kubectl exits. k3s can send `READY=1`
  before it has written the admin kubeconfig, so the first call is
  tried again until the same deadline. The console is the only place
  that shows a boot before the operator's pod runs, so the tables
  stay.
- **The device waits** read sysfs on a timer: `awaitStorageDevices`
  (`init/storage.go:388`, every 500 ms), `waitForPartitions`
  (`init/claim.go:256`, every 100 ms), `awaitInstallStick`
  (`init/reportdisks.go:87`, every 200 ms), `awaitDeclaredDisk`
  (`init/resolve.go:45`), and `awaitSlotDevice`
  (`init/rootimage.go:131`). Each will read again on a block-device
  uevent from `hardware.ListenForUeventsMatching`. The comments that
  give a reason to poll are deleted with the polls.
- **`waitForWPASocket`** (`init/wpactrl.go:217`) looks for the
  supplicant's control socket every 50 ms. It will read again on an
  inotify event for the socket's directory.
- **The hardware report** raises each link and then sleeps 3 seconds
  for the links to get carrier (`init/report.go:302`). It will
  subscribe to netlink link updates before it raises the links, and
  stop waiting when every raised link has carrier or 3 seconds pass.
  A port with no cable never gets carrier, so the deadline stays.
- **`killEverything`** (`init/reboot.go:173`) waits 5 seconds after
  SIGTERM, because its comment says that `init` does not track which
  processes are left. Every process on the machine descends from PID
  1, and an orphan is adopted by `init` or by a subreaper below it, so
  when `wait4` finds no child of `init`, no other process is left. The
  reaper will report that, and `killEverything` will send SIGKILL when
  no process is left or 5 seconds pass.

### A machine granted its turn again waits like a first grant

Drill 1 below expects that two leaders are never out of service at
once. A machine's entry can stay in `status.rebootTurns` after
`cluster-operator` reclaims its grant, while one of the entry's
requests is still open. When that machine requests a turn again,
`decideRollout` grants it the turn again in the same entry
(`regranting`, `cluster-operator/rollout.go:242-257`, `309-323`).
Today it does so with no check of `leaderBusy` or of
`budgetUse.refusal`, so a leader can be granted again while another
leader is `Lost`, and a worker can be granted again over a full
budget. A machine that is granted again will wait for the leader
limit and the budget, as a first grant does. Its own entry will not
count against it. When the leader limit or a budget makes the
machine wait, `cluster-operator` removes its entry from
`status.rebootTurns`. The machine then stops counting against the
budgets. The removal is safe. The machine is
available, so no turn is under way. Its `Machine` has moved past the
entry's `resourceVersion`, so a late grant from the entry gets
`409 Conflict`. The machine then waits as a first request does. Its
`Disruption`'s `Granted` condition is `False` with the reason
`AwaitingTurn` and the same message as a first grant that waits, and
a later pass grants it a turn in a new entry. During a stall, or
while `cluster-operator` has not yet seen a renewal of the machine's
heartbeat Lease, the machine keeps its entry.

A `machine-operator` of the previous release drains and reboots a
machine that has an entry whether or not it has a grant
(`machine-operator/turn.go:27`). The removal stops it only when a
limit refuses the machine, the rollout is not stalled, and
`cluster-operator` has seen a renewal of the machine's heartbeat
Lease. In every other case, a machine on the previous release keeps
that behavior until it boots the new release.

### A turn needs the entry and the grant

`machine-operator` reads its turn once, at the start of a pass, in
`holdsTurn` (`machine-operator/reconcile.go:209`), and writes its
reboot or restart intent later in the same pass. Nothing reads the
turn again in between. When `cluster-operator` ends the turn in
between, the intent is still written. A test that reads the turn,
removes the entry as `cluster-operator` does, and then runs the
credentials steps of a pass failed with "the restart intent is
&{Reason:applying the staged registry credentials ...} after
cluster-operator removed the entry, want none". `holdsTurn` also
returns true for an entry with no grant. Such an entry remains after
a turn, from the pass that removes the grant until a later pass
removes the entry. It also remains while a machine waits for its turn
again. So a pass that stages a new change in that time reboots on
it.

`machine-operator` will act only while its machine has both the entry
and the `RebootApproved` grant. Before it cordons the node or writes
its first reboot or restart intent in a pass, it will write the
`Machine`'s status from the `resourceVersion` of the `Machine` that it
read the grant from. That write sets the condition of the intent, so
the phase is `Updating`. It drains and writes the intent only when
that write succeeds.
`cluster-operator` removes a grant only from an available machine, in
a write from the version that it read. So when the two writes start
from the same version, the API server accepts one of them. When it
accepts `machine-operator`'s write, `cluster-operator` reads an
`Updating` machine and keeps the grant, and a reclaim decided from the
older read gets `409 Conflict`. When it accepts `cluster-operator`'s
write, `machine-operator`'s write gets `409 Conflict`, and the pass
writes no intent and reports `AwaitingTurn`. A grant is removed before its
entry, so an entry is never removed while the grant is on the
`Machine`.

After the write, `cluster-operator` has to read the machine as
unavailable, and `available` counts a `Blocked` machine as available
(`cluster-operator/rollout.go:142-148`). `phasePrecedence` put
`Blocked` before `Updating` (`machine-operator/phase.go:21-29`), so
the write gave a machine with a rejected spec the phase `Blocked`,
and a reclaim from a later read was accepted. A test of that write
failed with "Machine node-1 is Blocked after the write, want
Updating". `Updating` will come before `Blocked`. A machine with an
outstanding reboot or restart then has the phase `Updating` whatever
else is wrong, and has the phase `Blocked` again after the reboot or
restart.

The write has to come before the drain too, because `disruptions.gate`
cordons the node and evicts pods. With the write after the gate, a
test of the gate with a refused write failed with a cordon patch and
"evictions [/api/v1/namespaces/default/pods/web/eviction]". The gate
will send the write before it drains, and the demotion's cleanup
will send it before its intent and its delete of the `Node`.

When the `Machine` that the pass read already has the phase
`Updating`, the pass will send no write. `cluster-operator` removes a
grant only from a machine that it read as available, and only
`machine-operator` writes a phase that is available. The pass's read
is never older than its own last write, so no later version can have
lost the grant. A drain or a k3s restart that lasts several passes
then needs only one status write in each pass. The write's condition
will record the spec's generation, as the pass's final write does, so
the two writes do not change the condition back and forth.

When the `Machine` has the grant, `holdsTurn` will read the `Cluster`
from the API server and not from the watch's copy. The `Cluster`
watch starts a pass only on an edit of the spec, so its copy can lack
a new entry, and the machine then waited for the next backstop
resync. A test failed with
"holdsTurn = false while the watch's copy of the Cluster lacks the
new entry, want true from the API server".

A grant with no entry comes from a release from before
`status.rebootTurns`, which `2026.10.10-002` was the first to write.
The API accepts a rollback as far as `2026.09.28-001`, and the catalog
keeps each release that a person commits, so a fleet can still run
such a release. `decideRollout` added an entry for each grant with
none, at the `Machine`'s current version, with no check of the
budgets or the leader limit, so a late grant from such a
`cluster-operator` became a turn. Tests failed with "turns = ["node-3" "node-4"], want ["node-4"]"
for a full budget and "turns = ["node-1" "node-2"], want ["node-2"]"
for a second leader. A grant with no entry will give no turn.
`cluster-operator` will count it against the budgets and the leader
limit, reclaim it when the machine is available and requests no
turn, and add its entry only when the machine requests a turn and the
limits allow one, as for a first grant. Deleting the code with no
replacement would leave a machine that requests a turn with a grant
that no operator acts on or removes.

Plan 88 made the entry the only signal that `machine-operator` read,
and `turn.go` gave the reason: a grant from a `cluster-operator` that
paused could be written after the turn ended, and an entry cannot. That
reason does not hold for grants that `cluster-operator` writes since
plan 88. `carryOutRollout` writes a grant only when the stored entry
names the `Machine`'s current `resourceVersion`, and the write sends
that version (`cluster-operator/rollout.go`). `cluster-operator`
removes an entry only when the `Machine` is gone or is at another
version. So a late grant is either written while its entry still
exists, or gets `409 Conflict`. What the entry does protect is the
budget across two `cluster-operator` replicas. Each one adds its
entry in a write that sends the `Cluster`'s `resourceVersion`, and the second
one gets `409 Conflict` and writes no grant. Plan 88 describes that
`409` on the `Cluster`'s status write, and in its drills a leader
stopped by `SIGSTOP` and resumed exceeded no budget. Requiring the
grant too keeps that protection, because `machine-operator` still
reads the entry from the API server.

`machine-operator` from the previous release acts on the entry with
no grant, and the race remains for it until its machine runs the new
release. A new `machine-operator` beside a `cluster-operator` of the
previous release works, because that release writes the grant for
every turn and removes it in a write from the version that it read.

### What a person sees

`init` reports the state of the last restart in the facts, and
`machine-operator` sets a `K3sRestartSettled` condition from it:

- `True`, `NoRestart`: this boot has not restarted k3s.
- `True`, `Ready`: the last restart's k3s sent `READY=1`.
- `False`, `WaitingForK3s`: k3s was restarted and has not sent
  `READY=1`. The phase is `Updating`.
- `False`, `K3sDidNotStop`: the old k3s did not exit by the deadline
  after SIGKILL, and `init` waits for it. The message names the pid.
  The phase is `Updating`. A machine with this reason also reads
  `RestartRequested`, so `Updating` is the phase it gets either way
  (`machine-operator/phase.go:21-29`).
- `False`, `IntentNotDeleted`: `init` could not delete a restart
  intent file. The message gives the error. The condition gives no
  phase, as `Joining` gives none, because the restart itself is not
  affected. A phase that is not available would count the machine
  against the budget and keep a granted turn from being revoked
  (`cluster-operator/rollout.go:142-147`). The next delete that
  succeeds clears it, and so does the next boot.

While a restart waits, `WaitingForK3s` and `K3sDidNotStop` take
precedence over `IntentNotDeleted`, and the message names both
faults. `conditionPhase` gets a case for each reason. The `Recorder`
posts an `Event` for each transition. The commit that builds this
updates the manual: the restart turn in
`docs/content/docs/concepts/how-liken-works.md`, a section in
`docs/content/docs/guides/troubleshoot.md` for a restart that does
not finish, and the condition's description in
`machine/manifests/machines-crd.yaml`, with its schema revision
raised.

## Alternatives set aside

- **`machine-operator` keeps its `Disruption` until the `Node`'s
  `Ready` heartbeat is dated after the restart.** It changes less
  code, but it leaves milestone 103's early promotion in place, and
  it reads the kubelet's heartbeat, which is an indirect sign that k3s
  is ready. Also, `withoutHeartbeats`
  (`machine-operator/watches.go:187-199`) drops a `Node` change that
  moves only a heartbeat, so no pass would wake for it.
- **Probe k3s on a timer**: `/readyz` through the admin kubeconfig on
  a leader, and the kubelet's `/healthz` on `127.0.0.1:10248` on a
  follower. k3s already sends `READY=1`, and the root `AGENTS.md`
  calls a timer that reads state again a defect when the source has
  an event. `/readyz` needs the admin kubeconfig, because k3s turns
  anonymous requests off (`pkg/daemons/control/server.go:221`), and a
  follower has none (`init/main.go:494-498`). A follower's kubelet can
  be healthy before the agent reaches an API server.
- **An `attempted` marker for the credentials**, in place of the hash
  check in `stagedCredentials`. It would add a trial rule that the
  credentials do not have, and the next boot would reject credentials
  that only failed to restart k3s for another reason.
- **Keep the early facts and add a separate fact for k3s's
  readiness.** The operators would need a rule that joins the two
  facts, and the cluster document would still be promoted before k3s
  ran under it.
- **`init` rolls back on its own when k3s does not become ready.** A
  person decides, as for a stalled reboot. A rollback during a
  rollout would also change the machine while the turn still counts
  it as out of service.
- **Start the new k3s, or reboot, when `stopK3s` misses its deadline
  on the restart path.** A second k3s beside the first would share
  its data directory and ports. A reboot has to stop the same stuck
  process, and a machine that reboots by itself hides the fault.

## Tests

The tests run on the Go toolchain alone. The supervisor tests run in
a `synctest` bubble. A real child process or a real socket stops the
bubble's clock, so the supervisor takes fakes for starting k3s, for
sending it a signal, for its death, and for the readiness messages.
The test makes the fake k3s exit, hang, or send `READY=1`.

These tests check the current order, and they change:

- `TestRestartAppliesAStagedFeatureToggle` (`init/restart_test.go:111`)
  and `TestRestartAppliesStagedCredentialsAlone`
  (`init/restart_test.go:155`) read `boot/clusterManifest`,
  `boot/credentials`, `boot/restarts`, and the features right after
  `apply`. They will read them after the fake k3s sends `READY=1`.
- `provingwatch_test.go` and the `pollAndReport` tests
  (`init/supervisor_test.go:216-313`) change with the waits they test.

`TestCredentialsConvergedWhenTheBootRendersThem`
(`machine-operator/registries_test.go:200`) does not change. It
tests the decision for facts that name the staged hash, and that
decision stays correct once the facts arrive at the right time.

The failing tests to write first:

1. After a restart intent for staged credentials and a staged
   feature toggle, before the fake k3s sends `READY=1`, the facts
   still name the previous documents, `/run/liken/cluster.yaml` has
   the previous bytes, and the credentials are still staged. After
   `READY=1`, the credentials are promoted, the facts name the staged
   documents, and `boot/clusterManifest` is written last.
2. During the wait, a second restart intent restarts nothing, and a
   `machine-operator` pass over the facts and the store of that moment
   stages nothing. The pass still writes a restart intent, because its
   turn is granted and drift remains, and the first half of this test
   covers that intent.
3. A fake k3s that never sends `READY=1` leaves the facts on the
   previous run after an hour of the bubble's clock. The staged
   cluster document stays staged and in `attempted`, and the restart
   fact reads `WaitingForK3s`.
4. `READY=1` from a pid other than the current k3s does not end the
   wait.
5. Two scans of one restart intent that cannot be deleted send one
   restart, and report `IntentNotDeleted`. Today this fails with "two
   scans of one restart intent that cannot be deleted sent 2
   restarts, want at most 1".
6. `stopK3s` and `stopSupplicant` return an hour after SIGKILL for a
   process whose death the reaper never reports. Today they fail
   with "stopK3s still waits an hour after SIGKILL for a death that
   the reaper never reports, want it to return", and the same for
   `stopSupplicant`. On the restart path, the supervisor reports
   `K3sDidNotStop`, starts no k3s while the old one has not exited,
   ignores a restart intent, and starts k3s when the old one exits.
7. A component that calls the plane's `shutdown` from inside itself
   does not make the shutdown wait. Today this fails with "the
   shutdown waited 10s for the component that called it, want no
   wait". The watchdog sends a reboot intent after `provingTimeout`
   and returns, and returns on cancellation when the channel is full.
8. The proving watch stops when the trial is withdrawn by a delete,
   and when it is promoted, with no reboot.
9. `decideRollout` grants no turn again to leader `node-1` while
   leader `node-2` is `Lost`, or to worker `node-4` while worker
   `node-3` is `Lost` with a budget of one. The machine that waits has
   no entry after the pass, and its `Granted` condition gives the
   wait. When the other machine is back, a later pass grants it a
   turn in a new entry. Today this fails with
   "grants = [node-1] while node-2 is Lost, want none" and
   "grants = [node-4] while node-3 is Lost, want none". The entry that
   a limit removed stops counting against the budget, so another
   machine can take its place. A grant with no entry gets an entry
   only within the budgets and the leader limit, and is reclaimed when
   its machine requests nothing.
10. `holdsTurn` returns false for an entry with no grant. Today
    this fails with "holdsTurn = true, want false". It returns false
    for a grant with no entry, as it does today. With the grant, it
    finds an entry that the watch's copy of the `Cluster` lacks.
11. A turn ended after `holdsTurn` read it writes no intent, and the
    pass reports `AwaitingTurn`. Today this fails with "the restart
    intent is &{Reason:applying the staged registry credentials
    ...} after cluster-operator ended the turn, want none". After a
    pass's write succeeds, a reclaim from the older version gets
    `409 Conflict` and the `Machine` reads `Updating` with its grant.
    Today this fails with "cluster-operator's write from the version
    before the claim returned <nil>, want 409 Conflict". The write
    reads `Updating` on a `Blocked` machine, records the generation,
    and is not sent when the `Machine` already reads `Updating`. A
    gate with a refused write does not drain, and a demotion with one
    writes no intent and keeps the `Node`. A whole pass whose turn
    ends after its read of the `Cluster`, with a reboot request and a
    demotion, sends no cordon, eviction, or `Node` delete, and writes
    no intent.
12. Each device wait, `waitForWPASocket`, and the carrier wait read
    again on an event and return at their deadline with none, with a
    fake event channel. `killEverything` sends SIGKILL as soon as the
    reaper reports no process left.

The operators need no change for the turn to stay open, so these
tests pass today and guard the contract:
`TestCredentialsDriftRequestsARestart`
(`machine-operator/registries_test.go:210`) for facts that name the
previous hash with a granted turn, and
`TestRolloutStallsOnAMachineThatNeverReturns`
(`cluster-operator/rollout_test.go:263`) for an `Updating` machine
past `rolloutStallAfter`. A new `machine-operator` test through
`kubernetes/apiservertest` will check that a pass with those facts
keeps its `Disruption`. `conditionPhase` gets cases for the new
reasons.

The waits on the real clock in `init/proving_test.go:218` and
`init/supplicant_test.go:218`, `270`, and `284`, and the real restart
delays of the tests that run the supplicant loop with `supervised`,
move into `synctest` bubbles.

## Drills

The drills run on the `lab` fleet in `liken/dev-cluster/`: leaders
`node-1`, `node-2`, and `node-3`, followers `node-4` and `node-5`,
with `spec.registries.embedded: true`, registry credentials declared,
and the `default` `MachineDisruptionBudget` at `maxUnavailable: 5`.

1. **The order of the turns.** Change the registry credentials
   `Secret`. Every machine requests a restart. The queue sorts by the
   age of the request, followers before leaders on a tie, and the
   leader limit allows one leader at a time. `cluster-operator` runs
   a pass on each change to a `Machine` and on each new request, so
   the first turns go to the machines in the order that their
   requests and `Machine` statuses arrive, within the budget and the
   leader limit. Each other leader gets its turn only after the
   previous leader's turn ends. At most three k3s are down at once,
   and never two leaders. For each machine, the drill compares the
   time that its turn left `status.rebootTurns` with the time that its
   k3s log shows `k3s is up and running` or
   `k3s agent is up and running`, and expects every turn to end after
   its k3s was ready. etcd keeps two of three members through each
   leader's turn. `boot/restarts` on each machine goes up by one, so
   no machine restarted k3s in a loop.
2. **One machine at a time.** The same change at `maxUnavailable: 1`
   is expected to restart one machine at a time, with each restart
   starting after the previous k3s was ready.
3. **A k3s that never becomes ready.** A lab build with a new fault,
   `FAULT=restart-never-ready` (`init/fault.go`), ignores `READY=1`
   after a restart. A feature toggle on one follower is expected to
   leave `K3sRestartSettled` `False` with `WaitingForK3s`, and the
   `Cluster`'s `Progressing` `False` with `RolloutStalled` after 10
   minutes. A reset of the guest is expected to boot the proven
   cluster document, with `status.boot.clusterRejection` naming the
   staged one.

Drill 1 does not prove that a follower never starts while the leader
at the endpoint is down, because the budget at 5 allows a follower's
restart during a leader's turn. A cluster that needs that guarantee
sets `maxUnavailable: 1` until k3s-io/k3s#15029 is fixed.

## As built

The drills ran on the `lab` fleet on 2026-12-11. The times below are
UTC, from the console logs of the machines and from a watch of the
`Cluster` and the `Disruption`s.

Drill 1 ran twice at `maxUnavailable: 5`: round A created the
registry credentials `Secret`, and round B changed it. The first
turns followed the order in which the `Machine` statuses arrived.
Round A granted `node-2` and `node-4` first, and then `node-5`.
Round B granted `node-3` first, and then `node-4` and `node-5`. Each
turn left `status.rebootTurns` between 0.5 and 1.4 seconds after
`init` on that machine printed that k3s was ready. Between one
leader's `READY=1` and the next leader's stop of k3s, 0.7 to 1.7
seconds passed. At most three k3s were down at once, and never two
leaders. No console showed `failed to validate join token` or
`image state tracker exited`.

Drill 2 ran at `maxUnavailable: 1`. The machines restarted one at a
time, in the order `node-3`, `node-4`, `node-5`, `node-1`, `node-2`,
from 22:51:14 to 22:51:56. Each k3s stopped after the k3s of the
previous machine sent `READY=1`.

Drill 3 ran on the lab release `2026.12.11-903`, built with
`FAULT=restart-never-ready`. The change was a cluster feature in the
`Cluster`, so every machine requested a restart, and not only one
follower. `node-4` and `node-5` got their turns at 22:56:28, and
`node-1` at 22:56:29. `node-2` and `node-3` waited with
`AwaitingTurn` for the leader limit. `node-1`, `node-4`, and `node-5`
stayed at `K3sRestartSettled` `False` with `WaitingForK3s`. At
23:06:35, 10 minutes and 6 seconds after the first turn, the
`Cluster`'s `Progressing` became `False` with `RolloutStalled`. The
change was reverted at 23:09:55. Every `Disruption` was deleted, and
`node-1` and `node-5` kept their turns until they were reset. A reset
of each stuck machine booted the proven cluster document, and its
`status.boot.clusterRejection` named the staged one. `Progressing`
became `True` with `RolloutComplete` at 23:13:20.
