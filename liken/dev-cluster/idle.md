# Measure idle CPU use in the lab

Use an otherwise idle five-guest lab. The drill measures an hour at
rest, then compares five quiet minutes with five minutes of edits to
an annotation on `Machine/node-4`. It profiles PID 1 and both operators
only after the last measurement.

## Prepare the guests

Work from `liken/` in your own worktree. Use Python 3.10 or newer,
`kubectl` and GNU `timeout`. Follow the [drill skill](../../.agents/skills/dev-cluster-drills/SKILL.md)
to check that the lab is free. On disposable disks, install and run
all five guests from the same tree with `LIKEN_PROFILE=1` exported
for every build, install and run command. Run `make kubeconfig` and
wait for five Ready Nodes and Machines with no pending changes.
The drill checks each Machine's reported role against the lab
leaders. It compares the running image IDs for each container of
the same app across guests, even if all report the same OS version.
Record the commit, any local changes and QEMU arguments with the run.
The default disk guests each have four virtual CPUs and 1 GiB of RAM.
Allow enough time before any deadlines on the guests themselves.

The lab build lets a process with access to its private
`/run/liken-profile` directory request a profile through a named
pipe. Use it only in the disposable lab. On a regular build, set
`PROFILE=0` to skip the capture. Older releases lack the cluster
pass counter and the work and API request counters. The drill stops
at the first scrape if any operator lacks its watch pass counter.

The profiling build sets goroutine labels even between captures.
Setting those labels contributes to the measured cost. To check its
size, repeat the drill with an ordinary build and `PROFILE=0`.

The drill creates a sleeping `busybox:1.38.0` pod on each guest with
`hostPID`, a read-only root filesystem, no token and no host mounts.
The guests need access to the image. With profiles enabled the pod
gets `SYS_PTRACE` to reach the pipes under `/proc/PID/root`. Treat
these pods as having access to the guest. Keep the results private.

## Run the drill

Check the calculations and try short intervals first. Each invocation
creates `$logs/idle` and refuses to replace it. A short run tests the
collection path. The cost of collection can dominate it.

```bash
python3 -B -m unittest discover -s dev-cluster/idle
logs=$(mktemp -d /tmp/liken-smoke.XXXXXXXX) \
  WARMUP=10 IDLE=15 WINDOW=15 EDITS=3 PROFILE=5 \
  timeout -k 90s 8m dev-cluster/idle.sh
```

For the full measurement, stop other drills, log streams and
interactive queries. Leave the shipped lab features enabled.

```bash
export logs
logs=$(mktemp -d /tmp/liken-idle.XXXXXXXX)
git rev-parse HEAD >"$logs/commit"
timeout -k 90s 95m dev-cluster/idle.sh
```

`WARMUP=300` gives the guests time to settle after pod creation.
`IDLE=3600` sets the quiet interval. `WINDOW=300` sets each of the
two comparison intervals. `EDITS=30` spaces the annotation writes
ten seconds apart in the second interval. `PROFILE=60` sets the
separate profile duration. All durations are in seconds.

To compare two configurations, use `idle` for each run and repeat
the first configuration at the end. This mode takes only the quiet
measurement after warmup. It skips annotation edits and profiles,
drops every capability from each probe and writes `.idle` in
`report.json`. Allow the machines to converge between runs.

```bash
logs=$(mktemp -d /tmp/liken-quiet.XXXXXXXX) \
  WARMUP=60 IDLE=300 timeout -k 90s 12m dev-cluster/idle.sh idle
```

For a comparison like [milestone 113](../plans/completed/113-measure-idle-cpu.md),
keep the console logs. Changing the k3s Go memory limit restarts
k3s across the fleet. Check the applied limits in `fleet.json` and
`go_gc_gomemlimit_bytes` on each process. Check the consoles for
`became leader at term` and `Successfully acquired lease` to see
which guest led etcd and ran the controller manager and scheduler.
Those jobs can move when k3s restarts. Compare guests doing the
same work for the same time since startup.

A restart, a change of elected operator or a pending change visible
at a boundary invalidates the run. The checks can miss a transient
between boundaries. Check the console logs for surprises. The drill
restores its own annotation and deletes its own pods on exit. After
a forced stop check the run identifier in `idle/run.json`. Remove
only pods with that value of `liken.sh/idle` in `default` and the
annotation `liken.sh/<run>` on `Machine/node-4`. Stop the guests and
check for leftovers as in the drill skill.

## Read the results

```bash
jq '.idle | {mean_millicores, mean_component_millicores}' "$logs/idle/report.json"
jq '.idle.nodes["node-4"].processes | sort_by(-.millicores)[:10]' "$logs/idle/report.json"
jq '.idle.k3s["node-1"] | {millicores, seconds, collections: .deltas.go_gc_duration_seconds_count}' "$logs/idle/report.json"
jq '.difference, .events.operators' "$logs/idle/report.json"
```

Each of `start`, `idle`, `control` and `events` holds the raw
readings at that boundary. `fleet.json` records the guest capacities,
roles, versions, applied k3s settings, system pod images and election.
The drill reads `/proc` and scrapes operators and k3s concurrently
through the API server. From each node metrics response at
`/api/v1/nodes/<node>/proxy/metrics` it
keeps only `go_*` and `process_*` samples in `k3s/<node>.prom`.
It sleeps between readings. The API calls, scrapes, exec sessions and
sleeping pods contribute to the totals. Both comparison intervals
include the same boundary work.

A thousand millicores means one busy virtual CPU. Divide the change
in user, nice, system, IRQ and softirq ticks by 100 and by elapsed
guest uptime to get cores. `steal_millicores` reports time the guest
waited for host CPU separately from busy time.

The drill matches processes by PID, start
tick and kernel name. The residual includes exited processes, kernel
work and timing differences. It can be negative. Role means include
all guests of that role, even if only one runs the cluster operator.
RSS is the final resident set in KiB. Switch counts cover surviving
threads.

Guest I/O counts bytes on whole virtio disks. For each process,
`read_bytes` and `write_bytes` count storage I/O that Linux attributes
to that process. Compare those with `syscr` and `syscw`, the counts of
read and write calls, and `rchar` and `wchar`, the bytes those calls
transferred. These include sockets and files in memory. A scan of
`/sys` can raise `syscr` without reading from disk. A missing reading
is `null`. Check the first snapshot for readable counters before
comparing runs.

The `k3s` readings cover the process that runs the kubelet. On a
leader that includes the control plane. Compare its millicores with
the corresponding Linux process. Adding those numbers counts the
same work twice. Check `go_gc_duration_seconds_count` for collections
and `go_cpu_classes_gc_total_cpu_seconds_total` for Go's estimate of
collector CPU time. The latter includes marking on idle processors.
Look at `go_cpu_classes_gc_mark_idle_cpu_seconds_total` to see how
much. These runtime estimates and Linux CPU accounting can differ.

For operators, compare the changes in `process_cpu_seconds_total`,
Go counters, passes by cause, work by domain and API requests.
Elapsed time uses the midpoints of the scrape requests.
`edits.jsonl` records each acknowledged edit. Compare the actual
watch passes in both windows. Neither operator needs to act on this
annotation. Zero passes is a valid result. A watch may also wake for
another reason. The extra CPU seconds per edit include
the API server and storage in the guest totals. The estimate
subtracts the control rate over the actual event interval. Repeat
noisy measurements before attributing a difference.

## Take more samples

To profile without repeating the measurement, use `profiles` for a
quiet capture or `profiles-events` to include edits. Use a fresh
directory and allow at least a second per edit plus two seconds.
The maximum profile lasts 600 seconds.

For `profiles-events`, the runner waits until all probes acknowledge
writing their requests, then allows one second for the initial heap
samples. It shortens the edit interval if needed to finish before
the earliest expected end. It stops if less than a second per edit
remains. The host records request, acknowledgment and archive receipt
times in `profile-times.json` beside the capture directories. Compare
them with `acknowledged` in `edits.jsonl`. Both use seconds on the
host's monotonic clock. The overlap is an estimate. A slow initial
heap sample can delay CPU profiling past an early edit.

```bash
export logs
logs=$(mktemp -d /tmp/liken-profiles.XXXXXXXX)
PROFILE=120 EDITS=60 timeout -k 90s 15m dev-cluster/idle.sh profiles-events
p="$logs/idle/start/node-4-liken-machine-operator"
go tool pprof -top "$p/cpu.pprof"
go tool pprof -tags "$p/cpu.pprof"
go tool pprof -top -alloc_space -base "$p/allocs-before.pprof" "$p/allocs-after.pprof"
```

For a full run, look under `events` instead of `start`. Compare the
last readings with `finish` to see passes during capture. A child
goroutine can inherit a domain label and keep it after the parent
moves on. Check the call stacks when attributing samples to a pass.

Allocation profiles are sampled and include the profiler's own allocations.
Check the CPU sample count before interpreting a percentage. An
idle process can yield no samples even while its counters advance.
