# 113, Measure where an idle machine spends its CPU time

Milestone 113. Proposed and built on 2026-12-15.

The elected cluster operator checks the fleet every ten seconds.
A change to a clock fact can make the machine operator walk the
device tree. Counting these passes tells us how often they happen.
Timing a pass includes the time it waits for the API server. Neither
measurement tells us how much of a machine's CPU time we could save.

## The experiment

We will run the five guests of the lab with the same build. After
they settle we will read Linux counters at both ends of an idle
hour. We will keep the results for each guest separate. A leader
runs a control plane and an etcd member, and a follower runs neither.
We will report CPU seconds per elapsed second in millicores, so
1000 means one busy virtual CPU regardless of the guest's size.

We will compare each guest's total with the processes we can follow
across both readings. We will match a PID with its start time.
Processes that exit between readings can leave work we cannot
attribute. We will keep that gap visible. We will also collect
resident memory, context switches and I/O where the kernel supplies
them. Taking two readings will let the observers sleep between them.

We will take the operators' Prometheus counters at the same boundaries.
Each operator will count the causes that start passes, work in its
own domains and API requests. One pass can cover several changes.
A cause identifies the wake that started a pass and cannot assign
the cost of that pass to an individual object.

After the hour we will compare a quiet interval with one in which we
change an annotation on a single Machine at a known rate. That edit
wakes both operators without requesting a change to the host. The
difference includes the work of submitting and storing the edits.
We will check how many passes the operators actually ran.

## How we will check the result

We will test the calculations with fixtures and run a short drill
before the long one. We will record the build, guest configuration,
elapsed times and incomplete observations with the measurements.
The drill will use the lab's kubeconfig and remove its own probes.

A separate capture will sample CPU use and memory allocations inside
the Go programs. We will label work by domain so we can distinguish
a device walk from the rest of a pass. We will keep the capture
mechanism in a lab build. We will avoid an HTTP listener in PID 1
and keep profiling out of the idle interval. If an idle process
produces too few samples we will say so.

## The first drill

The [lab guide](../../dev-cluster/idle.md) gives the commands and
explains what each counter measures. On five UEFI guests the short
drill captured CPU and allocation profiles from all eleven processes.
Three annotation writes led to three watch passes in each operator.

In the first quiet 15 seconds, k3s used 3.5 cores on the founding
leader and about 0.1 on each of the other leaders. At the next
reading its Go heap goal equaled its live heap, and it had collected
garbage 2,299 times since startup. The other leaders had each
collected 71 times. These readings include startup and the drill.

We added readings of the Go runtime through each kubelet so we can
compare the same counters over a quiet interval. We will try the
lab's 25% memory limit, raise it to 35% and restore 25%, leaving
GOGC at 50. A change of limit restarts k3s. We will check which
limit each guest applied and let it settle before measuring again.

## The idle hour

We ran five UEFI guests with four virtual CPUs and 1 GiB each.
Three ran the k3s control plane and embedded etcd. The lab ran
Metrics Server and left Flux off. All ran k3s v1.37.3+k3s1 from
the same image. We built the image with profiling enabled from
the Go sources in 029f8fe02. The build sets labels during ordinary
work. We waited five minutes after starting the probes and left
profiling off for the next hour.

The readings were 3,600.8 to 3,600.9 seconds apart. Each column
shows average millicores. The guest column comes from the aggregate
CPU line in Linux. The others come from individual processes.

| Guest | Guest busy | k3s | PID 1 | Machine operator | Cluster operator |
| --- | ---: | ---: | ---: | ---: | ---: |
| node-1 | 3,280.5 | 3,299.7 | 0.07 | 0.35 | 0.66 |
| node-2 | 43.4 | 66.8 | 0.06 | 0.52 | |
| node-3 | 42.4 | 64.8 | 0.07 | 0.55 | |
| node-4 | 15.4 | 14.2 | 0.02 | 0.52 | |
| node-5 | 15.4 | 14.2 | 0.02 | 0.71 | |

Linux charged the surviving processes more CPU time than the guest
totals showed. The excess was 36 to 38 millicores on each leader
and 13 to 14 on each follower. Steal time was 3 to 9 millicores.
We could not reconcile the two accounts. We use the process counters
to compare programs and avoid computing shares of the guest total.

Across all five guests, PID 1 and the two operators together used
3.55 millicores. The cluster operator made 416 passes and sent 416
direct reads and no writes. Its ten-second timer started 360 passes
and watches started 56. Even removing every timer pass could save
at most the 0.66 millicores the process used itself. That bound
excludes the work it caused in the API server.

The machine operators ran 109 passes. Changes to facts started 64,
watches started 21 and the backstop started 24. Every pass entered
all six domains, including disks and devices. The consoles recorded
51 changes in clock offset range. The counters cannot tell which
fact started a particular pass. The operators made seven direct
reads and 1,806 write attempts. The write count includes heartbeat
renewals outside the passes.

## Changing a Machine annotation

After the hour, we compared five quiet minutes with five minutes
of editing one annotation on `Machine/node-4` every ten seconds.
Each window included one pass from a change to facts on that
machine. The quiet window had no watch passes there. The 30 edits
added 30 watch passes, 30 disk checks and 30 device scans.

| Process | Quiet CPU seconds | CPU seconds with edits | Extra CPU per edit | Extra allocation per edit |
| --- | ---: | ---: | ---: | ---: |
| Machine operator on node-4 | 0.15 | 1.05 | 30.0 ms | 3.80 MiB |
| Cluster operator | 0.19 | 0.30 | 3.7 ms | 0.55 MiB |

We subtracted the quiet rate over the measured edit interval and
divided by 30. The allocation figures come from the change in
`go_memstats_alloc_bytes_total`. The cluster operator had 30 timer
passes in each window. Watch passes rose from 3 to 34, so the
difference includes a wake beyond the number of edits. The five
guests together used about 255 ms more CPU per edit. That estimate
includes submitting and storing the changes and variation in the
load on all five guests. One pair of windows gives us little
precision for that total.

## Where a pass spends CPU time

The 60-second quiet profiles contained nine CPU samples across all
eleven processes. We needed more samples to compare domains, so
we profiled again for 120 seconds with 60 edits. The target ran 60
watch passes. Its CPU profile held 183 samples of 10 ms each.

| Work in the machine operator | Samples |
| --- | ---: |
| Devices | 106 |
| Disks | 10 |
| Facts | 7 |
| Convergence | 6 |
| Kernel settings | 5 |
| Status | 2 |
| Outside the labels | 47 |

The stacks place 90 of the 106 device samples in
`readDeviceInventory`, including 64 in `hardware.ReadDelivery`.
That function walks sysfs for the device nodes a claim would
receive. Inventory accounted for 142 of 223 MiB of sampled
allocations, including 88 MiB in `ReadDelivery`. The allocation
profiles include the cost of the profiler itself.

The cluster operator yielded 31 CPU samples. Its allocation profile
showed 8.7 MiB in `embed.FS.ReadFile` for the Flux manifest.
`reconcileFleet` reads the manifest on every pass with Flux off.

For the machine operator, the first change to measure is skipping
a pass when only an unrelated annotation changed. The cache still
needs the new resource version. A second experiment could separate
device inventory from changes to clock facts, while preserving
fresh checks for claims and device removal. For the cluster operator,
try avoiding the manifest copy when Flux is off.

## The k3s memory limit

We first collected the k3s runtime counters separately, from before
the warmup through the end of profiling. In those 76 minutes and
47 seconds k3s on node-1 completed 97,009 garbage collections.
The other leaders completed 386 and 384. The drill now takes these
readings at each boundary.

We used the [quiet run](../../dev-cluster/idle.md) five times with
`WARMUP=60 IDLE=180`. Between runs we changed only
`spec.runtime.k3s.goMemoryLimit` on `Cluster/lab`, using the lab
kubeconfig. Each change restarted k3s on all five machines. We
waited for five Ready Nodes and Machines with no pending work.
We checked the applied limits in Machine status and in each running
process and verified that the guests kept their boot IDs. The
first k3s processes had been up longer than the restarted ones.

The percentages apply to memory visible to Linux. For example,
25% of the founding leader's 970,376 KiB rounds down to 236 MiB.
The table shows k3s process CPU in millicores for each leader.
The last two columns give garbage collections per minute and final
resident memory of k3s on the guest running the controller manager
and scheduler. The limit applies to memory managed by Go. It is a
soft limit and the resident set includes memory outside Go.

| Limit | etcd leader | Controller manager | node-1 | node-2 | node-3 | GC/min | RSS (MiB) |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| 25% (236 MiB) | node-1 | node-1 | 3,311.8 | 76.3 | 79.1 | 1,260.2 | 338.6 |
| 35% (331 MiB) | node-1 | node-1 | 67.1 | 46.8 | 47.2 | 2.7 | 365.2 |
| 25% | node-3 | node-3 | 59.5 | 48.3 | 240.7 | 99.2 | 416.5 |
| 35% | node-1 | node-2 | 59.1 | 55.4 | 46.6 | 1.3 | 491.6 |
| 25% | node-2 | node-2 | 66.6 | 323.0 | 49.8 | 143.1 | 416.3 |

The three servers together used 161 millicores in each 35% run.
At 25% they used 3,467, 348 and 439 millicores. The busiest server
changed with the placement of the control plane. The liken cluster
operator stayed on node-1. The Go collector's CPU limiter activated
on node-1 in the first run and on node-2 in the last. It stayed
inactive at 35%.

The first spike did not repeat. The restarts changed process age
and sometimes moved the control plane. These runs give us a reason
to test a higher limit for longer with the same placement. They
cannot tell us how much CPU a particular machine would save.
Compare memory use under load too. On node-2, k3s ended the second
35% run with 75 MiB more resident memory than in the last 25% run.

We restored the lab to 25% and checked the applied settings on all
five machines. The final short drill collected the k3s counters
alongside the operator readings and all eleven sets of profiles.
The probes and the test annotation were gone afterward.
