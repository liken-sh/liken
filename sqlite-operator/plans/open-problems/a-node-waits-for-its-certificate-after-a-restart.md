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

In the lab, a power cut hit the node that runs the only API server and
the operator. The first commit of a program came 83 seconds after the
boot. Two of six cuts took that long. The other four took 25 to 37
seconds.

| Seconds after k3s was ready | What happened |
|---|---|
| 1 | The kubelet tries to mount the certificate for the first time. After each failure it waits twice as long. |
| 10 | The new process of the operator asks for its Lease. |
| 17 | The kubelet tries for the last time before the certificate exists. |
| 18 | The operator gets its Lease and signs. |
| 33 | The kubelet tries again, and the agent starts at once. In the same second, the mounts of the programs fail, because the driver is not registered. |
| 35 | The driver is registered. |
| 65 | The kubelet tries the mounts of the programs again. |

The work itself is short. The rest is one wait for the Lease and two
pauses of the kubelet, each of which had just begun when the thing that it
waited for was there.

The other slow cut was on another node, and took 93 seconds. The API
server hardly answered for about a minute, on a busy laptop. The kubelet
had also registered the driver, removed it, and registered it again,
which took 26 seconds there and one or two after most other cuts. Why it
does that is not known. The old socket of the driver, which stays on the
disk after a cut, is one possible cause.

## Sign without the Lease

The signer runs only in the leader. That protects two things: the Secret
of the CA, and the one status write of each request. A second signer is
harmless for a signature, because the API server refuses the second
status write as a conflict. It is not harmless for everything else:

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

The change belongs in `kubernetes/podcertificates`, which other operators
use too. In the case above, the signature would come at about second 10,
and the agent would start at second 17 and not at 33. That is a
calculation and not a measurement.

An elected operator already takes back an expired Lease of an earlier
process of its own pod without a full wait. So this saves at most the
rest of the 30 seconds, and more only when the operator was on another
node that is gone.

## Let the driver start without a certificate

The projection of a pod certificate has no `optional` field, so the pod
itself cannot start without one. Two ways are left:

- **The driver gets a pod of its own.** It registers as soon as the kubelet
  runs, and the call that mounts a volume waits for the agent and
  answers when the agent is there. That replaces the last pause of the
  kubelet, up to 32 seconds here, by an event. The agent still waits for
  its certificate.
- **The links between the agents get a pod of their own.** Then the agent
  opens its files at once, and the programs of the node need neither the
  operator nor a certificate. This is the largest change, because the agent
  and its links are one process today.

## What to find out first

- How long the same cuts take on a quiet machine. The lab repeats single
  cuts for that.
- Whether the driver in a pod of its own still ends together with the
  agent during an update, and what a mount says while it waits.
- Why the kubelet removes the driver after a cut and registers it again.
