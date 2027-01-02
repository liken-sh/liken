# kubernetes

This is the Go module that each `liken` operator imports to work with
Kubernetes. With it, an operator reads, writes, and watches objects,
posts `Event`s, sets conditions, and elects a leader.
Operators build their reconcile passes on these packages, without
controller-runtime. The packages are small, so a program that must
stay small links only the packages that it uses.

The module provides shared Kubernetes operations and test fakes.
Each operator defines its resources and implements its reconcile loop.

Each operator and CSI driver, and the OS's `machine-operator` and
`cluster-operator`, import the module through a `replace` directive in
their `go.mod`. So each one builds against the code in this tree. The module is not
published. The watches use client-go's reflector, which the upstream
Kubernetes project maintains.

## The packages

- **`apiclient`** sends each read and write to the API server as one
  HTTPS request. It uses the Go standard library, and no package
  from `k8s.io`.
- **`progressclock`** orders playback observations across the media
  and library operators. A retry carries the original observation's
  version, so it cannot displace a later rewind.
- **`memo`** records the `resourceVersion` of each object that an
  operator wrote or read. While the watch's copy of the object has a
  different version from the recorded one, a pass reads the object
  from the API server.
- **`informer`** uses client-go's reflector to keep an operator's store
  of a collection up to date, and a pass reads from that store.
  `WatchOne` watches one object by name. `InCluster` and `ForConfig`
  build the client for the watches, which finds a dead connection within
  seconds.
- **`watchlog`** keeps the log short while the API server refuses a
  watch or is away. It logs each cause once an hour, and once more when
  the watch has worked again for a minute. One watch writes at most ten
  lines an hour. `informer` uses it for every watch, and a CSI driver
  that runs client-go's informer itself calls it directly.
- **`failurelog`** does the same for any work that a program repeats
  until it succeeds, such as a reconcile pass. It uses the Go standard
  library alone. `watchlog` builds on it.
- **`resourceslice`** watches and publishes one `ResourceSlice` per
  driver and node. Each driver defines its devices and how to compare
  them with the published devices.
- **`election`** uses a `coordination.k8s.io` `Lease` so that only one
  replica of a singleton operator acts at a time.
- **`events`** posts core/v1 `Event`s about an operator's objects.
  `Recorder.SetCondition` sets a condition and posts an `Event` for
  each transition.
- **`conditions`** defines the `Condition` type that every component's
  resources report, and `Set`, which updates a list of conditions.
- **`endedpods`** determines how long an operator should wait to
  replace a pod the kubelet terminated. An annotation records how
  many earlier pods the kubelet terminated.
- **`podcertificates`** signs the `PodCertificateRequest`s of one
  signer name, and runs the CA that it signs from: the CA's `Secret`,
  its `ClusterTrustBundle`s, its rotation, and the procedure after a
  compromise. The operator decides what each leaf names.
  **`podcertificates/podcertificatestest`** gives a test a CA, the
  files that the kubelet writes for a pod, and the requests that it
  sends.
- **`podtls`** builds the TLS configuration of a program that serves
  or connects with a pod certificate. It reads the kubelet's files at
  each handshake, accepts TLS 1.3 and the hybrid post-quantum groups by
  default, and reports the group of each handshake. It uses no package
  from `k8s.io`. The same directory has the Rust crate `podtls`, which
  serves with a pod certificate, and accepts only TLS 1.3, the hybrid
  groups, and the `ServiceAccount` that its caller names.
- **`apiservertest`** runs a fake API server for a test, over in-memory
  connections, so the test can run on the fake clock of
  `testing/synctest`. `Refuse` takes away the permission to read one
  resource, and `CaptureLog` captures what client-go logs.
- **`events/eventstest`** fakes the core/v1 events collection, and
  **`election/electiontest`** fakes the `Lease` of an election.

Two directories have a Rust crate and no Go package:

- **`metricsport`** serves the metrics and the probes of a small server.
- **`supervise`** has the parts of a container's first process that runs
  a daemon as a child, and starts it again in place after a planned
  restart. A restart of the container would bring the kubelet's crash
  backoff. The programs that run PipeWire, WirePlumber, and weston use it.

Read the package documentation for details. Root plan 78 explains
when to use conditions, `Event`s, and logs. Follow the `operators`
skill when you implement a watch.

MIT. See [LICENSE](LICENSE).
