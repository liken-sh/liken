# Tests that open real sockets or start processes

Open problem, recorded on 2026-11-18. Checked again on 2027-01-02.

Several fixtures of the Go tests use real sockets or child processes.
A goroutine blocked in a socket read or waiting for a child can stop
the fake clock in a `synctest` bubble.

- The listener tests in `metrics_test.go` bind to `127.0.0.1:0`.
- `pipewire_test.go` and `pwmonitor_test.go` put a script named
  `pw-dump` on `PATH`.
- `tokenreview_test.go`, `authorize_test.go` and
  `apiclientca_test.go` use `httptest.NewServer` for their fake API
  servers.

## What would confirm it

Run each fixture in a `synctest` bubble and advance the fake clock
while the fixture is running. Bound the test with `go test -timeout`
because the clock can stop.

## What a fix has to decide

The tests of `pw-dump` check how the operator handles a child process.
Decide which tests need a real one for that. The metrics
listener can use an in-memory listener, and the fake API servers can
move to `kubernetes/apiservertest`.
