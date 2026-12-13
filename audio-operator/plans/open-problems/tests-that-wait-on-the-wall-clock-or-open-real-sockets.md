# Tests that open real sockets or start processes

Open problem, recorded on 2026-11-18. Checked again on 2026-12-13.

The capture tests now wait for the recorder to write its arguments,
for the response headers, and for the encoder to finish. Root plan
97 describes how those tests synchronize. Several fixtures still
use real sockets or child processes. A goroutine blocked in a socket
read or waiting for a child can stop the fake clock in a
`synctest` bubble.

- `newCaptureHarness` in `capture_test.go` uses `httptest.NewServer`
  and the scripts in `testdata/capture/bin` for `pw-record`, `pw-dump`,
  `flac` and `opusenc`.
- The listener tests in `metrics_test.go` bind to `127.0.0.1:0`.
- `graphprobe_test.go`, `pipewire_test.go` and `pwmonitor_test.go`
  put a script named `pw-dump` on `PATH`.
- `tokenreview_test.go`, `authorize_test.go` and
  `apiclientca_test.go` use `httptest.NewServer` for their fake API
  servers.

## What would confirm it

Run each fixture in a `synctest` bubble and advance the fake clock
while the fixture is running. Bound the test with `go test -timeout`
because the clock can stop.

## What a fix has to decide

The capture tests check how the operator handles a child process
that exits before the response reads its output. Decide which tests
need to run real processes to exercise those cases. The metrics
listener can use an in-memory listener, and the fake API servers can
move to `kubernetes/apiservertest`.
