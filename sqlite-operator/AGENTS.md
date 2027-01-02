# Working on sqlite-operator

`sqlite-operator` is a Go Kubernetes operator with a CSI driver.
`README.md` says what it is for and describes its kinds.

## How it runs

One program has a subcommand for each process, and one image contains
it.

- `operator` is an unprivileged `Deployment` with leader election. It
  checks the schema of each `Database`, creates the keepers, which are
  the pods that keep the durable copies, and signs the certificates of
  the agents.
- `agent` and `plugin` are two containers of one `DaemonSet`. The
  agent owns the copies of its node, and exchanges rows with the
  agents of the other nodes over mutual TLS. The plugin is the CSI
  driver `sqlite.liken.sh`. It is privileged and has no network
  listener. It asks the agent for a copy over a Unix socket, and
  bind-mounts the copy's directory into the pod.
- `keeper` holds a mount and does nothing else.
- `read` answers the `kubectl` plugin, which starts it with `pods/exec` in
  a keeper's pod or in the agent's.

A pod writes to the SQLite file, and triggers in the file record each
changed row in the pod's own transaction. The agent notices the commit
with inotify, reads the changed rows, and sends them to every other
agent.

## Design

The replication logic in `replica/` has no goroutine, clock, socket,
or file. It receives an event and returns the messages to send, so the
simulator can repeat any history from its seed. Keep it that way: a
decision about what two copies hold belongs in `replica/`, where the
simulator checks it, and not in the agent.

The copies compare their contents with each other. The design does not
trust a record of which changes a peer received, because a wrong
record hides a missing row forever. A version of a row never changes
after it is written, and a merge takes one version or the other.

Only the plugin needs privileges, so it does as little as possible. It
also holds each mounted database open, so that the write-ahead log
stays while the agent restarts.

The encoding of a row is the input of its checksum and the format on
the wire. A change to it needs a new version of the protocol.

## Finding things

- `replica/simulate/` is the simulator, and `replica/simulate/search/`
  is the program that searches for a history that breaks a rule. The
  bugs in `planted_test.go` are changes to the real code that the
  simulator has to find. The test builds one program with all of them,
  through `go build -overlay`, so the code has no branch for a bug.
- `store/` implements the interface `Store` of `replica/` on SQLite.
  It uses `ncruces/go-sqlite3`. The tests of the agent and the plugin,
  and the programs of `lab/`, also open the files with
  `modernc.org/sqlite`, because a pod can use another library than the
  agent does.
  In the image, only `reads/pod/backup.go` uses that library, because
  `ncruces/go-sqlite3` has no `sqlite_dbpage`. Plan 08 gives the cost. Do
  not open a connection with it in a process that runs all the time.
- `mounts/` is the protocol between the plugin and the agent, and
  `peers/` is the connections between the agents. `notify/` is the Go
  client of the socket that a program of a pod uses, and
  `notify/notifytest/` is a socket for the tests of such a program.
- `client/` is the crate for Rust programs: it opens the copy, writes and
  reads it, and asks the agent. `client/clienttest/` has a database file and
  a fake agent for their tests. Two files of it are recorded from Go, so
  that both sides speak of the same database and the same socket. After a
  change to the tables or triggers of `store/`, run
  `go test ./store/storedump -update`, and after one to the protocol, run
  `go test ./notify/notifytest -update`. The second one can need a change
  to the fake in `client/clienttest/`.
- `reads/` is the protocol between the kubectl plugin in `cli/` and the
  subcommand `read` of the image. The operator, the agent, and the plugin
  are files of the program's own package.

## The deep checks

`make test` runs what CI runs on a push: a fixed sample of each check,
small enough to end in a few minutes. The same samples run every time,
so a push finds a bug that a change made in a place that the samples
reach. All packages run with the race detector, except that a test of
`store/` that calls `oneGoroutine` runs without it. In one goroutine,
the detector finds only a race with another test, and it makes these
tests several times slower. A new test runs with it, unless it calls
`oneGoroutine`. The deep checks run many more cases, with new seeds. No
workflow runs them. Run them by hand:

- before a release
- after a change to `replica/`, to `store/`, or to the order in which
  the agent syncs a file and sends a message

`make deep` runs all of them in this order, and stops at the first
failure. The variables set the count and the first seed. Without a seed,
a check starts at the time of the run, so each run covers new cases.

| Target | What it finds that a push does not | Variables | Time of a full run |
|---|---|---|---|
| `deep-histories` | An order of edits, messages, restarts, and lost disks that makes two copies differ, or loses an edit without a record. First, it searches for each planted fault, which a push only replays from a saved history. | `HISTORIES_SECONDS`, `HISTORIES_FIRST`, `WORKERS` | at most 1 hour for the planted faults, and then `HISTORIES_SECONDS`, 1 hour by default. It prints how many histories it runs each second. The 10 million before the first release take 10,000,000 divided by that rate. |
| `deep-sqlite` | A history in which the SQLite store does something else than the store in memory, which the simulator uses. | `SQLITE_HISTORIES`, `SQLITE_FIRST` | grows with `SQLITE_HISTORIES`, 1,000 by default |
| `deep-models` | A series of SQL statements after which the triggers recorded a wrong version of a row. | `MODELS`, `MODELS_FIRST` | grows with `MODELS`, 300 by default |
| `deep-cuts` | A step of the disk at which a power cut leaves a file that does not open, or that lost a commit the store had promised. Also a lost block of the log after which a part of a commit comes back. | `CUTS_FIRST` | 10 times the test `TestPowerCuts` of a push, which tries every tenth step, and 3 times `TestAPowerCutThatLosesABlockWithoutSalts`, which tries 9 of 30 places |
| `deep-faults` | A read or a write of the disk whose failure the agent takes for damage, or after which a call did half of its work. A push lets only the first one at each place in the code fail. | none | measure it with the first run |
| `deep-bits` | A bit of a value in the tables of the agent that no repair finds when it flips, or that makes the agent report an edit as durable too early. | `BITS` | grows with `BITS`, the bits of each value. All of them, the default, take about 50 times as long as `BITS=2`. |
| `deep-pages` | The same for a bit anywhere in the pages of the file, also in an index. | `PAGE_BITS`, `PAGE_FIRST` | grows with `PAGE_BITS`, the bits for each table and index, 1,000 by default |
| `deep-salvage` | A damaged file from which the agent saves a row that never was there, or at which it never ends. It tries the damage of a push on larger tables, and then random damage. | `SALVAGE_ROWS`, `SALVAGES`, `SALVAGES_FIRST` | grows with `SALVAGE_ROWS`, 4,000 by default, and with `SALVAGES`, 1,000 by default |
| `deep-kills` | A moment at which the death of a program or of the agent leaves a wrong file. | `KILLS`, `KILLS_FIRST` | grows with `KILLS`. The default is the 10,000 before the first release. |
| `deep-repair` | A repair of a damaged file that loses an edit without a record, or never ends, after an error of the disk, the end of the agent, a power cut, or something that a program or the cluster does at that step. A push plays each error with only one of the five damaged files. | `REPAIR_PAIRS`, `REPAIR_FIRST` | grows with `REPAIR_PAIRS`, the pairs of errors for each damaged file, 40 by default |
| `deep-agent` | A durable edit that is lost, or a copy that does not catch up, while four whole agents restart, reboot, lose the network, and lose or damage their files. | `AGENT_TIME`, `AGENT_SEED` | `AGENT_TIME`, 10 minutes by default |
| `deep-race` | A data race in a test of `store/` that a push runs only without the race detector, and a test that calls `oneGoroutine` although it starts another goroutine. | none | twice as long as all tests of `store/` with the race detector. It needs up to 3 GB of memory. |

The files of these checks, except `deep-histories`, have pages of 4,096
bytes. With `SMALL_PAGES=1`, they have 1,024 bytes, and one block of the disk
has parts of several pages. After a change to code that reads the file or its
log without SQLite, run them both ways. In a test of `store/`, take the size
from `testPage` and `frameAt`, and run it with `-tags smallpages` too.

Run `deep-histories` after each change to the core in `replica/` or to the
simulator in `replica/simulate/`. Such a change can make a saved history
miss its fault, or keep the search from finding it.

Where the time grows with a count, run the target with a small count
first, for example `make deep-kills KILLS=100`, and multiply. The line
that `go test` prints at the end has the time without the build.

Each target prints its seed, except `deep-race`, `deep-faults`, and
`deep-bits` with its default, which try every case. To repeat a failure,
give the seed in the `FIRST` or `SEED` variable. The name of a failed
test of `deep-sqlite`, `deep-models`, and `deep-salvage` ends in its own
seed, so set the count to 1 with it. `deep-kills` and `deep-agent` run
real processes, and `deep-salvage` damages a file with random contents,
so a second run is not the same. Run them several times before you
decide that a failure is gone. The seed of `deep-repair` only chooses
the pairs of errors. The name of a failed case has its errors, so run
that name with `-run` and the same seed. When `deep-repair` ends with
"too many open files", another test run on the machine uses the inotify
instances that its agents need. Run it alone.

A failure of `deep-histories` also prints the shortest history that it
could make of it, step by step, and saves it to `failure.json`:

1. Run `go run ./replica/simulate/search -replay failure.json` to print
   each step again while you look for the cause.
2. Move the file to `replica/simulate/testdata/`, with a name that says
   what happens in it, such as `a-push-stops-early.json`. From then on,
   every push runs it. Run `go test ./replica/simulate`, and see it
   fail.
3. Fix the bug, and see the test pass.
4. If a small change to the real code brings the bug back, add that
   change to `planted_test.go`, with the history as its `replay`. Then
   the simulator proves on each push that it can still find it.

For a failure of the other checks, write a small test of its own that
fails, and then fix the bug.

## The lab

The deep checks run on one machine, without a kubelet, a real mount, or
a real power cut. The drills of `lab/` cover those. They boot `liken`
machines in QEMU, and drain nodes, cut the network and the power, wipe
and restore disks, renew certificates, and stop the API server while
programs write. [`lab/README.md`](lab/README.md) lists each drill, what
it needs, and how to run it. Its Makefile builds an image for the drills
that nothing publishes. Run the drills before a release, and after a
change to `deploy/`, to the plugin, or to the way that a node leaves.
They need the machine for a long time, so run them in blocks: `make down`
in `lab/` stops the machines at any time, and `make up` continues with the
same disks.
