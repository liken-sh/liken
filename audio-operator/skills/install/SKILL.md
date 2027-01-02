---
name: install
description: "Install audio-operator on a liken cluster and confirm it publishes every physical audio output as a device, create the DeviceClasses for workloads, allow realtime priority for a recorder, set the TLS and CA settings of audio-api, and read the Events of its signer. Use when a cluster has no audio devices yet, when a recorder loses audio on a busy machine, when a pod with a podCertificate volume of audio.liken.sh/api waits in ContainerCreating or has a CertificateDenied or CertificateFailed Event, when the CA must be rotated or its key is compromised, when running a development build, or when removing the operator."
---

This skill is the guide at https://liken.sh/audio/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

This guide installs `audio-operator` on a
[`liken`](https://liken.sh/docs/) cluster. At the end, every physical
audio output on the cluster is a device that a workload can claim.

You need:

* A `liken` cluster. The operator claims the sound card through
  [Dynamic Resource Allocation (DRA)](https://kubernetes.io/docs/concepts/scheduling-eviction/dynamic-resource-allocation/),
  from the devices that `liken`'s own driver publishes.
  [Devices](https://liken.sh/docs/reference/devices/) describes those
  devices.
* A machine in that cluster with a sound card or a Bluetooth radio: a
  monitor with speakers on HDMI or DisplayPort, something wired to the
  analog jack, or a Bluetooth speaker.
* For Bluetooth speakers, the
  [`bluetooth-operator`](https://liken.sh/bluetooth/) on the same
  machine. Its media bus gives the sound server access to
  `bluetoothd`'s D-Bus socket. The `bluetooth-operator` is optional.
  A machine with a sound card and no radio needs nothing extra. A
  machine with a radio and no sound card publishes only its Bluetooth
  speakers.
* `kubectl` with cluster-admin access. You create the cluster-scoped
  [`DeviceClasses`](https://kubernetes.io/docs/reference/kubernetes-api/resource/device-class-v1/)
  for your workloads yourself, and the base creates cluster-scoped
  objects too: its
  `ClusterRole`s and `ClusterRoleBinding`s, the
  `CustomResourceDefinitions` for `Sink` and `Source`, and the
  `ValidatingAdmissionPolicies` of the signer.
* Kubernetes 1.37 or later, which serves `PodCertificateRequest` and
  `ClusterTrustBundle` in `certificates.k8s.io/v1`. `audio-api` signs
  the certificates of the capture pods and of its own clients through
  these APIs. On an older cluster, no capture pod gets a certificate,
  so the capture pods do not start and no tap works. The rest of the
  operator works without them.

## 1. Check that the card publishes

The machine with the speakers must publish its audio controller as a
device. Look in that node's `liken.sh` `ResourceSlice` for a device
with the attribute `sound.liken.sh/supportsSound: {bool: true}`. The
operator's `sound-card` class selects on that attribute:

    kubectl get resourceslice <node>-liken.sh -o yaml

A machine that plays only to Bluetooth speakers has the attribute on
the media bus instead, in its `<node>-bluetooth.liken.sh` slice. If no
device in either slice has the attribute, the operator's own claim cannot be
allocated, and its pod stays `Pending`.
[Claiming hardware](https://liken.sh/docs/concepts/claiming-hardware/)
explains why: `liken` publishes the whole card, and this operator
claims it and publishes each of its outputs.

## 2. The device classes

A `DeviceClass` is cluster-scoped policy. You name and manage the
classes yourself, the same way you do `StorageClass`es.

* `sound-card`: the operator's own pod claims every sound device on
  its node through this class. The base provides it, in
  [`deviceclasses.yaml`](https://liken.sh/audio/deploy/deviceclasses.yaml). The claim
  template in [`operator.yaml`](https://liken.sh/audio/deploy/operator.yaml) names it, so
  the operator does not start without it. Do not delete it.
* You create the classes that your workloads claim through, and the
  base provides none. Start with `audio-sink` and `audio-source`. Each
  selects one direction: a playback endpoint has the `sink`
  attribute, and a capture endpoint has the `source` attribute:

        apiVersion: resource.k8s.io/v1
        kind: DeviceClass
        metadata:
          name: audio-sink
        spec:
          selectors:
            - cel:
                expression: has(device.attributes["audio.liken.sh"].sink)
        ---
        apiVersion: resource.k8s.io/v1
        kind: DeviceClass
        metadata:
          name: audio-source
        spec:
          selectors:
            - cel:
                expression: has(device.attributes["audio.liken.sh"].source)

### Generic or specific

You decide how much each class selects. The `audio-sink` class above
is generic. It matches every playback endpoint, so the list of classes
stays short, and each claim's CEL selector chooses the output. A
specific class has the selector itself. A claim then names the class
and needs no CEL, and you make the choice once, in the cluster policy
that you control:

    apiVersion: resource.k8s.io/v1
    kind: DeviceClass
    metadata:
      name: analog-jack
    spec:
      selectors:
        - cel:
            expression: |
              has(device.attributes["audio.liken.sh"].sink) &&
              has(device.attributes["audio.liken.sh"].connectionType) &&
              device.attributes["audio.liken.sh"].connectionType == "analog"

A class that selects the speakers of one monitor through
`monitor.liken.sh/id` works the same way, with the same `has()` guard
on the attribute.

Start with generic classes. Create a specific class when several
workloads repeat the same selector, or when you want the choice in
cluster policy and not in each workload's manifest.

### Allow realtime priority

A class can let the pods that claim through it use realtime priority.
Then a busy CPU doesn't keep PipeWire's thread in the pod waiting. Give
it to a recorder, because a recorder that waits too long loses audio for
good. A player only has a short dropout, so leave it out of the class
that your players use. A class of its own keeps the two apart:

    apiVersion: resource.k8s.io/v1
    kind: DeviceClass
    metadata:
      name: audio-source-realtime
    spec:
      selectors:
        - cel:
            expression: has(device.attributes["audio.liken.sh"].source)
      config:
        - opaque:
            driver: audio.liken.sh
            parameters:
              realtime: true

**A pod with this priority can keep a CPU from other programs.** A CPU
limit on the pod doesn't restrict its realtime threads. By default, Linux
leaves the other programs 5% of the CPU's time. So allow it only for
programs that you trust. A claim can't set `realtime` itself. Anyone who
can create a claim can name the class, so limit its claims in a namespace
with a
[`ResourceQuota`](https://kubernetes.io/docs/concepts/policy/resource-quotas/)
if you need to.

Upgrade `audio-operator` on every machine before you create the class. An
older version refuses the parameter, and each pod that claims through the
class stays in `ContainerCreating` with an error that names `realtime`.

The same happens to each pod that starts after you go back to an older
version. If you want to stay on that version, remove `realtime` from the
class. The scheduler copied the parameters into each claim when it
allocated the device, so the claims of the waiting pods still have it:

* For a claim from a `ResourceClaimTemplate`, delete the pod. The pod that
  replaces it gets a new claim.
* For a `ResourceClaim` of your own, stop the pods that use it, delete the
  claim, and create it and the pods again.
* For a session of `recording-operator`, follow
  [An older `audio-operator` refuses the class](https://liken.sh/recording/docs/guides/troubleshoot/#an-older-audio-operator-refuses-the-class).

To raise the limit, the container runtime runs a program of the operator
as root on the machine. The operator copies it to
`/var/lib/kubelet/plugins/audio.liken.sh/allow-realtime` and runs it once
to test it. If no copy runs, sound still works, the pods of the class run
at normal priority, and the operator's log says so. The test can't find a
machine that mounts that directory with `noexec`. There, the runtime
refuses to start the pods of the class. [Record from a
source](https://liken.sh/audio/docs/guides/claim/#record-from-a-source) shows how to check that
a pod has the limit.

An earlier release copied the whole operator, and its copy stays in the
same directory with the name `audio-operator`. It does no harm. You can
delete it when no CDI spec in the machine's `/var/run/cdi` names it. Don't
delete it earlier, because the runtime can't start a container when the
file of its hook is missing.

## 3. Apply the manifests

This site serves the repository's
[`deploy/`](https://liken.sh/audio/deploy/kustomization.yaml) directory as raw YAML, so you
do not need a clone. Apply these files:

    kubectl apply -n liken-system \
      -f https://liken.sh/audio/deploy/crds.yaml \
      -f https://liken.sh/audio/deploy/deviceclasses.yaml \
      -f https://liken.sh/audio/deploy/rbac.yaml \
      -f https://liken.sh/audio/deploy/operator.yaml \
      -f https://liken.sh/audio/deploy/capture.yaml \
      -f https://liken.sh/audio/deploy/api.yaml \
      -f https://liken.sh/audio/deploy/signer.yaml

`audio-api` needs a `RoleBinding` in `kube-system`, and `-n` would make
`kubectl` refuse it. So that binding is in a separate file,
`api-authentication.yaml`, and not in `api.yaml`. Apply it without
`-n`:

    kubectl apply -f https://liken.sh/audio/deploy/api-authentication.yaml

`crds.yaml` has the `CustomResourceDefinitions` for `Sink` and
`Source`. The operator creates one of these resources for every
endpoint that it publishes. The [`Sink`](https://liken.sh/audio/docs/reference/sinks/) and
[`Source`](https://liken.sh/audio/docs/reference/sources/) references describe them.

`api.yaml` has `audio-api`: one `Deployment` and one `Service` for
the whole cluster, with the RBAC that the API needs. The
[listen guide](https://liken.sh/audio/docs/guides/listen/) depends on it.

`capture.yaml` has the `audio-capture` `DaemonSet`, which has the
same node affinity as the operator's `DaemonSet`. A capture pod
records from PipeWire and streams the sound to `audio-api`. The
kubelet gets a certificate for each capture pod from `audio-api`'s
signer, `audio.liken.sh/api`, and starts the pod only when it has
the certificate. So a capture pod stays in `ContainerCreating` until
`audio-api` runs, and the operator's own pod does not wait for it.

`signer.yaml` has the cluster-scoped objects of the signer: the
`ValidatingAdmissionPolicies` `audio-api-certificate-requests` and
`audio-api-trust-bundles` with their bindings, and the `ClusterRole`
`audio-api-client`.
[The API's certificates](#the-apis-certificates) describes them.

If your cluster needs no capture API, leave out `capture.yaml`,
`api.yaml`, `signer.yaml`, and `api-authentication.yaml`.

The `-n` flag puts the `ServiceAccount` and the `DaemonSet` in
`liken-system`, the namespace that every `liken` cluster has. The
subject of the `ClusterRoleBinding` names that namespace, so the
binding works only there. `DeviceClass` is cluster-scoped, so the flag
does not affect it.

Each pod claims every sound card on its node through the
`ResourceClaimTemplate` `every-sound-card`. The claim tolerates
`liken.sh/unplugged`, the taint that `liken` adds to a device when it
is unplugged while a claim has it. So when you unplug one USB card,
PipeWire keeps playing on the other cards and the pod does not
restart. A stream on the unplugged card continues when you plug the
card in again, as
[Unplugging a USB card](https://liken.sh/audio/docs/reference/devices/#unplugging-a-usb-card)
describes.

A template's spec cannot change. If you installed the operator before
the claim tolerated that taint, you have a template named `sound-card`
that no pod uses after you apply the new manifests. A `Kustomization`
with pruning deletes it. After a plain `kubectl apply`, delete it
yourself:

    kubectl delete -n liken-system resourceclaimtemplate sound-card

For GitOps, put your specific classes in a file of your own. Point a
`Kustomization` at that file and at the served URLs. `kustomize`
accepts a raw YAML URL as a resource:

    apiVersion: kustomize.config.k8s.io/v1beta1
    kind: Kustomization
    transformers:
      - |-
        apiVersion: builtin
        kind: NamespaceTransformer
        metadata:
          name: liken-system
          namespace: liken-system
        unsetOnly: true
    resources:
      - classes.yaml
      - https://liken.sh/audio/deploy/crds.yaml
      - https://liken.sh/audio/deploy/deviceclasses.yaml
      - https://liken.sh/audio/deploy/rbac.yaml
      - https://liken.sh/audio/deploy/operator.yaml
      - https://liken.sh/audio/deploy/capture.yaml
      - https://liken.sh/audio/deploy/api.yaml
      - https://liken.sh/audio/deploy/signer.yaml
      - https://liken.sh/audio/deploy/api-authentication.yaml

The transformer sets `liken-system` only on objects that have no
namespace, so the binding in `api-authentication.yaml` stays in
`kube-system`. A top-level `namespace:` field would move it, and the
API could not read the client certificate authority.

A clone works too. Run `kubectl apply -k audio-operator/deploy/` from
the repository to apply the same files through
[`deploy/kustomization.yaml`](https://liken.sh/audio/deploy/kustomization.yaml).

## 4. Watch the operator find the outputs

The operator runs as a `DaemonSet`, so a pod starts on every node, and
no manifest names the machine with the speakers. Each pod claims every
audio controller and Bluetooth media bus on its own node. On a node
with neither, the claim matches no device. `liken` labels such a node,
and it gets no pod. On a cluster without `liken`, the operator's pod
stays `Pending`, which costs nothing, and the `audio-capture` pod
runs, with a memory request of 16 MiB and no sound to record, until
you [keep the pods off nodes with no sound
card](#keep-the-pods-off-nodes-with-no-sound-card).

    kubectl -n liken-system get pods -o wide

Every container of the pod runs the same image. The `declare` init
container writes the PipeWire sink declarations. PipeWire and
WirePlumber run as sidecars. Every container drops all capabilities,
and the `pipewire` container adds `SYS_NICE` back, so PipeWire can run
the thread that writes to the card at realtime priority. The
`operator` container publishes what they report. The capture pod of
the `audio-capture` `DaemonSet` runs beside it on the same node, and
serves the taps that `audio-api` forwards to. On the machine with the
card, the operator's log shows the slice that it wrote:

    kubectl -n liken-system logs ds/audio-operator
    audio.liken.sh: operating the audio controller on kitchen
    slice: created generation 1, 3 devices, 0 tainted

The image is a file closure on `scratch`, with no shell and no package
manager. To inspect the running sound server, use `pw-dump`:

    kubectl -n liken-system exec ds/audio-operator -c operator -- pw-dump

When the graph looks correct and the sound is still wrong, use
`pw-top`, `pw-cli`, and `pw-metadata`, each with its own
`kubectl exec`. `pw-top -b -n 1` prints one reading of every node, and
its `ERR` column counts the dropouts. `pw-cli` lists any object in the
graph, and `pw-cli` with `set-param` writes a parameter on one without
a restart of the daemon. `pw-metadata` reads and writes the graph's
settings, for example `clock.force-quantum`.

    kubectl -n liken-system exec ds/audio-operator -c operator -- pw-top -b -n 1
    kubectl -n liken-system exec ds/audio-operator -c operator -- pw-cli info 0
    kubectl -n liken-system exec ds/audio-operator -c operator -- pw-metadata -n settings

When the sound drops out, look for underruns in PipeWire's log. An
underrun is a moment when the card runs out of samples. With PCM it is
a short gap, and with a bitstream the receiver mutes until it finds the
stream again. PipeWire logs one line for each underrun, and `count` is
the number of underruns on that sink since PipeWire started:

    kubectl -n liken-system logs ds/audio-operator -c pipewire | grep XRun
    [I][14:09:27.588955] pw.node | [ impl-node.c: 2258 node_xrun()] (liken.audio.card0-pcm3-29) XRun! rate:4096/192000 count:3 time:163089016944 delay:16 max:53 (0 suppressed)

Use `pw-top -b -n 1` for a short reading, and the log for anything
longer. A command that you run with `kubectl exec` runs inside the
container, and its memory counts against the container's limit. A
`pw-top -b` or `pw-dump -m` left running for an hour can make the
kernel stop the `pipewire` container, and every stream on the machine
then stops.

## 5. See the devices

The operator publishes one device for each PCM device on the claimed
card, sinks and sources alike, in a `ResourceSlice` named
`<node>-audio.liken.sh`:

    kubectl get resourceslice <node>-audio.liken.sh -o yaml

The operator watches this slice by name. If someone deletes it or
changes its devices, the operator checks the endpoints again and
restores the slice. The `audio-operator` `ClusterRole` grants `list`
and `watch` on `resourceslices` across the cluster because the name
differs on each node. If you upgrade only the image and keep an
older role, the watch retries and the operator reads the slice by
name on each pass. Apply the matching manifests to enable the watch.

Each endpoint is also a resource: one `Sink` for each playback
endpoint and one `Source` for each capture endpoint, with the same
names as the devices:

    kubectl get sinks
    NAME                                            NODE      CONNECTION   VOLUME   MUTE    CLAIMS   CONNECTED   READY   LAYOUT        LAYOUT SOURCE   AGE
    kitchen-pci-0000-00-1f-3-hdmi-0                 kitchen   hdmi         100      false            True        True    ["FL","FR"]   ELD             2m
    kitchen-usb-0573-1573-a34004801402-usb-audio    kitchen   usb          100      false            True        True    ["FL","FR"]   ChannelMap      2m

    kubectl get sources
    NAME                                                    NODE      CONNECTION   VOLUME   MUTE    CLAIMS   CONNECTED   READY   AGE
    kitchen-usb-0573-1573-a34004801402-usb-audio-capture    kitchen   usb          100      false            True        True    2m

When the monitor on an output responds, the device has the monitor's
attributes. An HDMI output with no monitor is published too, with
taints, so a claim on it stays `Pending` until a monitor responds.
[Devices](https://liken.sh/audio/docs/reference/devices/) describes every attribute.

When the pod's claim also allocated a Bluetooth media bus, the same
slice has one device for each paired Bluetooth speaker. A speaker that
is switched off is published with taints, the same way an HDMI output
with no monitor is.

Now [play sound to an output](https://liken.sh/audio/docs/guides/claim/), or
[set an endpoint's volume and controls](https://liken.sh/audio/docs/guides/rest/).

## The API's certificates

`audio-api` is a signer for `PodCertificateRequest`s, with the signer
name `audio.liken.sh/api`. It keeps its CA in the `Secret`
`audio-api-ca`, and publishes the CA as a `ClusterTrustBundle` with
the label `audio.liken.sh/api-ca: "true"`. The signer signs these
leaves:

* **A capture pod.** The leaf names the capture pod's node, as
  `<node>.audio-capture`. `audio-api` connects to a capture pod by
  the pod's IP address and checks the leaf for the name of that node,
  so a capture pod on one node cannot answer for another node.
* **`audio-api` itself.** Each replica reads the CA from the `Secret`
  and signs its own leaf in memory, because the kubelet cannot get a
  certificate for a pod from a signer that does not run yet. The leaf
  names the `Service` `audio-api` and `localhost`. The replica serves
  it to each caller of the `Service` and presents it to each capture
  pod.
* **A client pod.** A pod whose `ServiceAccount` is bound to the
  `ClusterRole` `audio-api-client` can get a leaf that names its
  `ServiceAccount`, and call `audio-api` with that leaf in place of a
  token. The [listen guide](https://liken.sh/audio/docs/guides/listen/#2-reach-the-api)
  shows the pod.

The `ValidatingAdmissionPolicy` `audio-api-certificate-requests`
allows a request for the signer only from the kubelet of the node
that the request names. Without it, a principal that may create
`PodCertificateRequest`s could ask for the leaf of another node's
capture pod. The `ValidatingAdmissionPolicy` `audio-api-trust-bundles`
lets `audio-api` delete only a `ClusterTrustBundle` of its own
signer, because its `ClusterRole` grants `delete` on every bundle.

`audio-api` accepts TLS 1.3 only, with the hybrid post-quantum key
exchange groups only, and its CA signs with ML-DSA-87. These
environment variables of the `audio-api` `Deployment` change that:

| Variable | Default | Values |
|---|---|---|
| `TLS_MIN_VERSION` | `1.3` | `1.3`, `1.2` |
| `TLS_KEY_EXCHANGE_GROUPS` | `X25519MLKEM768,SecP256r1MLKEM768,SecP384r1MLKEM1024` | those, `x25519`, `secp256r1`, `secp384r1`, `secp521r1` |
| `CA_KEY_TYPE` | `ML-DSA-87` | `ML-DSA-87`, `ECDSAP384` |
| `CA_LIFETIME` | `2160h` (90 days) | at least 3 times `CERTIFICATE_LIFETIME` |
| `CERTIFICATE_LIFETIME` | `168h` (7 days) | from `1h` to `2184h` |
| `BUNDLE_PROPAGATION` | `10m` | the wait after a new CA is published and before it signs |

`TLS_MIN_VERSION` and `TLS_KEY_EXCHANGE_GROUPS` apply to the clients of
`audio-api`. The connection from `audio-api` to a capture pod always
uses TLS 1.3 with the hybrid groups. When you change
`CERTIFICATE_LIFETIME`, also change `maxExpirationSeconds` in the
`podCertificate` volume of `capture.yaml` to the same time in seconds.
The API server sets an absent `maxExpirationSeconds` to 86400, so
without the change each leaf lasts 24 hours.

A `curl`, browser, or Prometheus with no ML-KEM fails its handshake,
and `audio_tls_handshake_failures_total` counts it. Add a classical
group such as `x25519` to `TLS_KEY_EXCHANGE_GROUPS` for such a client.
TLS 1.2 has no hybrid group, so `audio-api` refuses to start with
`TLS_MIN_VERSION=1.2` and no classical group. A `curl` whose OpenSSL
is older than 3.5 cannot verify an ML-DSA chain, so set `CA_KEY_TYPE`
to `ECDSAP384` for it. A change of `CA_KEY_TYPE` starts a rotation of
the CA.

`curl`, Python, and other clients that use OpenSSL cannot present a
pod's leaf from an ML-DSA CA to `audio-api`, even with OpenSSL 3.5 or
newer. Go 1.27 leaves ML-DSA out of the `signature_algorithms_cert`
list of its `CertificateRequest` on purpose
([go.dev/issue/82536](https://go.dev/issue/82536)), so the client
sends no certificate and `audio-api` answers 401. Set `CA_KEY_TYPE` to
`ECDSAP384` for such a client, or have it send a bearer token.

Only the replica that holds the `Lease` `audio-api-signer` mints the
CA and signs requests. On a new cluster, no replica has a leaf until
that replica has minted the CA, and `/readyz` of each replica answers
503 until then. To rotate the CA, delete the `Secret` `audio-api-ca`.

When the CA's key is compromised, set the annotation
`audio.liken.sh/compromised` on that `Secret`. `audio-api` then mints
a new CA and removes every old CA from the bundles. It deletes each
capture pod that was created before the compromise, and the
`DaemonSet` creates each one again with a leaf of the new CA. It also
posts the `Event` `CACompromiseRestartPods` on the `Secret`, because
a client pod in another namespace still has a leaf of the old CA.
Delete each such pod.

A release of `audio-operator` before the signer kept its CA in the
`Secret` `audio-api-tls` and the capture pods' leaf in the `Secret`
`audio-capture-server`. When `audio-api` starts, it deletes
`audio-capture-server`, and deletes `audio-api-tls` when that `Secret`
contains `ca.key`. That release published its CA in the `ConfigMap`
`audio-api-ca`, so the replica that holds the `Lease` also writes the
signer's CAs into that `ConfigMap` for a `kubectl liken audio` plugin
or a `media-api` of the older release. It writes the `ConfigMap` again
when you delete or edit it.

`audio-api` no longer serves a certificate that you bring. An
`audio-api-tls` `Secret` with no `ca.key`, such as one that
cert-manager writes, is a certificate of your own. `audio-api` leaves
that `Secret` in place and does not read it, because it serves only
the leaf that it signs from its signer's CA. Delete the `Secret`, and
delete the cert-manager `Certificate` that writes it:

    kubectl -n liken-system delete secret audio-api-tls

## A pod waits for its leaf of audio.liken.sh/api

A pod with a `podCertificate` volume of `audio.liken.sh/api` stays in
`ContainerCreating` until the kubelet has written its leaf. A capture
pod waits the same way. When it waits, look at the pod's `Event`s:

    kubectl -n <namespace> describe pod <pod>

When `audio-api` refuses the leaf, it posts a `Warning` `Event` on the
pod with the reason `CertificateDenied` or `CertificateFailed`. The
message names the request, the reason of the refusal, and the detail.

The kubelet posts its own `Warning` `Event` on the pod too, with the
reason `Denied` or `Failed`. Its message starts with the reason of the
refusal, followed by `%!(EXTRA string=` and the kubelet's text. The
kubelet passes the reason to a format function as the format, in
`pkg/kubelet/podcertificate/podcertificatemanager.go` of Kubernetes,
so the text is garbled. The `Event` of `audio-api` has the same reason
and detail.

A refusal is final. The kubelet does not request the leaf again, so
the pod waits until you delete it. Correct the cause, and then delete
the pod. Its `Deployment`, `DaemonSet`, or other controller creates a
new pod, and the kubelet requests a new leaf for it.

The reasons of `CertificateDenied`:

* **`NotPermitted`**: the pod's `ServiceAccount` may not use the
  signer, because it has no binding to the `ClusterRole`
  `audio-api-client`. Create one, as the
  [listen guide](https://liken.sh/audio/docs/guides/listen/#2-reach-the-api) shows.
* **`SignedInMemory`**: the pod runs as the `ServiceAccount`
  `audio-api`. `audio-api` signs its own leaf in memory, so remove the
  pod's `podCertificate` projection of `audio.liken.sh/api`.
* **`WrongServiceAccount`**: the pod runs as another `ServiceAccount`
  than the request names.
* **`NoProjection`**: the pod has no `podCertificate` volume for the
  signer `audio.liken.sh/api`.
* **`PodGone`**: the pod that the request names does not exist, has
  another UID, or is being deleted.
* **`WrongNode`**: the pod runs on another node than the request
  names. `audio-api` writes a line to its log and posts no `Event` for
  this reason, because the request came from another node, and the
  pod's own leaf is not affected.

`CertificateFailed` has the reason `SigningFailed`. `audio-api` tried
to sign the leaf 8 times and failed each time, for example because it
could not read the pod from the API server. Its message has the last
error, and the log of `audio-api` has a line for each try.

## The CA of audio.liken.sh/api

`audio-api` posts an `Event` on the `Secret` `audio-api-ca` in
`liken-system` for each step of the CA:

    kubectl -n liken-system get events \
      --field-selector involvedObject.kind=Secret,involvedObject.name=audio-api-ca

* **`CAMinted`**: `audio-api` made the first CA.
* **`CARotationStarted`**: `audio-api` published a new CA beside the
  old one. It waits for `BUNDLE_PROPAGATION` before it signs from the
  new CA, and the wait starts when its watch first shows the new CA's
  `ClusterTrustBundle`.
* **`CAIssuingFromNew`**: `audio-api` signs from the new CA. The
  message gives the time when the old CAs leave the bundles.
* **`CARetired`**: `audio-api` removed the old CAs from the bundles,
  because each leaf they signed has expired.
* **`CACompromiseHandled`**: a `Warning`. `audio-api` replaced every
  CA after you set the annotation `audio.liken.sh/compromised`, as
  [The API's certificates](#the-apis-certificates) describes.
* **`CACompromiseRestartPods`**: a `Warning`. The message gives the
  time when `audio-api` replaced the CA. `audio-api` has already
  deleted each capture pod created before that time. Each other pod
  that projects the signer and was created before that time still has
  a leaf of the compromised CA, and you delete each one.

The API server deletes an `Event` an hour after it was posted. The
`Secret`'s annotations show the CA's state at any time:

* **`audio.liken.sh/ca-step`**: the step of a rotation, `Steady`,
  `Publishing`, or `Retiring`.
* **`audio.liken.sh/ca-published-at`**: when `audio-api` made the new
  CA and started to publish it.
* **`audio.liken.sh/ca-bundle-seen-at`**: when the watch of
  `audio-api` first showed the new CA's bundle. `audio-api` signs from
  the new CA `BUNDLE_PROPAGATION` after this time.
* **`audio.liken.sh/ca-retire-at`**: when the old CAs leave the
  bundles.
* **`audio.liken.sh/ca-compromise-minted`** and
  **`audio.liken.sh/ca-compromise-started`**: the serial of the CA that
  replaced a compromised CA, and when the replacement started.
  `audio-api` removes both when it has handled the compromise.

## Keep the pods off nodes with no sound card

The `audio-operator` and `audio-capture` `DaemonSets` make no pod on a
node labeled `liken.sh/sound: absent`. `liken` labels every `Node`
`liken.sh/sound: present` or `liken.sh/sound: absent` from the
hardware that it finds, so on `liken` you need no step. A node with a
Bluetooth radio and no sound card is `present` when
`bluetooth-operator` runs on it, because the operator plays to
Bluetooth speakers there. A `Machine` can't declare a label that
starts with `liken.sh/`. When a label changes, the
[`DaemonSet`](https://kubernetes.io/docs/concepts/workloads/controllers/daemonset/)
controller deletes or creates the pods on that node to match.

Both `DaemonSets` in the base have this node affinity, so you need no
patch:

```yaml
affinity:
  nodeAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      nodeSelectorTerms:
        - matchExpressions:
            - key: audio.liken.sh/sound-card
              operator: NotIn
              values: ["none"]
            - key: liken.sh/sound
              operator: NotIn
              values: ["absent"]
```

Both expressions must match, so either label keeps the pods off a
node. `NotIn` also matches a node that has no such label ([set-based
requirements](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#set-based-requirement)),
so a node with neither label gets both pods. If that node has no sound
card and no Bluetooth radio, the operator's claim matches no device,
and its pod stays `Pending`. The capture pod runs, but it has no sound
to record.

On a cluster without `liken`, label each node with no sound card and
no Bluetooth radio:

    kubectl label node node-1 liken.sh/sound=absent

To run the pods on the node again, remove the label:

    kubectl label node node-1 liken.sh/sound-

A node that is removed and registers again has a new `Node` without
the label, and you must label it again.

The old label, `audio.liken.sh/sound-card: none`, still works for a
cluster whose `liken` doesn't write `liken.sh/sound` yet. A later
release removes it. Declare it in the node's `Machine`:

    spec:
      nodeLabels:
        audio.liken.sh/sound-card: none

A `Machine` accepts a key in a `liken.sh` subdomain from `liken`
2026.09.28-002 on. On an older release, label the node with `kubectl`:

    kubectl label node node-1 audio.liken.sh/sound-card=none

To undo this, remove the key from `spec.nodeLabels`, or run `kubectl
label` again with the key and a trailing `-` in place of `=none`.

If you set the old label on a node with a Bluetooth radio and no sound
card, remove it. The old label keeps the pods off that node even when
`liken` labels it `liken.sh/sound: present`, so its Bluetooth speakers
are never published.

A patch that sets a node affinity on either `DaemonSet` replaces the
base's list of terms, so copy both expressions into each term of your
patch. Give both `DaemonSets` the same affinity, so that each node
with a `Sink` or `Source` has a capture pod.

## Take the Bluetooth radio away from a node

When the operator's pod has a Bluetooth media bus in its claim, the
pod can end only while `bluetooth-operator` runs on the same node. If
`bluetooth-operator` leaves first, the audio pod stays `Terminating` at
its next restart, and the node's sound cards play nothing. So before you
remove `btusb` from a `Machine`'s modules, or unplug the radio, end the
audio pod first:

1. Label the node, so that the operator's pods leave it:

       kubectl label node node-1 audio.liken.sh/sound-card=none

2. Wait until the node has no `audio-operator` pod:

       kubectl -n liken-system get pods -o wide

3. Label the node so that the Bluetooth pod leaves too:

       kubectl label node node-1 bluetooth.liken.sh/bluetooth=none

4. If the node still has a sound card, remove the first label. The new
   pod's claim has no media bus:

       kubectl label node node-1 audio.liken.sh/sound-card-

5. Remove the radio or its driver. When `liken` labels the node
   `liken.sh/bluetooth: absent`, remove the label of step 3, and the
   label of step 1 if you kept it.

If the pod is already stuck, delete it with `--force`:

    kubectl -n liken-system delete pod <pod> --force --grace-period=0

## Pin a release

The site serves the manifests of the current `main`, and the images in
the manifests name `:latest`. To pin a release, reference the
operator's `kustomize` base at the operator's version, which is the
release tag that last published it. The
[GitHub release](https://github.com/liken-sh/liken/releases) for each
tag lists every component and its version. One tag sets the version of
the manifests and of the image, so pin both to the same version:

    apiVersion: kustomize.config.k8s.io/v1beta1
    kind: Kustomization
    resources:
      - https://github.com/liken-sh/liken//audio-operator/deploy?ref=<version>
    images:
      - name: ghcr.io/liken-sh/audio-operator
        newTag: <version>

## Running a development build

A push to `main` that changes the operator publishes a development
build of it. Its version is the most recent release tag plus a suffix.
For example, `2026.09.03-007-dev-003-abcdef01` is three commits after
release `2026.09.03-007`, at commit `abcdef01`. Every image of the
operator has the same version, and `:latest` still names the most
recent release.

A development build has no git tag, so the manifests pin to the full
sha of the commit, and the image pins to the version:

```yaml
resources:
  - https://github.com/liken-sh/liken//audio-operator/deploy?ref=<full 40-character sha>
images:
  - name: ghcr.io/liken-sh/audio-operator
    newTag: 2026.09.03-007-dev-003-abcdef01
```

A git fetch by sha needs all forty characters, and the eight in the
version are not enough. The summary of the CI run for that commit
shows the version.

The same build publishes the manifests as the OCI artifact
`oci://ghcr.io/liken-sh/audio-operator-deploy:<version>`, with each
image of the operator set to that version. A Flux `OCIRepository` can
pull that artifact by the version, with no sha.

Do not set `targetNamespace` on a Flux `Kustomization` that applies
the base. Flux sets that namespace on every object, the way a
top-level `namespace:` field does. The `RoleBinding` in
`api-authentication.yaml` must stay in `kube-system`, where the
built-in `Role` that it binds is. If the binding moves out of
`kube-system`, it names no `Role`, and the API cannot read the client
certificate authority.

## Remove the operator

Delete the manifests. The kubelet deletes the slice of each node about
30 seconds after the operator's pod is gone, and the last command
deletes one at once:

    kubectl delete -n liken-system \
      -f https://liken.sh/audio/deploy/rbac.yaml \
      -f https://liken.sh/audio/deploy/operator.yaml \
      -f https://liken.sh/audio/deploy/capture.yaml \
      -f https://liken.sh/audio/deploy/api.yaml \
      -f https://liken.sh/audio/deploy/signer.yaml
    kubectl delete -f https://liken.sh/audio/deploy/api-authentication.yaml
    kubectl delete resourceslice --ignore-not-found <node>-audio.liken.sh

The CA of the API stays after the `Deployment` is deleted. Delete the
`Secret` and the `ConfigMap` `audio-api-ca`, and the `Lease`
`audio-api-signer`, in `liken-system`, and the CA's
`ClusterTrustBundle`s:

    kubectl -n liken-system delete secret,configmap audio-api-ca
    kubectl -n liken-system delete lease audio-api-signer
    kubectl delete clustertrustbundles -l audio.liken.sh/api-ca=true \
        --field-selector spec.signerName=audio.liken.sh/api

The `DeviceClasses` also stay: `sound-card` from the base, and the
classes that you created for consumers. Delete them when no other
claim names them. Deleting `crds.yaml` also deletes every `Sink` and
`Source`, with the declarations that they contain:

    kubectl delete deviceclass sound-card audio-sink audio-source
    kubectl delete -f https://liken.sh/audio/deploy/crds.yaml

The program for [realtime priority](#allow-realtime-priority) stays on
each machine. When no pod claims a device of the operator anymore, you
can delete the directory `/var/lib/kubelet/plugins/audio.liken.sh`.

Before you remove the operator, delete the pods that claim its devices.
The kubelet cannot prepare a claim on a device whose driver is gone, so
a pod that starts later with such a claim waits with no limit.
