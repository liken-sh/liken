# Working on observatory-operator

`observatory-operator` is a Go Kubernetes operator. `README.md` says
what it is for and describes its kinds and its Go packages.

## How it runs

The operator runs as a `Deployment` in `liken-system`. Only the pod
that holds the `Lease` acts. Otherwise two replicas could run the
same reservation steps at once. The operator creates each observatory's
pods, `Service`s, claims, and `Job`s in the namespace of the
observatory's resources, so that namespace's quota and RBAC apply to
them.

While a `Reservation` is active, each device of its telescope runs in
its own pod and serves its driver with `socat`. Each `Telescope` has
one `indiserver` pod. The `Observatory` has one more, for the devices
that no telescope owns. In a server's pod, `indi-shim` runs
`indiserver` and connects to each device pod through the pod's
`Service`. The operator writes the server's list of devices as an
annotation on the server's pod. The pod reads the annotation through
a downward API volume, so a device can join or leave a running server
without a restart. The guider's pod runs PHD2 beside a headless
`weston`, and PHD2 connects to the telescope's server as a client.

The operator has one INDI client for each server and one PHD2 client
for each guider. With them, it configures each device and runs each
resource's procedures. It also copies the park states from one server
to another, so that INDI's drivers enforce the dome and mount locks.
It writes what it reads into the status of each resource. The
reservation's holder, KStars or `astrophotography-operator`, connects
to the same INDI server and to PHD2's event server.

## Design

The operator records the progress of a reservation in the
reservation's `status.steps`, not in memory. After a restart, a step
can run again. Before it changes anything, it reads what the cluster
and the devices report, so it sends a change only when the change is
still needed. A move of a dome, a mount, or a dust cap is stricter: the
operator records it before it sends it, and never sends it a second time
without a person, because a person can have stopped it with a hand in the
roof (`moves.go`, `movestops.go`). A trigger that only closes or parks
runs in every phase, and is tried until its move starts
(`closingtriggers.go`). While a reservation's session uses a server, the server
runs only the devices that the session started. So a device moves
from one telescope to another only between sessions.

`astrophotography-operator` imports the `observatory`, `indi`, `phd2`,
and `deadpeer` packages without depending on the rest of this operator.
Keep those packages' imports limited to the standard library,
`kubernetes/conditions`, and each other. `deadpeer` also imports
`golang.org/x/sys/unix`, because `syscall` has no `TCP_USER_TIMEOUT` on
amd64. Changes to an exported name
or behavior in these packages also run `astrophotography-operator`'s
tests.

The contract between the two operators is a `Reservation` whose
holder is `astrophotography-operator`. For that reservation, this
operator publishes the endpoints, the session's devices, and the
outbox. `astrophotography-operator` reads them, and drives the
equipment through those endpoints. The holder is responsible for
records of targets and imaging sessions. `observatory-operator`
doesn't record them.

The INDI images are built from `indi/` at the top of the repository.
A change to any file there changes the recipe of every INDI image.
So the bare drivers, which capture the standard INDI properties, are
in this component's `indi/standard/bare/`, not in the top-level
`indi/`. The base in `deploy/`
does not include the `Firmware`s for the bare QHY and SBIG chips, because the
`Firmware` CRD comes from `firmware-operator`.

The operator's pod has a second container, `sky`, from `celestial/sky`,
which computes when a night ends. `sky` can be down at any moment, and
the operator must still park a mount and close a roof. So only the
goroutine in `dawn.go` talks to it, nothing that closes, parks, or stops
depends on an answer, and nothing that starts may treat an unknown dawn
as a night that goes on. After a restart, the operator knows only the
night in the `Observatory`'s `status.night`. `sky` is an ordinary
container, because the kubelet doesn't start the operator until a native
sidecar has started.

## Finding things

- Load the `observatory-schema` skill under `.agents/skills` before
  you change a kind, a CRD, a template, or a fields file, and after a
  bump of the INDI images.
- Some files are generated, such as the CRDs of the kinds with
  procedures and `drivers/generated.go`. The comment above each target
  in the `Makefile` names the file that it writes. A test fails when a
  generated file is stale.
- A mount reports its position several times a second, so the work
  for one reading must stay small. `cost_test.go` measures that work
  and fails when a reading costs more than its limit.
- Most tests use `examples/simulators.yaml` as their inventory, so a
  change to the example changes those tests.
