# Working on kubernetes

`kubernetes/` is the Go module `github.com/liken-sh/liken/kubernetes`,
which the operators import, with Rust crates for the programs that the
operators run. `README.md` describes both.

## How it runs

The module runs inside each program that imports it. Each operator
builds against the code in this tree, so a change here affects every
operator that imports the changed package, in the same commit. When
you change a package, run `make test` here and the tests of each
operator that imports the package.

## Design

Code goes in this module when two operators need it in the same form.
Code that only one operator uses stays in that operator. A hook is a
point where a shared function calls code that its caller supplies,
such as an option of the function. A hook cannot work outside its
package, so it comes here even when only one operator uses it. The
code that the hook runs stays in the operator.

The module is split into small packages because some programs that
import it run on many machines at once. An example is `bondfetch` of
`bluetooth-operator`, the init container of the pod that runs bluetoothd.
The small packages link no `k8s.io` package, or only small parts of
client-go, so such a program stays small. `make test` fails when a small
package links a `k8s.io` package outside its limit. The comments in
`Makefile` give each limit and its reason.

client-go can report a watch that the API server never answered as an
accepted one. `open.go` in `informer` tells them apart, so every watch
request goes through its `open`. A watch client comes from
`informer.InCluster` or `informer.ForConfig`, which also set the times of
the HTTP/2 pings.

`watchlog` finds the reflector's line about a failed watch by its message,
"Failed to watch". If a new client-go changes that message, the lines reach
the log again, and the tests of refused watches in `informer` fail,
because they run client-go itself.

Load the `operators` skill before you change a watch, the store that
a reconcile pass reads, or `memo`. A reconcile pass is one run of an
operator's loop that compares the declared state with the cluster.
