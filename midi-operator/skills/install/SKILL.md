---
name: install
description: "Load the MIDI modules on a liken machine, install midi-operator and its resource definitions, such as MidiPort and MidiClock, from its kustomize base, check that it runs, and upgrade or remove it. Use when a cluster needs to connect MIDI instruments, when kubectl reports no resource type midiports, or when no MidiPort appears."
---

This skill is the guide at https://liken.sh/midi/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

You load two kernel modules on each machine that has instruments, and
then install the operator from the kustomize base in its `deploy/`
directory. The base puts the operator in the `liken-system` namespace.
You need `kubectl` with cluster-admin rights.

## Load the MIDI modules

Add `snd_seq_midi` and `snd_virmidi` to
[`spec.modules`](https://liken.sh/docs/reference/machine/) of the
`Machine` of each machine that has instruments, beside the modules it
already lists:

```yaml
spec:
  modules:
    - snd_usb_audio
    - snd_seq_midi
    - snd_virmidi
  moduleParameters:
    snd_virmidi.enable: "1,1,1"
```

`snd_usb_audio` drives a USB keyboard or MIDI interface.
`snd_seq_midi` adds its ports to the kernel's MIDI router, the ALSA
sequencer. `snd_virmidi` adds virtual cables, and
`snd_virmidi.enable` asks for three cards with 4 cables each. The first
card is for recordings and your own programs, and the others are for a
[beat](https://liken.sh/midi/docs/guides/share-a-beat/) and the programs that play on it. Set
it now, because another card later needs a restart of the machine.

The modules load without a reboot, and `liken` then labels the `Node`
`liken.sh/midi: present`:

```sh
kubectl get nodes -L liken.sh/midi
```

The operator runs no pod on a machine that `liken` labels
`liken.sh/midi: absent`.
[Carry MIDI](https://liken.sh/docs/guides/hardware-modules/#carry-midi)
says what each module does.

## Apply the base

Add the base to your own kustomization, and pin `<ref>` to a release
tag so that every apply installs the same definitions and the same
operator image:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - https://github.com/liken-sh/liken//midi-operator/deploy?ref=<ref>
```

Apply it with `kubectl apply -k` and the directory of your
kustomization. The base contains:

- the cluster-scoped `MidiPort`, `MidiConnection`, `Synthesizer` and
  `MidiClock` resource definitions, and the namespaced `Sequencer`
- the `midi-router-and-cables` device class and the original
  `midi-router` class for claims of the router alone
- the `midi-program` device class and the `midi-program` priority class,
  for the pods that the operator runs for a `Sequencer` or a `MidiClock`
- the `midi-operator` `Deployment`, with one replica, which finds the
  ports that each `MidiConnection` and `Synthesizer` selects, and runs
  the pods of each `Sequencer`
- the `midi-operator-node` `DaemonSet`, which has one pod on each
  machine with MIDI. It lists the machine's ports, makes its
  connections, and is the DRA driver `midi.liken.sh`, which gives a port
  to a pod that [claims it](https://liken.sh/midi/docs/guides/claim-a-port/). Its template
  `midi-router-and-cables` gives each pod the machine's router and
  all its virtual MIDI cards. It can reset cables between claims
  without access to physical cards' raw MIDI nodes.
- a `ServiceAccount` and a `ClusterRole` for each of the two, and a
  `Role` for the `Lease` named `midi-operator`. The `Deployment` can
  write the status of each `MidiConnection` and `Sequencer`, post
  `Event`s, create and delete pods and `ResourceClaim`s in every
  namespace, and patch `ResourceClaim`s there. [Who may run one](https://liken.sh/midi/docs/guides/run-a-sequencer/#who-may-run-one)
  says why. The `DaemonSet` can write `MidiPort`s and `ResourceSlice`s,
  and read `ResourceClaim`s and pods in every namespace. It reads the pods
  of its own machine, to end the notes of a container that crashed. Both can update the
  status of a `Synthesizer` and a `MidiClock` and post `Event`s.

The `DaemonSet` pod runs as root, with no capabilities, and with the
priority class `system-node-critical`. It mounts these directories of
the machine:

| Directory | What it's for |
|---|---|
| `/var/lib/kubelet/plugins/midi.liken.sh` | the socket that the kubelet calls to prepare a claim |
| `/var/lib/kubelet/plugins_registry` | where the kubelet finds the driver |
| `/var/run/cdi` | the files that tell the container runtime what a claim gives a container |

## Check that it runs

```sh
kubectl -n liken-system rollout status deployment/midi-operator
kubectl -n liken-system rollout status daemonset/midi-operator-node
kubectl get midiports
```

The last command lists a `MidiPort` for each direction of each port
of the instruments that are plugged in. A keyboard has a `Source`,
which sends notes, and often a `Destination` too. Continue with
[Connect instruments](https://liken.sh/midi/docs/guides/connect-instruments/).

If the list is empty, check that the `Node` has the label
`liken.sh/midi: present`, that the `midi-operator-node` pod on it is
`Running` (`kubectl -n liken-system get pods -o wide`), and that the
instrument is switched on and plugged into that machine.

## Upgrade

Apply the new base and check both rollouts. If a pod holds a virtual
MIDI card directly, release that claim first or the node pod can stay
Pending. Ordinary claims through `midi.liken.sh` keep their cables, and
a clock and its sequencers play on.
After the rollout, if you used the old base and your installer doesn't
prune, remove the old template with
`kubectl -n liken-system delete resourceclaimtemplate midi-router`.
The template changed names because its specification is immutable.

## Run a development build

Every push to `main` publishes a development build of the image. Set
`<ref>` in the base URL to the commit, and set the image tag to the
build's tag with an `images` entry in your kustomization:

```yaml
images:
  - name: ghcr.io/liken-sh/midi-operator
    newTag: <tag>
```

## Remove the operator

First delete your `Sequencer` and `MidiClock` objects, and the pods that
claim a port, because the kubelet needs the operator to end their claims.
Then delete the base:

```sh
kubectl delete -k <your-kustomization>
```

This deletes all objects of the operator's kinds with their
definitions. A connection lives in the kernel, so one that is still in
place when the operator's pod stops stays until the instrument is
unplugged or the machine restarts. To end them first, delete your
`MidiConnection` objects while the operator is running:

```sh
kubectl delete midiconnections --all
```

The operator creates its `Lease` itself, so the base does not include
it, and it stays after you delete the base. Delete it with
`kubectl -n liken-system delete lease midi-operator`.
