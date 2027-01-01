# 117, Set the clock before a follower starts k3s

Milestone 117. Proposed and built on 2027-01-01. The delayed access
point drill on hardware has not run.

When power returns, a follower can finish its three attempts to get
the time before its access point or its leaders come back. Even if
the radio joins during those attempts, the watch that gives it an
address starts only afterward. Once k3s runs, correcting a second
of error takes about 33 minutes at the kernel's slew rate.

## The first k3s start

A follower with time sources will give them up to 90 seconds in all
after the initial network setup. That leaves room for a leader
that missed its own boot measurement to try again on the first
64-second poll. The network watch will handle late joins during
the wait. A new address can wake the client as soon as name
resolution is set up. A leader can still be starting, so the client will retry failed
queries. One deadline covers the wait, name lookups, replies from all
sources and retries.

The first valid reply ends the wait. As in milestone 7, init will
step a clock at least 128 ms off before starting k3s. When the wait
expires it will boot on the hardware clock. An unavailable source
must never prevent boot. Leaders keep their existing attempts so
their own upstream outage does not delay the control plane further.
A restart of k3s never opens a second chance to step the clock.
A jump under a running workload could invalidate a lease or put
log entries out of order.

## What the next boot inherits

Asking the kernel to slew leaves most of the error in place. Init
will save the system clock to the hardware clock after a successful
step or when a measurement puts the error within 128 ms. A failed
step or a first measurement outside that range will defer the write.
During a slew both the latest sample and the filtered estimate must
be within the limit. A slow reply can make a clock that is still
catching up seem accurate for one sample. At shutdown the latest
measurement must still be fresh and the same limits apply.

## Proof

Use the fake clock to bring up the network late, delay the leader,
exhaust the deadline, and follow a large correction through the
first accurate measurement and shutdown. Check that the supervisor
still receives the new address. On hardware, start a follower with
a skewed clock, hold its access point down past the association
timeout, then bring it back during the wait. Check the console for
the step before the first k3s start. Repeat with the source offline
through the deadline and check that only slews follow.

## What the lab measured

Two QEMU followers started with `RTC=2001-01-01`. The leader started
after the first follower exhausted its budget and while the second
was still trying. The times below are seconds since each guest's
kernel started, from its serial console.

* On node-4, network setup and configuration finished at 20.09 s.
  At 80.16 s the follower stepped its clock to 2027 using node-1
  and wrote the RTC. It started k3s at 99.08 s.
* On node-5, configuration finished at 22.04 s. The clock wait
  expired at 112.05 s and k3s started at 132.42 s. The first
  regular poll measured the offset at 196.44 s. There was no
  step or RTC write. The clock was years behind, so k3s rejected
  the leader's certificate as not yet valid.

This drill exercised a late time source. The tests use a simulated
supplicant to exercise a late wifi connection.
