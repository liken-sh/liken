# Some failures of a tap return the wrong HTTP status

Open bug, recorded on 2026-11-18. A review of the comments against the
code found the case below, and a unit test reproduced it on
2026-11-19. The status of a failure must say whether the caller or the
system is at fault, and whether a retry can succeed.

## A graph that does not parse is a 404

`handleRequest` in `capture.go` answers 404 `problemNoNode` for every
error of `resolveNode` in `capturegraph.go`. `resolveNode` also returns
an error when the `pw-dump` document does not parse, so output that is
not JSON reads to the caller as an endpoint that does not exist. A
failed `pw-dump` run is already a 503 a few lines above.

## The reproduction

A test sent one tap request to a capture container whose graph read
returns text that is not JSON. It failed with: `the tap returned 404
Not Found for a graph that is not JSON, want the status of a failed
graph read`.

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

Which status does a caller of the capture API get for a graph that
does not parse? The options are 502, or 503 as for a failed `pw-dump`
run.
