# 97, Tests wait for events

Proposed and built on 2026-12-13. Six tests skipped because no connected
`vivid` TV was available. We reviewed the live image checks and fleet
drills separately and did not run them.

## The problem

A sleep before an assertion makes a fast run wait and gives a slow
run a chance to fail. A loop that sleeps between checks makes it
hard to tell which change the test needs. A helper can hide the
wait from every test that calls it.

## The design

Wait for the event that makes the assertion true. A fixture can
signal when it starts listening, receives a request or finishes a
write. Subscribe before starting the work. For a test of elapsed
time, advance a fake clock. Go tests can use `time.Sleep` inside a
`synctest` bubble to advance that clock.

A test that runs a real child waits for its output or exit. A
deadline ends a broken test. It cannot prove that a peer is ready.
Shorter sleeps and busy loops still depend on how the machine
schedules work.

Test the two parts of a timeout separately. Advance the clock to
check when the caller cancels. Then let a real child announce that
it started, cancel the request and check that the child died.

## What we checked

We traced sleeps through the test helpers and the code they call.
That caught waits such as a reconnect after a TLS failure. The
test now releases the retry after it writes the new trust file.
For the catalog, removing a notification made the waiting test
fail even though it used a fake clock.

The headless tests still measure what the client does in a real
window. The compositor starts the client once the output has the
requested mode. The test waits for the process to exit.

## Live checks

A Kubernetes watch can report a changed object. A fixture that
opens a listening socket can signal readiness through a pipe.
Before a server accepts connections there may be no event stream
to subscribe to. A metric served only over HTTP may also need
bounded retries. A drill that measures silence over an interval
still needs that interval. These cases need separate checks on the
machines where the drills run.

The CSI labs also wait for events.
[Git CSI driver plan 19](../../git-csi-driver/plans/completed/19-the-lab-waits-for-a-push.md)
covers a push and what the reader sees.
[Per-node CSI driver plan 03](../../per-node-csi-driver/plans/completed/03-the-lab-observes-a-sweep.md)
covers how one copy's deletion proves the sweep ran.

[`liken` milestone 106](../../liken/plans/completed/106-the-smoke-drill-watches-each-boot.md)
covers the fleet drill. The console tells the drill when it can open
a watch. The Node, Machine and AddOns tell it whether the boot passed.
