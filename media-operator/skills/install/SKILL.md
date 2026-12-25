---
name: install
description: "Install media-operator and its message bus on a liken cluster that runs mqtt-operator, choose the device classes, and watch it start. Use when a cluster has no Player, PlayerControl, Play, Remote, Keymap, or MediaPreferences yet, when running a development build, when the media-operator pod stays in ContainerCreating while it waits for its bus certificate from mqtt-operator, or when removing the operator."
---

This skill is the guide at https://liken.sh/media/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

This guide installs `media-operator` on a
[`liken`](https://liken.sh/docs/) cluster. At the end, the operator
and its message bus run in `liken-system`, and the cluster accepts
`Player`, `PlayerControl`, `Play`, `Remote`, `Keymap`, and `MediaPreferences`
resources. On each node with a GPU, the capabilities agent publishes
what the GPU's media driver can decode, encode, and scale.

You need:

* A `liken` cluster.
* The hardware operators for the devices your players will select:
  the [`display-operator`](https://liken.sh/display/) for a screen,
  the [`audio-operator`](https://liken.sh/audio/) for sound, and the
  [`bluetooth-operator`](https://liken.sh/bluetooth/) for controllers
  and Bluetooth speakers. A `Player` can select only the devices that
  an installed operator publishes.
* [`mqtt-operator`](https://liken.sh/mqtt/), installed first. The
  message bus is a `Broker` of mqtt-operator, and every client of the
  bus connects with a certificate from its signer. Its
  [install guide](https://liken.sh/mqtt/docs/guides/install/) has the
  steps.
* `kubectl` with cluster-admin access, because the install creates
  the CRDs, the `DeviceClass` objects, and the `ClusterRoles`.

A player can use its own sinks without installing either
`equipment-operator` or `theater-operator`. An omitted `spec.control`
selects local volume and sends no commands to the receiver.

If your players still use receiver sessions, follow the
[theater upgrade guide](https://liken.sh/theater/docs/guides/install-the-theater-operator/#upgrade-or-remove)
before applying these manifests. Move each room to external control
with the previous versions first. Keep the previous permissions and
resource definitions until the old pods have stopped.

## The device classes are yours

A `Player` selects its devices by `DeviceClass`, the same classes that
a hand-written `ResourceClaim` uses. You create them and choose their
names, because the install manifests do not. Each hardware operator's
manual has the YAML for its class:
[displays](https://liken.sh/display/docs/guides/install/),
[audio outputs](https://liken.sh/audio/docs/guides/install/), and
[Bluetooth devices](https://liken.sh/bluetooth/docs/guides/install/).

The only class that the install creates is `media-render`, in
`capabilities.yaml`, and only the capabilities agent's own claim on
the render nodes uses it. To claim a GPU by what its driver can
decode, encode, or scale, a workload needs classes that you write.
[Claim a GPU by what it decodes](https://liken.sh/media/docs/guides/claim-a-gpu-by-capability/)
has the YAML.

## Apply the manifests

This site serves the repository's
[`deploy/`](https://liken.sh/media/deploy/kustomization.yaml) directory as raw YAML, so
the install needs no clone:

    kubectl apply -n liken-system \
      -f https://liken.sh/media/deploy/players-crd.yaml \
      -f https://liken.sh/media/deploy/playercontrols-crd.yaml \
      -f https://liken.sh/media/deploy/plays-crd.yaml \
      -f https://liken.sh/media/deploy/remotes-crd.yaml \
      -f https://liken.sh/media/deploy/keymaps-crd.yaml \
      -f https://liken.sh/media/deploy/mediapreferences-crd.yaml \
      -f https://liken.sh/media/deploy/rbac.yaml \
      -f https://liken.sh/media/deploy/operator.yaml \
      -f https://liken.sh/media/deploy/api.yaml \
      -f https://liken.sh/media/deploy/admission-policy.yaml \
      -f https://liken.sh/media/deploy/broker.yaml \
      -f https://liken.sh/media/deploy/capabilities.yaml

The `-n` flag puts the `ServiceAccounts`, `Deployments`, `DaemonSet`,
`Services`, and the `Broker` in `liken-system`, which every `liken` cluster has. The
CRDs, `DeviceClasses`, `ClusterRoles`, and the
`ValidatingAdmissionPolicy` are cluster-scoped, so the flag does not
apply to them.

`api-authentication.yaml` holds a `RoleBinding` in `kube-system`, and
`kubectl` refuses an object in another namespace when you pass `-n
liken-system`. Apply that file without `-n`:

    kubectl apply -f https://liken.sh/media/deploy/api-authentication.yaml

For GitOps, point a `Kustomization` at the served URLs. `kustomize`
accepts a URL of raw YAML as a resource:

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
      - https://liken.sh/media/deploy/players-crd.yaml
      - https://liken.sh/media/deploy/playercontrols-crd.yaml
      - https://liken.sh/media/deploy/plays-crd.yaml
      - https://liken.sh/media/deploy/remotes-crd.yaml
      - https://liken.sh/media/deploy/keymaps-crd.yaml
      - https://liken.sh/media/deploy/mediapreferences-crd.yaml
      - https://liken.sh/media/deploy/rbac.yaml
      - https://liken.sh/media/deploy/operator.yaml
      - https://liken.sh/media/deploy/api.yaml
      - https://liken.sh/media/deploy/api-authentication.yaml
      - https://liken.sh/media/deploy/admission-policy.yaml
      - https://liken.sh/media/deploy/broker.yaml
      - https://liken.sh/media/deploy/capabilities.yaml

The transformer sets `liken-system` only on objects that have no
namespace, so the `RoleBinding` in `api-authentication.yaml` stays in
`kube-system`. Do not use a top-level `namespace:` field. It moves the
`RoleBinding` to `liken-system`, where the `Role` it binds does not
exist, and then `media-api` cannot read the client certificate
authority that it checks callers against.

A clone works too: `kubectl apply -k media-operator/deploy/` from the
repository applies the same files through
[`deploy/kustomization.yaml`](https://liken.sh/media/deploy/kustomization.yaml).

## Running a development build

Each push to `main` that changes the operator publishes a development
build. Its version is the most recent release tag plus a suffix: for
example, `2026.09.03-007-dev-003-abcdef01` is commit `abcdef01`,
three commits after release `2026.09.03-007`. Every image of the
operator has that version, and `:latest` still points to the most
recent release.

A development build has no git tag, so pin the manifests to the
commit's full sha, and pin each image to the version:

```yaml
resources:
  - https://github.com/liken-sh/liken//media-operator/deploy?ref=<full 40-character sha>
images:
  - name: ghcr.io/liken-sh/media-operator
    newTag: 2026.09.03-007-dev-003-abcdef01
  - name: ghcr.io/liken-sh/media-operator-api
    newTag: 2026.09.03-007-dev-003-abcdef01
  - name: ghcr.io/liken-sh/media-operator-capabilities
    newTag: 2026.09.03-007-dev-003-abcdef01
```

Git needs the full sha to fetch a commit, and the version has only
the first eight characters. The summary of the CI run for the commit
lists the version.

The same build publishes the manifests as the OCI artifact
`oci://ghcr.io/liken-sh/media-operator-deploy:<version>`, with each
image set to that version. A Flux `OCIRepository` can pull that
artifact by version, with no sha.

A Flux `Kustomization` that applies the base must not set
`targetNamespace`. Flux sets that namespace on every object, as a
top-level `namespace:` field does, and the `RoleBinding` in
`api-authentication.yaml` must stay in `kube-system`.

## Upgrade from a sink with a volume step

Upgrade `audio-operator` and `media-operator` together. While their
versions disagree about where to send a volume command, local
volume keys may have no effect.

Before replacing the CRDs, record each custom `spec.volume.step`
on a `Sink`. Remove that field from your sink manifests. Apply both
operators and their CRDs, then set
[`volumeStep` on each player output](https://liken.sh/media/docs/guides/declare-a-player/#choose-the-volume-control)
that uses the sink. The default remains five percentage points.

## Upgrade from the Mosquitto bus of an older release

An older release ran the bus from `bus.yaml`: a `Deployment`, a
`Service`, and a `ConfigMap`, each named `bus` in `liken-system`, with
no TLS. mqtt-operator does not take over an object that it did not
create. So while these remain, the `Broker` `bus` reports `NameInUse`
and has no `status.address`, and `media-operator` creates no pod that
connects to the bus. Each `Play`, `Player`, and `Remote` then has the
condition `BusReady` with reason `BrokerUnavailable`. Delete the old
objects after you apply the new manifests:

    kubectl -n liken-system delete deployment,service,configmap bus

mqtt-operator then creates the broker's own objects and writes the
`Broker`'s address, and `media-operator` connects to it. The operator
replaces each idle pod and each `Remote`'s pod, so each one connects
with a certificate. A `Play` that runs keeps its pod, and that pod
cannot connect to the new broker, which accepts only TLS on port 8883.
So its remote and its position reports stop until the `Play` ends.
Upgrade while nothing plays. library-operator connects to the same
`Broker`, so upgrade it at the same time.

The older release read the broker's address from `MEDIA_BUS_ADDRESS`.
When your install set that variable on the `media-operator`
`Deployment`, for example with a kustomize patch for a broker of your
own, the new operator refuses to start and its log names the variable.
Remove the variable. For a broker of your own, declare an external
`Broker` of mqtt-operator and name it in `MEDIA_BROKER`, as
`<namespace>/<name>`.

## Upgrade from a media-api that minted its own certificate

An older `media-api` minted its own CA and serving certificate into
the `Secret` `media-api-tls`, and called `display-api` and `audio-api`
with a projected token. This release signs its leaf from the signer
`media.liken.sh/api`, and calls them over mutual TLS with that leaf.
`display-api` and `audio-api` accept the leaf only from the release
that trusts the media signer. So upgrade in this order:

1. Upgrade `display-operator` and `audio-operator`. They still accept
   the token of the older `media-api`, so captures keep working.
2. Upgrade `media-operator`. Until step 1 is done, each composed
   capture of a `media.mp4` or `media.mkv` route fails its handshake
   with the older sibling, and the route answers 503.
3. Update the `kubectl liken` plugins. The new `media` plugin reads
   the CAs from the `ClusterTrustBundle`s of `media.liken.sh/api`.

On its first start, `media-api` deletes `media-api-tls` when the
`Secret` has `ca.key`, which shows that an older `media-api` minted
it. A `media-api-tls` with no `ca.key` is a pair that you brought, and
`media-api` no longer reads it, so delete it yourself. For this
release, `media-api` also writes its signer's CAs into the
`ConfigMap` `media-api-ca`, because an older plugin reads it. The
next release deletes that `ConfigMap`.

## What the install runs

All of these run in `liken-system`:

* The `media-operator` `Deployment` watches the media resources and
  creates the claims and pods that they need. It reads its state from
  the API server and the playback pods' reports from the bus, so it
  keeps no state on a volume. Its only listener serves Prometheus
  metrics on port 9200. Only the copy that holds the `Lease` named
  `media-operator` in `liken-system` makes changes, so a second copy
  during a rollout waits and does nothing.
* The `media-api` `Deployment` serves HTTPS requests about a `Player`:
  the capture routes of
  [Record what a player is playing](https://liken.sh/media/docs/guides/record/) and the
  [API reference](https://liken.sh/media/docs/reference/api/). It runs the
  `media-operator-api` image, which contains `ffmpeg`, with one
  replica and the `Recreate` strategy, so two pods never run at once.
  The `Service` `media-api` serves it on port 443. `media-api` also
  runs the signer `media.liken.sh/api`, whose CA is in the `Secret`
  `media-api-ca` and whose CA certificates are in the
  `ClusterTrustBundle`s labeled `media.liken.sh/api-ca`. It signs its
  own leaf from that CA, and serves it and presents it to `display-api`
  and `audio-api`. [The API's TLS](#the-apis-tls) has the settings.
* The `Broker` `bus` is the message bus. mqtt-operator runs a
  [Mosquitto](https://mosquitto.org/) broker for it, with a `Service`
  at `bus.liken-system.svc:8883` that accepts only clients with a
  certificate from the signer `mqtt.liken.sh/client`. The broker has
  its own pod, so the operator can restart without losing messages,
  and a button press still reaches `mpv` while the operator is down.
  The operator's `MEDIA_BROKER` setting names this `Broker`, and
  [the message bus](https://liken.sh/media/docs/reference/bus/#the-broker) says how the
  operator and its pods connect to it.
* The `media-capabilities` `DaemonSet` is the capabilities agent, one
  pod on each node with a GPU. The pod takes a shareable claim on
  every render node of its node, asks each render node's VA-API driver
  what it supports, and publishes a `media.liken.sh` device for each
  GPU. It also registers the `media.liken.sh` DRA driver with the
  kubelet, which the kubelet needs before it can start a pod whose
  claim holds one of those devices.
  [Render node capabilities](https://liken.sh/media/docs/reference/capabilities/) describes
  the devices.

## The API's TLS

`media-api` accepts TLS 1.3 only, with the hybrid post-quantum key
exchange groups only, and its CA signs with ML-DSA-87. These
environment variables of the `media-api` `Deployment` change that:

| Variable | Default | Values |
|---|---|---|
| `TLS_MIN_VERSION` | `1.3` | `1.3`, `1.2` |
| `TLS_KEY_EXCHANGE_GROUPS` | `X25519MLKEM768,SecP256r1MLKEM768,SecP384r1MLKEM1024` | those, `x25519`, `secp256r1`, `secp384r1`, `secp521r1` |
| `CA_KEY_TYPE` | `ML-DSA-87` | `ML-DSA-87`, `ECDSAP384` |
| `CA_LIFETIME` | `2160h` (90 days) | at least 3 times `CERTIFICATE_LIFETIME` |
| `CERTIFICATE_LIFETIME` | `168h` (7 days) | from `1h` to `2184h` |
| `BUNDLE_PROPAGATION` | `10m` | the wait after a new CA is published and before it signs |

A `curl`, browser, or Prometheus with no ML-KEM fails its handshake,
and `media_tls_handshake_failures_total` counts it. Add a classical
group such as `x25519` to `TLS_KEY_EXCHANGE_GROUPS` for such a client.
TLS 1.2 has no hybrid group, so `media-api` refuses to start with
`TLS_MIN_VERSION=1.2` and no classical group. A `curl` whose OpenSSL
is older than 3.5 cannot verify an ML-DSA chain, so set `CA_KEY_TYPE`
to `ECDSAP384` for it. A change of `CA_KEY_TYPE` starts a rotation of
the CA.

`curl`, Python, and other clients that use OpenSSL cannot present a
pod's leaf from an ML-DSA CA to `media-api`, even with OpenSSL 3.5 or
newer. Go 1.27 leaves ML-DSA out of the `signature_algorithms_cert`
list of its `CertificateRequest` on purpose
([go.dev/issue/82536](https://go.dev/issue/82536)), so the client
sends no certificate and `media-api` answers 401. Set `CA_KEY_TYPE` to
`ECDSAP384` for such a client, or have it send a bearer token.

On a new cluster, `media-api` listens only after the replica that
holds the `Lease` `media-api-signer` has minted the CA. Until then,
its log says that it waits for the CA. When `media-api` cannot renew the
`Lease`, for example while the API server restarts, it stops the
signer and competes for the `Lease` again. It keeps serving, so the
recordings in progress continue. To rotate the CA, delete the
`Secret` `media-api-ca`. When the CA's key is compromised, set the
annotation `media.liken.sh/compromised` on that `Secret`. `media-api`
then mints a new CA, removes every old CA from the bundles, and posts
the `Event` `CACompromiseRestartPods` on the `Secret`. Delete each pod
that projects `media.liken.sh/api`, because its leaf is from the old
CA.

A pod can call `media-api` with a leaf of the signer in place of a
token. Bind the pod's `ServiceAccount` to the `ClusterRole`
`media-api-client`, and give the pod a `podCertificate` projection of
`media.liken.sh/api` with `keyType: ECDSAP384` and
`maxExpirationSeconds: 604800`, the value of `CERTIFICATE_LIFETIME`.
The `ValidatingAdmissionPolicy` `media-api-certificate-requests`
allows a request for the signer only from the kubelet of the node
that the request names. The `ValidatingAdmissionPolicy` `media-api-trust-bundles` lets
`media-api` delete only a `ClusterTrustBundle` of the signer
`media.liken.sh/api` with the label `media.liken.sh/api-ca: "true"`.
`media-api`'s `ClusterRole` grants `delete` on every bundle, because
RBAC cannot name a cluster-scoped object by its labels.

## A pod waits for its leaf of media.liken.sh/api

A pod with a `podCertificate` volume of `media.liken.sh/api` stays in
`ContainerCreating` until the kubelet has written its leaf. When it
waits, look at the pod's `Event`s:

    kubectl -n <namespace> describe pod <pod>

When `media-api` refuses the leaf, it posts a `Warning` `Event` on the
pod with the reason `CertificateDenied` or `CertificateFailed`. The
message names the request, the reason of the refusal, and the detail.

The kubelet posts its own `Warning` `Event` on the pod too, with the
reason `Denied` or `Failed`. Its message starts with the reason of the
refusal, followed by `%!(EXTRA string=` and the kubelet's text. The
kubelet passes the reason to a format function as the format, in
`pkg/kubelet/podcertificate/podcertificatemanager.go` of Kubernetes,
so the text is garbled. The `Event` of `media-api` has the same reason
and detail.

A refusal is final. The kubelet does not request the leaf again, so
the pod waits until you delete it. Correct the cause, and then delete
the pod. Its `Deployment` or other controller creates a new pod, and
the kubelet requests a new leaf for it.

The reasons of `CertificateDenied`:

* **`NotPermitted`**: the pod's `ServiceAccount` may not use the
  signer, because it has no binding to the `ClusterRole`
  `media-api-client`. Create one, as
  [The API's TLS](#the-apis-tls) shows.
* **`SignedInMemory`**: the pod runs as the `ServiceAccount`
  `media-api`. `media-api` signs its own leaf in memory, so remove the
  pod's `podCertificate` projection of `media.liken.sh/api`.
* **`WrongServiceAccount`**: the pod runs as another `ServiceAccount`
  than the request names.
* **`NoProjection`**: the pod has no `podCertificate` volume for the
  signer `media.liken.sh/api`.
* **`PodGone`**: the pod that the request names does not exist, has
  another UID, or is being deleted.
* **`WrongNode`**: the pod runs on another node than the request
  names. `media-api` writes a line to its log and posts no `Event` for
  this reason, because the request came from another node, and the
  pod's own leaf is not affected.

`CertificateFailed` has the reason `SigningFailed`. `media-api` tried
to sign the leaf 8 times and failed each time, for example because it
could not read the pod from the API server. Its message has the last
error, and the log of `media-api` has a line for each try.

## The CA of media.liken.sh/api

`media-api` posts an `Event` on the `Secret` `media-api-ca` in
`liken-system` for each step of the CA:

    kubectl -n liken-system get events \
      --field-selector involvedObject.kind=Secret,involvedObject.name=media-api-ca

* **`CAMinted`**: `media-api` made the first CA.
* **`CARotationStarted`**: `media-api` published a new CA beside the
  old one. It waits for `BUNDLE_PROPAGATION` before it signs from the
  new CA, and the wait starts when its watch first shows the new CA's
  `ClusterTrustBundle`.
* **`CAIssuingFromNew`**: `media-api` signs from the new CA. The
  message gives the time when the old CAs leave the bundles.
* **`CARetired`**: `media-api` removed the old CAs from the bundles,
  because each leaf they signed has expired.
* **`CACompromiseHandled`**: a `Warning`. `media-api` replaced every
  CA after you set the annotation `media.liken.sh/compromised`, as
  [The API's TLS](#the-apis-tls) describes.
* **`CACompromiseRestartPods`**: a `Warning`. The message gives the
  time when `media-api` replaced the CA. Each pod that projects the
  signer and was created before that time still has a leaf of the
  compromised CA, and you delete each one.

The API server deletes an `Event` an hour after it was posted. The
`Secret`'s annotations show the CA's state at any time:

* **`media.liken.sh/ca-step`**: the step of a rotation, `Steady`,
  `Publishing`, or `Retiring`.
* **`media.liken.sh/ca-published-at`**: when `media-api` made the new
  CA and started to publish it.
* **`media.liken.sh/ca-bundle-seen-at`**: when the watch of
  `media-api` first showed the new CA's bundle. `media-api` signs from
  the new CA `BUNDLE_PROPAGATION` after this time.
* **`media.liken.sh/ca-retire-at`**: when the old CAs leave the
  bundles.
* **`media.liken.sh/ca-compromise-minted`** and
  **`media.liken.sh/ca-compromise-started`**: the serial of the CA that
  replaced a compromised CA, and when the replacement started.
  `media-api` removes both when it has handled the compromise.

## Container resources

Every container that the operator creates has a cpu request, a memory
request, and a memory limit, and no cpu limit, because a throttled
decoder drops frames. The default requests let a playback pod and an
idle pod run together on a 1GB machine with a 1920x1080 screen, and
the default memory limits are high enough for a film on a 3840x2160
screen.

| Container | Pod | cpu request | memory request | memory limit |
|---|---|---|---|---|
| `player` | playback | 80m | 432Mi | 1Gi |
| `display` | playback | 10m | 144Mi | 640Mi |
| `command` | playback | 10m | 16Mi | 32Mi |
| `idle` | idle | 5m | 96Mi | 256Mi |
| `reader` | a `Remote`'s pod | 1m | 4Mi | 16Mi |

The values come from the `ConfigMap` `media-operator-resources`, which
the base generates from
[`deploy/container-resources.yaml`](https://github.com/liken-sh/liken/blob/main/media-operator/deploy/container-resources.yaml).
The operator reads it once, at start. The generator adds a hash of the
content to the `ConfigMap`'s name, so a changed value changes the
operator's `Deployment` and restarts the operator. The restarted
operator recreates the idle pod and each `Remote`'s pod with the new
values. A playback pod that is running keeps its values until its film
ends.

To change a value, copy `deploy/container-resources.yaml` into your
overlay, edit it, and merge it into the base's `ConfigMap` under the
key `resources.yaml`. This overlay raises the player's memory limit:

    # kustomization.yaml
    resources:
      - https://github.com/liken-sh/liken//media-operator/deploy?ref=<tag>
    configMapGenerator:
      - name: media-operator-resources
        behavior: merge
        files:
          - resources.yaml=container-resources.yaml

    # container-resources.yaml, copied from the base, with one change
    player:
      requests: {cpu: 80m, memory: 432Mi}
      limits: {memory: 1536Mi}
    ...

When your file leaves out a value, or the value is not a Kubernetes
quantity, the operator uses the default for that value and logs a line
at start:

    media.liken.sh: container resources: player: limits.memory is unset; using the default 1Gi

The operator also logs a line and ignores the value for a `limits.cpu`.
When a memory request is above its limit, the API server would refuse
the pod, so the operator logs a line and uses the defaults for both.

## Watch it start

    kubectl -n liken-system get pods

The pods of `media-operator`, `media-api`, and `bus` are `Running`, and
so is a `media-capabilities` pod on each node with a GPU. The
`media-operator` pod stays in `ContainerCreating` until mqtt-operator
signs its certificate for the bus. The
operator's log shows that it holds the `Lease`, and then the number of
plays and remotes it manages. client-go's leader election writes
lines of its own too:

    kubectl -n liken-system logs deploy/media-operator
    media.liken.sh: holding Lease liken-system/media-operator as media-operator-7d9f8b6c5d-x2k4p_1a2b3c4d
    media.liken.sh: operating 0 plays and 0 remotes over the Broker liken-system/bus
    media.liken.sh: dialing mqtts://bus.liken-system.svc:8883, the address of the Broker liken-system/bus
    bus: connected to mqtts://bus.liken-system.svc:8883 as "operator/liken-system/media-operator"

When the `Broker` has no address yet, the dialing line says so in
place of the address, and the operator creates no pod that connects to
the bus until it has one. When the operator cannot connect, the last
line gives the cause in place of `connected`, as
[the media bus](https://liken.sh/media/docs/reference/bus/#the-broker) describes.

A copy that logs `waiting for Lease liken-system/media-operator` is a
second copy. It takes over when the holder releases the `Lease` at
shutdown, or, when the holder stops without releasing it, 30 seconds
after the holder's last renewal. Before releasing the `Lease` at
shutdown, the holder discards queued volume changes. A holder that
cannot renew the `Lease`, for example while the API server restarts,
stops writing once its last renewal is 10 seconds old, before a waiting
copy can take the `Lease`.

The capabilities agent logs a line for each GPU, with the driver's
name and every capability that the agent publishes:

    kubectl -n liken-system logs ds/media-capabilities
    capabilities: pci-0000-00-02-0 (/dev/dri/renderD128, Intel iHD driver for Intel(R) Gen Graphics - 25.2.3 ()): decodeH264=true decodeHEVCMain=true ...
    slice: created node-1-media.liken.sh with 1 devices

Next, declare your resources. The [reference](https://liken.sh/media/docs/reference/)
describes each one, and [the message bus](https://liken.sh/media/docs/reference/bus/)
describes every topic that the pods and your own programs share.

## The operator waits for its bus certificate

The `media-operator` pod has a `podCertificate` volume,
`mqtt-certificate`, and mqtt-operator signs the certificate in it. The
kubelet starts none of the pod's containers until it has written the
certificate. So when mqtt-operator is not running, each new
`media-operator` pod stays in `ContainerCreating`, also a pod that
replaces one after a node restart or an upgrade. A pod that already
runs keeps its certificate and its connection to the bus.

The kubelet posts a `FailedMount` `Event` on the waiting pod with the
message `credential bundle is not issued yet`, and the
`PodCertificateRequest` of the pod stays pending:

    kubectl -n liken-system describe pod -l app=media-operator
    kubectl -n liken-system get podcertificaterequests

Start mqtt-operator again. It signs the pending request, and the
kubelet tries the mount again after a wait of up to 2 minutes. The
API server deletes a request 15 minutes after it was created, and
the kubelet then creates a new request for the pod, so a pod also
starts after a long stop of mqtt-operator. You do not need to delete
the pod.

When mqtt-operator refuses the certificate, the request ends `Denied`
or `Failed`, and the pod has a `Warning` `Event` with the reason
`MQTTCertificateDenied` or `MQTTCertificateFailed`. A refusal is final
for that pod, because the kubelet does not request the certificate
again. Correct the cause that the `Event` gives, and then delete the
pod, so its `Deployment` creates a new pod with a new request:

    kubectl -n liken-system delete pod -l app=media-operator

[mqtt-operator's troubleshooting guide](https://liken.sh/mqtt/docs/guides/troubleshoot/#a-pod-waits-for-its-certificate)
gives each reason of a refusal.

## Keep the capabilities pods off nodes with no GPU

The `DaemonSet` makes no pod on a node labeled `liken.sh/gpu: absent`.
`liken` labels every `Node` `liken.sh/gpu: present` or `liken.sh/gpu:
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
            - key: media.liken.sh/gpu
              operator: NotIn
              values: ["none"]
            - key: liken.sh/gpu
              operator: NotIn
              values: ["absent"]
```

Both expressions must match, so either label keeps the pod off a node.
`NotIn` also matches a node that has no such label ([set-based
requirements](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#set-based-requirement)),
so a node with neither label gets a pod. On a node with no GPU, that
pod's claim matches no device, and the pod stays `Pending`.

On a cluster without `liken`, label each node with no GPU:

    kubectl label node node-1 liken.sh/gpu=absent

To run the pod on the node again, remove the label:

    kubectl label node node-1 liken.sh/gpu-

A node that is removed and registers again has a new `Node` without
the label, and you must label it again.

The old label, `media.liken.sh/gpu: none`, still works for a cluster
whose `liken` doesn't write `liken.sh/gpu` yet. A later release
removes it. Declare it in the node's `Machine`:

    spec:
      nodeLabels:
        media.liken.sh/gpu: none

A `Machine` accepts a key in a `liken.sh` subdomain from `liken`
2026.09.28-002 on. On an older release, label the node with `kubectl`:

    kubectl label node node-1 media.liken.sh/gpu=none

To undo this, remove the key from `spec.nodeLabels`, or run `kubectl
label` again with the key and a trailing `-` in place of `=none`.

A patch that sets a node affinity on this `DaemonSet` replaces the
base's list of terms, so copy both expressions into each term of your
patch.

## Read the player's full output

The playback pod runs `mpv` with `--quiet`, because `mpv` prints its
status line many times a second and each line goes to the pod log.
Warnings and errors still print. To read the full output of `mpv`, set
this environment variable on the operator:

```sh
kubectl set env deployment/media-operator MEDIA_PLAYER_VERBOSE=1
```

The variable removes `--quiet` and adds no other option. It takes
effect on the next `Play`, because only playback pods that the
operator creates after you set it read it. Read the log with
`kubectl logs <play>-playback -c player`. To turn the variable off:

```sh
kubectl set env deployment/media-operator MEDIA_PLAYER_VERBOSE-
```

## Remove the operator

Deleting a `Play` stops its run. Deleting a `Player` or a `Remote`
deletes its pods and claims through their `ownerReferences`. To remove
the operator itself:

    kubectl delete -n liken-system \
      -f https://liken.sh/media/deploy/rbac.yaml \
      -f https://liken.sh/media/deploy/operator.yaml \
      -f https://liken.sh/media/deploy/api.yaml \
      -f https://liken.sh/media/deploy/admission-policy.yaml \
      -f https://liken.sh/media/deploy/broker.yaml \
      -f https://liken.sh/media/deploy/capabilities.yaml
    kubectl delete -f https://liken.sh/media/deploy/api-authentication.yaml

`media-api` creates the `Secret` `media-api-ca`, the `ConfigMap`
`media-api-ca`, the `Lease` `media-api-signer`, and the
`ClusterTrustBundle`s of its signer while it runs, so the manifests do
not delete them. Delete them with:

    kubectl -n liken-system delete secret,configmap media-api-ca
    kubectl -n liken-system delete lease media-api-signer
    kubectl delete clustertrustbundles -l media.liken.sh/api-ca=true

Deleting a `Player`, a `Play`, or a `Remote` leaves the
`ServiceAccount` and the `RoleBinding` named `media-client` that the
operator created in its namespace. Delete them with
`kubectl -n <namespace> delete serviceaccount,rolebinding media-client`.

Deleting a CRD deletes every resource of that kind. Delete the
`*-crd.yaml` files only when every `Player`, `PlayerControl`, `Play`, `Remote`,
`Keymap`, and `MediaPreferences` in the cluster can be deleted with
them.
