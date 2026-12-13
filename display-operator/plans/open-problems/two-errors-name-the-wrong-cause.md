# Two errors name the wrong cause

Open bug, recorded on 2026-11-18. A unit test reproduced it on
2026-11-19.

[The message guide](../../../brand/messages.md#error-values-in-go-and-rust)
asks us to preserve the original diagnostic text. `dialFault` in
`forward.go` records the actual error in the log when a request to
a `display-capture` pod gets no response. The detail in the caller's
problem document can give a different cause.

`dialFault` handles unreachable hosts and networks separately.
A dial timeout reaches the general `net.OpError` case for `dial`,
which says the pod refused the connection. An unmatched error,
including a connection reset or cancellation, becomes a 502 that
says the pod responded with something other than HTTP.

## Evidence

- `forward.go`, `dialFault`: the `operation.Op == "dial"` case returns
  `refused`, and the fall-through builds the "not HTTP" fault.

## The reproduction

The test called `dialFault` with two errors and asserted words that
the detail must not hold: a `net.OpError` whose `Op` is `dial` and
whose cause is `os.ErrDeadlineExceeded`, which must not say "refused",
and a `net.OpError` whose `Op` is `read` and whose cause is
`ECONNRESET`, which must not say "not HTTP". It failed with:

```
the detail for dial tcp: i/o timeout is "the capture sidecar on node-1 refused the connection", want one that does not say "refused"
the detail for read tcp: read: connection reset by peer is "the capture sidecar on node-1 responded with something that is not HTTP", want one that does not say "not HTTP"
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

When display-api cannot get a capture from a node, which causes can
the caller tell apart: a timeout, a reset, and a reply that is not
HTTP? Each needs its own detail, and its status follows from whether a
retry can succeed: a 503 when it can, and a 502 when it cannot.
