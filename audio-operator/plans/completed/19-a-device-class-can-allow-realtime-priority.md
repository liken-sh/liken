# 19, A device class can allow realtime priority

Proposed and built on 2026-12-22. The maintainer approved that
`audio-operator` installs a program that the container runtime runs as
root.

The drill on `liken-1` passed on 2026-12-22, with a recorder as uid 1000 in
a `restricted` namespace. Through a class with the parameter, its limit was 83
and its audio thread ran at `SCHED_FIFO` 83. Through a class without it, both
were 0. A claim that set the parameter itself failed to prepare. Next to 64
busy loops on the machine's four CPUs, the first recorder lost nothing in 180
seconds, and the second lost 107 ms in 120 seconds. The drill with a mixer
hasn't been run.

## The problem

PipeWire runs a thread in each client that has to finish its work in
each cycle, 21 ms by default. PipeWire's own thread has the realtime
priority `SCHED_FIFO` 88 since plan 16. The thread of a client has normal
priority, so on a busy CPU it waits behind other programs.

For a player, that is a short dropout. For a recorder, the audio is
lost. `recording-operator` measured this on 2026-12-22 ("The recorder on a
busy CPU" in its design). With a request of one CPU, it lost 41.7 of 300
seconds next to loops with the weight of 64 CPUs. With realtime priority, it
lost nothing.

A program without root needs `CAP_SYS_NICE` or the resource limit
`RLIMIT_RTPRIO` for that priority. A pod has no field for the limit.
Kubernetes gives an added capability only to a container that runs as root, or
whose program has a file capability and may gain privileges. Pod Security
refuses that in a namespace with the `restricted` level, and it refuses the
capability `SYS_NICE` in one with `baseline`. `liken` could raise the limit in
`spec.rlimits`, but then every pod on the machine would have it.

## The design

**A `DeviceClass` allows it.** The class has an opaque parameter for this
driver, next to `codec`:

```yaml
config:
  - opaque:
      driver: audio.liken.sh
      parameters: { realtime: true }
```

The operator accepts `realtime` only from a `DeviceClass`, and fails the
prepare of a claim that sets it, with a message that says so. A class is
cluster-scoped, so the cluster's owner decides who gets the priority, and a
`ResourceQuota` can limit the claims of a class in a namespace.

**The container runtime raises the limit.** The operator already writes a CDI
spec for each claim. For a device with `realtime`, it will add a
`createRuntime` hook. The runtime runs the hook on the machine, as root, after
it has created the container and before the container's program starts. The hook
reads the container's process id from its standard input and sets
`RLIMIT_RTPRIO` to 83 with `prlimit`. It does nothing else.

PipeWire's client library sets the priority by itself when the limit allows
it. Its default for a client is 83, below the 88 of PipeWire's own thread, so
a client can't hold up PipeWire.

**The hook is `audio-operator`'s own program.** It runs outside the
container's file system, so it has to be on the machine. The operator will copy
its static binary into its directory under `/var/lib/kubelet/plugins/`, write
it to a temporary file, and rename it, so a container that starts during an
upgrade never finds half a file. Then it runs the copy once. If no copy
runs, the operator writes no hook, and the containers start at normal
priority. The test can't find a `noexec` mount of the directory, because
`runc` clears `noexec` from the mount in the operator's pod.

**`recording-operator` uses it with no change to its code.** Its install
guide's `DeviceClass` gets the parameter. The recorder keeps its request of one
CPU for its other threads.

## What it costs

- The operator can already make the runtime run any program as root, because
  it writes to the directory of the CDI specs. With this plan it does so. A
  fault in the hook would keep each container of such a claim from starting, so
  the hook prints an error and exits with 0. The container then runs at normal
  priority, as it does without this plan. `runc` discards what such a hook
  prints, so the limits of the container's first process are the way to see
  whether the hook worked.
- `runc` ends a hook that runs longer than its timeout and then refuses the
  container. The timeout is 10 seconds, so that a busy machine doesn't reach
  it. With 64 busy loops on one CPU, the hook took less than a second.
- A program with the limit can keep a CPU from other programs. By default,
  Linux leaves them 5% of it (`sched_rt_runtime_us`).

## Considered and set aside

- **`SYS_NICE` with a file capability in the recorder's image.** The pod could
  then not run in a namespace with the `baseline` or `restricted` level, and
  the capability also allows changes to the priority of other processes of its
  container.
- **A daemon that sets the priority from outside**, such as RTKit. It would
  need the machine's process ids and `SYS_NICE` for as long as it runs, and a
  way to know which thread may have the priority. RTKit also needs D-Bus.
- **More CPU for the recorder.** It helped at the loads that Kubernetes
  allows, but it guarantees nothing.

## Evidence so far

On 2026-12-22, `runc` 1.1.15 ran a container as user 1000 with no
capabilities and `noNewPrivileges`. Without a hook, `RLIMIT_RTPRIO` was 0 and
`SCHED_FIFO` was refused. With a `createRuntime` hook that called `prlimit`, the
limit was 83, priority 83 was granted, and 84 was refused.

The recorder of `2026.12.22-003`, unchanged, ran its audio thread at
`SCHED_FIFO` when Docker gave its container the limit.

## How we'll prove it

- Tests of the CDI spec with and without `realtime`, of a claim that sets it,
  and of the hook against a process of the test.
- On `liken-1`, a pod in a namespace with the `restricted` level claims a
  `Source` through the class, and its audio thread runs at `SCHED_FIFO` 83. A pod
  of a class without the parameter gets nothing.
- On a cluster with a mixer, a recording of 15 minutes under CPU load.
