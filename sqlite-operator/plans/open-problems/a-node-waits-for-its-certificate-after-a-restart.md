# A node waits for its certificate after a restart

Open design question, recorded on 2026-12-25. No data is at risk. The
databases of a node stay away longer than they need to when the machine
starts again.

## The problem

The pod of the agent projects a certificate for the links between the
agents. The kubelet asks for a new one at each start of the machine, and
starts no container of the pod before the operator has signed it. The CSI
driver is in the same pod, so no program on the node can mount its database
until then. Yet the programs need only the file on their own disk.

It takes long when the node runs the only API server. The operator cannot
renew its Lease then, so it ends its process, on whatever node it is. The
kubelet starts it again after a pause, which doubles with each end that
follows soon after another. Nobody signs until then.

Three power cuts in the lab, on a quiet laptop. The times are seconds
after the kernel started:

| | First cut of the API server's node | Second cut of the same node | Cut of another node |
|---|---|---|---|
| k3s is ready | 12 | 15 | 13 |
| The kubelet asks for the certificate | 12 | 16 | 11 |
| The operator has its Lease and signs | 25 | 37 | 11 |
| The agent starts | 29 | 49 | 13 |
| The driver is registered | 33 | 50 | 18 |
| The first commit of a program | 46 | 82 | 20 |

The third column is what the work itself takes, because the operator ran
on through that cut. The waits in the second column:

1. **The pause before the operator starts again, 25 seconds.** The old process
   ended at 12 and the new one started at 37. It had the Lease within 10
   milliseconds.
2. **The next try of the kubelet for the certificate, 12 seconds.** The
   kubelet waits twice as long after each failure, and nothing wakes it.
3. **The next try for the mounts of the programs, 32 seconds.** They had failed
   at 48, less than two seconds before the driver was there.

In an earlier round of six cuts, on a busy laptop, two boots took 83 and 93
seconds. In the first one, the operator was on the node that was cut, and
its new process also had to wait 8 seconds for the Lease. In the second
one, the API server hardly answered for about a minute.

A cluster with several API servers should not have the first wait when it
loses one node. The lab has not tested that.

## Ways to shorten it

They do not exclude each other. The first one is the smallest.

### The operator starts itself again

The process ends when it loses the Lease, so that nothing in it can write
any more. `kubernetes/election` does that for each operator. It could
replace itself with `execve` instead. That ends every goroutine and closes
the connections, as an exit does, but the kubelet sees no end and makes no
pause. The new process asks for the Lease and waits for the API server.

By the third column, the operator could then sign as soon as the API server
answers. That is an estimate. To find out first:

- An operator that loses its Lease again and again has no restart count any
  more. A metric or an `Event` has to show it.
- Memory that the old process had is gone, but the limits and the open files
  that it inherited stay. Every file has to close at the `execve`.

### The signature needs no Lease

The signer runs only in the leader. A second signer is harmless for a
signature, because the API server refuses the second status write as a
conflict. It is not harmless for everything else:

- **The CA stays with the leader.** Its rotation and its replacement write
  the Secret and the trust bundles.
- **A refusal stays with the leader.** `Denied` and `Failed` are final. A
  replica whose cache is behind could refuse a good pod, for example
  because it does not know the new `DaemonSet` yet.
- **An old CA must not sign.** After a compromise, a replica could still
  have the replaced CA in its cache. Its certificate would be valid for
  90 days, and every peer would refuse it. So a replica has to read the
  Secret from the API server for each signature. A small gap stays
  between that read and the status write.
- **The client refuses writes without the Lease.** The signature needs a
  client of its own that can do only this.

This saves the wait for a Lease that another pod or an earlier process
still has. It does not help while no process of the operator runs, so one
replica gains little from it. With two replicas, both processes lose the
only API server at the same time.

### The driver starts without a certificate

The projection of a pod certificate has no `optional` field, so a pod that
has one cannot start without it. Two ways are left:

- **The driver gets a pod of its own.** It registers as soon as the kubelet
  runs, and the call that mounts a volume waits for the agent and
  answers when the agent is there. That replaces the third wait by an
  event. The agent still waits for its certificate.
- **The links between the agents get a pod of their own.** Then the agent
  opens its files at once, and the programs of the node need neither the
  operator nor a certificate. This is the largest change, because the agent
  and its links are one process today.

## What is not known

- Whether a driver in a pod of its own still ends together with the
  agent during an update, and what a mount says while it waits.
- Why the kubelet registers the driver, removes it, and registers it again
  after many of the cuts. That takes one or two seconds on a quiet machine,
  and took 26 in the slowest boot. The old socket of the driver, which
  stays on the disk after a cut, is one possible cause.
