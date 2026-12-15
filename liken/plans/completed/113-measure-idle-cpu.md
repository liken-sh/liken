# 113, Measure where an idle machine spends its CPU time

Milestone 113. Proposed and built on 2026-12-15. The idle hour and
the comparison of memory limits are still in progress.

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
