---
name: install
description: "Install equipment-operator on a liken cluster and declare a Receiver. Use when an AV receiver must report its power, input, and volume to the cluster."
---

This skill is the guide at https://liken.sh/equipment/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

This guide installs `equipment-operator` on a
[`liken`](https://liken.sh/docs/) cluster and declares a `Receiver`.
At the end, the operator runs in `liken-system` and reports the
receiver's power, input, and volume.

You need:

* A `liken` cluster.
* A receiver on the network that speaks the Denon and Marantz control
  protocol, with network control enabled in its own menu, or a WiiM
  device.
* `kubectl` with cluster-admin access, because the install creates a
  CRD and a `ClusterRole`.

## Apply the manifests

If you're upgrading a room that already controls equipment during
playback, follow the
[theater upgrade order](https://liken.sh/theater/docs/guides/install-the-theater-operator/#upgrade-or-remove)
before applying new manifests. While the room is idle, roll out
the CEC `DaemonSet` and wait for its pods to join their buses before
updating the `Deployment`. Keep the previous resource definitions and
permissions until all the old pods stop.

This site serves the repository's
[`deploy/`](https://liken.sh/equipment/deploy/kustomization.yaml) directory as raw YAML, so
the install needs no clone:

    kubectl apply -n liken-system \
      -f https://liken.sh/equipment/deploy/receivers-crd.yaml \
      -f https://liken.sh/equipment/deploy/cecbuses-crd.yaml \
      -f https://liken.sh/equipment/deploy/televisions-crd.yaml \
      -f https://liken.sh/equipment/deploy/deviceclasses.yaml \
      -f https://liken.sh/equipment/deploy/rbac.yaml \
      -f https://liken.sh/equipment/deploy/operator.yaml \
      -f https://liken.sh/equipment/deploy/cec.yaml

`cec.yaml` runs the CEC node workload, the `equipment-operator-cec`
`DaemonSet`. Each of its pods claims one CEC adapter through the
`cec-adapter` `DeviceClass`. It can also match a GPU with DisplayPort
CEC. [Select only USB adapters](#select-only-usb-adapters) if the
machine offers both. `liken` labels a node with no adapter, and it
gets no pod. On a cluster without `liken`, the pod stays `Pending`
there until you [keep the pods off nodes with no CEC
adapter](#keep-the-pods-off-nodes-with-no-cec-adapter). The
[`CECBus`](https://liken.sh/equipment/docs/reference/cecbuses/) reference describes what the pod
reports, and the [`Television`](https://liken.sh/equipment/docs/reference/televisions/)
reference describes the TV that a `CECBus` in `Control` finds. To
[control TV power](https://liken.sh/equipment/docs/guides/control-tv-power/) on its own, you can
skip the receiver setup below.

Each pod serves its readiness and liveness probes at `/healthz` on port
9200, and they succeed only while the node workload's main loop
responds. A pod whose loop stops responding becomes not `Ready` after
about 60 seconds, and the kubelet restarts its container after about
150 seconds. The operator's `Deployment` and the node workloads watch
these pods to decide whether an adapter's report is current, as
[Connect a CEC adapter](https://liken.sh/equipment/docs/guides/connect-a-cec-adapter/#give-the-adapter-control)
describes. The `equipment-operator-cec-pods` `Role` in `rbac.yaml` lets
them `get`, `list`, and `watch` pods in `liken-system`.

For GitOps, point a `Kustomization` at the base and set `<version>` to
the release tag that last published the operator. The
[GitHub release](https://github.com/liken-sh/liken/releases) of each
tag lists every component and its version. The base sets the namespace
`liken-system` on each object that has none, so leave out a top-level
`namespace:` field. That field overwrites the namespace of every
object, and it would move the monitoring component's dashboard out of
the monitoring namespace. The base names the image at `latest`, so set
the image to the same version:

    apiVersion: kustomize.config.k8s.io/v1beta1
    kind: Kustomization
    resources:
      - https://github.com/liken-sh/liken//equipment-operator/deploy?ref=<version>
    images:
      - name: ghcr.io/liken-sh/equipment-operator
        newTag: <version>

## Select only USB adapters

The `cec-adapter` class matches every `liken.sh` device with
`subsystem: cec`. That includes a GPU's
[DisplayPort CEC adapter](https://liken.sh/docs/reference/devices/#sharing).
If a machine has both kinds, either can satisfy the claim. To use
only USB adapters across the cluster, set the selector's
`expression` in `deviceclasses.yaml` to the following.

    device.driver == "liken.sh" &&
    has(device.attributes["liken.sh"].subsystem) &&
    device.attributes["liken.sh"].subsystem == "cec" &&
    has(device.attributes["liken.sh"].bus) &&
    device.attributes["liken.sh"].bus == "usb"

Apply the edited `DeviceClass`. An existing claim keeps its allocation.
If it holds the wrong adapter, delete that node's `equipment-operator-cec`
pod so the `DaemonSet` creates a replacement with a new claim.

## Keep the pods off nodes with no CEC adapter

The `DaemonSet` makes no pod on a node labeled `liken.sh/cec: absent`.
`liken` labels every `Node` `liken.sh/cec: present` or `liken.sh/cec:
absent` from the hardware that it finds, so on `liken` you need no
step. A `Machine` can't declare a label that starts with `liken.sh/`.
When a label changes, the
[`DaemonSet`](https://kubernetes.io/docs/concepts/workloads/controllers/daemonset/)
controller deletes or creates the pod on that node to match.

The `DaemonSet` in the base has this node affinity, so you need no
patch:

```yaml
affinity:
  nodeAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      nodeSelectorTerms:
        - matchExpressions:
            - key: equipment.liken.sh/cec
              operator: NotIn
              values: ["none"]
            - key: liken.sh/cec
              operator: NotIn
              values: ["absent"]
```

Both expressions must match, so either label keeps the pod off a node.
`NotIn` also matches a node that has no such label ([set-based
requirements](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#set-based-requirement)),
so a node with neither label gets a pod. On a node with no CEC
adapter, that pod's claim matches no device, and the pod stays
`Pending`.

On a cluster without `liken`, label each node with no CEC adapter:

    kubectl label node node-1 liken.sh/cec=absent

To run the pod on the node again, remove the label:

    kubectl label node node-1 liken.sh/cec-

A node that is removed and registers again has a new `Node` without
the label, and you must label it again.

The old label, `equipment.liken.sh/cec: none`, still works for a
cluster whose `liken` doesn't write `liken.sh/cec` yet. A later
release removes it. Declare it in the node's `Machine`:

    spec:
      nodeLabels:
        equipment.liken.sh/cec: none

A `Machine` accepts a key in a `liken.sh` subdomain from `liken`
2026.09.28-002 on. On an older release, label the node with `kubectl`:

    kubectl label node node-1 equipment.liken.sh/cec=none

To undo this, remove the key from `spec.nodeLabels`, or run `kubectl
label` again with the key and a trailing `-` in place of `=none`.

A patch that sets a node affinity on this `DaemonSet` replaces the
base's list of terms, so copy both expressions into each term of your
patch.

## Which devices the operator adopts

Other brands build devices on the LinkPlay platform that WiiM uses.
Their devices advertise the same `_linkplay._tcp.local.` mDNS service
and answer the same `getStatusEx` request, and the mDNS response does
not include the model. So the operator checks each device twice, and
controls it only when neither check finds another brand.

The first check is in discovery, before it creates a `Receiver`. Every
LinkPlay device serves a UPnP device description over plain HTTP at
`/description.xml`, on the port in its mDNS `SRV` record. The first
time a search finds a device, discovery reads that description with
one `GET`, and creates a `Receiver` only when the `modelName` begins
with `WiiM`, in any letter case. The check reads the model and not the
manufacturer, because LinkPlay also makes devices that other brands
sell:

| Device | `manufacturer` | `modelName` | Verdict |
| --- | --- | --- | --- |
| WiiM Amp | Linkplay Technology Inc. | WiiM Amp | a WiiM |
| Arylic amplifier | Rakoit Technology(SZ) Co., Ltd. | A50 | not a WiiM |

Because the description is on its own port over plain HTTP, this check
also works for a device that refuses the HTTPS control API. Discovery
keeps each result until the operator restarts. For a device that is
not a WiiM, discovery creates no `Receiver`, deletes the `Receiver`
that it created for the device earlier, sends the device nothing more,
and writes one line to its log:

    discovery skipped the LinkPlay device <uuid> at <address>: its UPnP description names the manufacturer Rakoit Technology(SZ) Co., Ltd. and the model A50, which is not a WiiM

When discovery cannot read or parse the description, it writes one
line to its log with the cause, creates the `Receiver` as it does for a
WiiM, and reads the description again on the next search that finds
the device. Until then the second check decides:

    discovery read no UPnP description from the LinkPlay device <uuid> at <address>, so its getStatusEx project decides whether it is a WiiM: <cause>

The second check is in the WiiM driver, on every poll. It reads the
`project` field of the `getStatusEx` response and controls the device
only when the field begins with `WiiM`, in any letter case. A WiiM Amp
reports `WiiM_Amp_4layer`, and an Arylic amplifier reports
`ARYLIC_A50TE`. This check also covers a `Receiver` that you declare.
The operator reads `getStatusEx` on every poll anyway, so the check
sends a WiiM no extra request. To a device whose `project` does not
begin with `WiiM`, the operator sends `getStatusEx` and nothing else:
no setting, no command, no event subscription, and no read of the
description. It writes one line to its log for each such device:

    discovery skipped the LinkPlay device <uuid> at <address>: its project is ARYLIC_A50TE, which is not a WiiM

When the `project` names another brand, the operator deletes the
`Receiver` that discovery created for the device, and discovery
creates no other for it until the operator restarts. Neither check
deletes a `Receiver` that you declared. That `Receiver` reports the
device unreachable, and the operator still sends the device only
`getStatusEx`. A device that does not answer `getStatusEx`, or whose
response has no `project` field, is not treated as another brand.

## Turn network discovery off

By default, the operator searches the LAN for WiiM amps with mDNS and
SSDP. Each search takes 4 seconds, and the next one starts 30 seconds
after the previous one ends. The operator creates a `Receiver` for each
amp that no `Receiver` names, and then reads and controls that amp.
Turn the search off when the cluster shares its LAN with amps that it
must not control, for example when a test cluster is on the same
network as a home's equipment. The `EQUIPMENT_NETWORK_DISCOVERY`
environment variable on the `Deployment` is `on` or `off`, and `on` by
default. To set it to `off`, add a patch to your `Kustomization`:

```yaml
patches:
  - patch: |-
      apiVersion: apps/v1
      kind: Deployment
      metadata:
        name: equipment-operator
      spec:
        template:
          spec:
            containers:
              - name: operator
                env:
                  - name: EQUIPMENT_NETWORK_DISCOVERY
                    value: "off"
```

Keep the quotes. A YAML 1.1 reader, such as `kubectl`, reads a bare
`off` as the boolean false. Any value other than `on` or `off` stops the
operator at start with an error that names the value, so a wrong value
never leaves the search on.

With the search off, the operator logs one line at start that says so,
sends no mDNS or SSDP search, and creates no `Receiver`. A `Receiver`
that you declare works as before, but a WiiM `Receiver` must then set
`spec.wiim.address`, because nothing else finds the amp. A WiiM
`Receiver` with no address sends nothing and reports the amp
unreachable.

Turning the search off does not delete the `Receiver` objects that the
search created earlier. Only a search, or the driver when it finds a
device of another brand, deletes one. A discovered `Receiver` also
stays when you declare your own `Receiver` for the same amp, and then
two objects control one amp. Each discovered `Receiver` has the
`equipment.liken.sh/discovered` label. List them, and delete the ones
you do not want:

    kubectl get receivers -l equipment.liken.sh/discovered

The setting does not affect CEC. The CEC node workload still creates a
`CECBus` in `Listen` for an adapter that no `CECBus` names, and an
adapter in `Listen` sends nothing on the HDMI wire. The operator
creates a `Television` only for a `CECBus` that you set to `Control`.

## Declare the receiver

A `Receiver` sets the protocol, the address, and the wiring. The
operator cannot discover the wiring, that is, which machine's HDMI
output connects to which input. A receiver passes the same EDID to
every input, so each entry names the machine as well as the monitor
ID.

```yaml
apiVersion: equipment.liken.sh/v1alpha1
kind: Receiver
metadata:
  name: living-room
spec:
  denon:
    address: receiver.example
  inputs:
    - name: MPLAY
      machine: node-1
      monitor: don-0070-denon-avr
  volume:
    max: 72
```

The input `name` is the spelling that the receiver uses. The monitor ID
is the one that [`display-operator`](https://liken.sh/display/)
publishes for that cable. The `volume` block uses the receiver's own
scale. `max` sets the ceiling for volume commands. A Denon requires
it because the limit that a Denon reports moves with the volume.
`status.capabilities.volume.step` tells you the smallest change
the receiver supports.

`kubectl get receivers` shows the receiver's model and the values
it last reported.

    NAME          MODEL        POWER   INPUT   VOLUME   REACHABLE   AGE
    living-room   AVR-X1700H   On      MPLAY   50.0     True        2m

The driver reads the model from the receiver's UPnP description into
`status.model`, and the manufacturer into `status.manufacturer`. A WiiM
serves its description on port 49152. A Denon or Marantz receiver of the
AVR-X 2016 generation or later serves it on port 60006. For a receiver
that serves no description, the `MODEL` column is empty.

`kubectl get receivers -o wide` adds the driver, the address and
the sound mode.

You can now [choose an input](https://liken.sh/equipment/docs/guides/choose-a-receiver-input/)
and [set the receiver volume](https://liken.sh/equipment/docs/guides/set-the-receiver-volume/)
directly. To coordinate these controls with playback, install
[`theater-operator`](https://liken.sh/theater/).

If you turn the volume knob, the status shows the new level. The TV's
remote can change the volume too. While System Audio Mode is on, the TV sends the volume keys of its remote to the receiver
over HDMI-CEC. So `status.zones` can show volume changes that `liken`
did not make. The
[CEC guide](https://liken.sh/equipment/docs/guides/connect-a-cec-adapter/#let-the-tv-remote-set-the-receivers-volume)
says when the mode is on.

## Read what happened to a receiver

When a `Receiver`'s `Reachable`, `ControlReady` or `SettingsConfirmed`
condition changes, the operator posts one Kubernetes `Event` with the
condition's reason and message. The `Event`s are:

* `Unreachable`, a Warning, when the receiver stops answering.
* `Connected` when it answers again.
* `DirectControl` when the operator first accepts commands.
* `NotConfirmed`, a Warning, when the receiver does not confirm a
  declared setting after 3 sends.
* `SystemAudioModeOn` or `SystemAudioModeOff`, both Normal, each time
  the System Audio Mode of a `Receiver` with a `status.cec` changes.

A `Receiver` is cluster-scoped, so its `Event`s are in the `default`
namespace, and `kubectl events` finds them only with `-n default` or
`-A`:

    kubectl describe receiver living-room
    kubectl events -n default --for receiver/living-room

The API server deletes an `Event` one hour after its last change. After
that, the conditions and the operator's log still show what happened.
