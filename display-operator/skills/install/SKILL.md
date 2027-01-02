---
name: install
description: "Install display-operator on a liken cluster and confirm it publishes every monitor output as a device. Use when a cluster has no display devices yet, when running a development build, or when removing the operator."
---

This skill is the guide at https://liken.sh/display/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

This guide installs `display-operator` on a
[`liken`](https://liken.sh/docs/) cluster. At the end, every monitor
output on the cluster is a device a workload can claim.

You need:

* A `liken` cluster. The operator claims the graphics card through
  [Dynamic Resource Allocation (DRA)](https://kubernetes.io/docs/concepts/scheduling-eviction/dynamic-resource-allocation/),
  from the devices `liken`'s own driver publishes.
  [Devices](https://liken.sh/docs/reference/devices/) describes
  those.
* A machine in that cluster with a graphics card, with a monitor on
  a connector.
* `kubectl` with cluster-admin access, because the install creates
  cluster-scoped objects: the
  [`DeviceClasses`](https://kubernetes.io/docs/reference/kubernetes-api/resource/device-class-v1/)
  you create in step 2, the `ClusterRole`s and their bindings, the
  `Display` and `Layout` `CustomResourceDefinitions`, and a
  `ValidatingAdmissionPolicy`.
* Kubernetes 1.37 or later, which serves `PodCertificateRequest` and
  `ClusterTrustBundle` in `certificates.k8s.io/v1`. `display-api`
  signs the certificates of the capture pods and of its own clients
  through these APIs. On an older cluster, no capture pod gets a
  certificate, so the capture pods do not start and no capture works.
  The rest of the operator works without them.

## 1. Check that the card publishes

The machine with the monitors must publish its graphics card as a
device. Look for a `displayNode` attribute in that node's
`liken.sh` `ResourceSlice`:

    kubectl get resourceslice <node>-liken.sh -o yaml

If no device has `displayNode`, the operator's own claim cannot be
allocated and its pod stays `Pending`.
Check the machine's
[hardware inventory](https://liken.sh/docs/guides/troubleshoot/#the-hardware-inventory-looks-out-of-date).
On a GPU with DisplayPort CEC, look for a separate `-display` device
beside the render node and the `-cec` device. If an older claim
holds the whole GPU, [replace that claim](https://liken.sh/docs/guides/devices/#when-a-claim-does-not-schedule)
so the operator can share the render node.

## 2. The device classes

A `DeviceClass` is cluster-scoped, and you choose its name and
selectors, as you do for a `StorageClass`.

* The base provides `display-gpu`, `display-render`, and
  `display-i2c` in [`deviceclasses.yaml`](https://liken.sh/display/deploy/deviceclasses.yaml).
  The operator's pod claims the graphics card's card node, its render
  node, and its i2c buses through them. The `ResourceClaimTemplate` in
  [`operator.yaml`](https://liken.sh/display/deploy/operator.yaml) refers to them by name, so
  the operator can't start without them. Don't delete them. They
  select on device attributes and not on a vendor or product id, so
  they work on a fleet of different machines.
* You create the class that your workloads claim through, because its
  name and selector are a choice for your cluster. Start with
  `display-output`:

        apiVersion: resource.k8s.io/v1
        kind: DeviceClass
        metadata:
          name: display-output
        spec:
          selectors:
            - cel:
                expression: |
                  device.driver == "display.liken.sh" &&
                  has(device.attributes["display.liken.sh"].appId)

  The `appId` check limits the class to monitor outputs. The driver
  also publishes each panel's
  [control device](https://liken.sh/display/docs/reference/devices/#the-control-device),
  which has no `appId`, and a class without the check could allocate
  either one.

### Generic or specific

A class can match every monitor output or only some of them.
`display-output` above is generic, so each claim chooses its screen
with its own selector in
[Common Expression Language (CEL)](https://kubernetes.io/docs/reference/using-api/cel/).
A specific class contains the selector, so a claim names the class
and writes no CEL:

    apiVersion: resource.k8s.io/v1
    kind: DeviceClass
    metadata:
      name: lobby-screen
    spec:
      selectors:
        - cel:
            expression: |
              device.driver == "display.liken.sh" &&
              has(device.attributes["display.liken.sh"].appId) &&
              device.attributes["display.liken.sh"].connector == "HDMI-A-1"

Start with a generic class. Create a specific class when several
workloads repeat the same selector, or when the cluster, and not each
workload manifest, should choose the screen.

The example selects by `connector`, which every output publishes. It
keeps the `appId` check because the control device has a `connector`
attribute too. A class that selects by a monitor attribute, such as
`model`, must check the attribute with `has()` first, as
[Put a window on a screen](https://liken.sh/display/docs/guides/claim/) shows, because a
connector with no signal doesn't publish monitor attributes, and a
selector that reads a missing attribute makes the whole allocation
fail.

## 3. Apply the manifests

This site serves the repository's [`deploy/`](https://liken.sh/display/deploy/kustomization.yaml)
directory as raw YAML, so the install needs no clone. Apply every
file except `api-authentication.yaml` into `liken-system`:

    kubectl apply -n liken-system \
      -f https://liken.sh/display/deploy/displays.yaml \
      -f https://liken.sh/display/deploy/layouts.yaml \
      -f https://liken.sh/display/deploy/deviceclasses.yaml \
      -f https://liken.sh/display/deploy/rbac.yaml \
      -f https://liken.sh/display/deploy/operator.yaml \
      -f https://liken.sh/display/deploy/capture.yaml \
      -f https://liken.sh/display/deploy/api.yaml \
      -f https://liken.sh/display/deploy/admission-policy.yaml \
      -f https://liken.sh/display/deploy/client-role.yaml

Then apply `api-authentication.yaml` with no `-n`. It binds a `Role`
in `kube-system`, and `kubectl` refuses an object in another
namespace than the one `-n` gives:

    kubectl apply -f https://liken.sh/display/deploy/api-authentication.yaml

Pods in any namespace can claim a screen, so the `display-operator`
`ClusterRole` in `rbac.yaml` grants `get` and `list` on `ResourceClaim`s
in all namespaces. The operator gets a claim to read its allocation
when the kubelet asks it to prepare the claim. It lists claims to
place windows and to check which screens are in use before restarting
the compositor. It reads claims on demand and needs no `watch`
permission on them.

`api.yaml` contains the `display-api` `Deployment`, its `Service`, and
its RBAC. `display-api` runs once for the cluster and serves the
routes in the [API reference](https://liken.sh/display/docs/reference/api/).

`capture.yaml` has the `display-capture` `DaemonSet`, which runs a
capture pod on each node where the operator runs. A capture pod
receives the frames of the node's screens from the compositor and
encodes them for `display-api`. The kubelet gets a certificate for
each capture pod from `display-api`'s signer, `display.liken.sh/api`,
and starts the pod only when it has the certificate. So a capture pod
stays in `ContainerCreating` until `display-api` runs, and the
operator's own pod does not wait for it.

`admission-policy.yaml` has the `ValidatingAdmissionPolicy`
`display-api-certificate-requests`, which allows a certificate
request only from the kubelet of the node that it names, and
`display-api-trust-bundles`, which allows `display-api` to delete only
the `ClusterTrustBundle`s of its own signer. It also has their
bindings, and
`client-role.yaml` has the `ClusterRole` `display-api-client`.
[The API's certificates](#the-apis-certificates) describes them.

If your cluster needs no capture API, leave out `capture.yaml`,
`api.yaml`, `admission-policy.yaml`, `client-role.yaml`, and
`api-authentication.yaml`.

`displays.yaml` is the `Display` `CustomResourceDefinition`. The
operator creates a [`Display`](https://liken.sh/display/docs/reference/displays/) for every
monitor it probes, and it cannot do that on a cluster that does not
have the kind.

`layouts.yaml` is the `Layout` `CustomResourceDefinition`. A
[`Layout`](https://liken.sh/display/docs/reference/layouts/) divides a screen into regions,
as the [layout guide](https://liken.sh/display/docs/guides/layout/) shows. The operator
reads the `Layout` that a `Display` names in `spec.layout`, and
watches `Layout` objects for changes.

The `-n` flag puts the `ServiceAccount` and the `DaemonSet` in
`liken-system`, which every `liken` cluster has. The subject of the
`ClusterRoleBinding` is a `ServiceAccount` in that namespace, so the
operator works only there. The `-n` flag doesn't affect the
cluster-scoped `DeviceClass` and `CustomResourceDefinition` objects.

For GitOps, point a `Kustomization` at your own classes and at the
same URLs. `kustomize` accepts a raw YAML URL as a resource:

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
      - https://liken.sh/display/deploy/displays.yaml
      - https://liken.sh/display/deploy/layouts.yaml
      - https://liken.sh/display/deploy/deviceclasses.yaml
      - https://liken.sh/display/deploy/rbac.yaml
      - https://liken.sh/display/deploy/operator.yaml
      - https://liken.sh/display/deploy/capture.yaml
      - https://liken.sh/display/deploy/api.yaml
      - https://liken.sh/display/deploy/api-authentication.yaml
      - https://liken.sh/display/deploy/admission-policy.yaml
      - https://liken.sh/display/deploy/client-role.yaml

The transformer sets `liken-system` only on objects that have no
namespace, so the `RoleBinding` in `api-authentication.yaml` stays in
`kube-system`. A top-level `namespace:` field would move it, and
`display-api` could not read the cluster's client certificate
authority.

A clone works too: `kubectl apply -k display-operator/deploy/` from the
repository applies the same base through
[`deploy/kustomization.yaml`](https://liken.sh/display/deploy/kustomization.yaml).

## 4. Watch the operator find the screens

The operator runs as a `DaemonSet`, so you don't name the machine
with the monitors. Each pod claims the graphics card on its own node.
On a node with no graphics card, the claim finds no device. `liken`
labels such a node, and it gets no pod. On a cluster without `liken`,
the pod stays `Pending`, which uses no resources, until you [keep the
pods off nodes with no graphics
card](#keep-the-pods-off-nodes-with-no-graphics-card).

    kubectl -n liken-system get pods -o wide

On the machine with the card, the pod's log lists each monitor it
found:

    kubectl -n liken-system logs ds/display-operator
    display.liken.sh: operating the monitors on node-1
    display.liken.sh: HDMI-A-1 has gsm-7716-lg-hdr-wqhd

## 5. See the devices

The operator publishes a device for each connector on the card, in
a `ResourceSlice` named `<node>-display.liken.sh`:

    kubectl get resourceslice <node>-display.liken.sh -o yaml

The operator watches this slice by name. Its `ClusterRole` grants
`list` and `watch` on `resourceslices` across the cluster because the
name differs on each node. If you upgrade only the image and keep
an older role, the watch retries and the operator reads the slice
by name on each pass. Apply the matching manifests to enable the
watch.

A connector with a monitor has the monitor's attributes. A
connector with no monitor is published too, with a `disconnected`
taint, so a claim on it is not allocated until a monitor connects.
[Devices](https://liken.sh/display/docs/reference/devices/) describes every attribute.

The operator also creates a `Display` for each monitor. A `Display`
is cluster-scoped. It reports the panel's controls, and you declare
values such as its brightness, input, and mode in its `spec`:

    kubectl get displays

[Displays](https://liken.sh/display/docs/reference/displays/) describes the resource.

Now [put a window on a screen](https://liken.sh/display/docs/guides/claim/).

## The API's certificates

`display-api` is a signer for `PodCertificateRequest`s, with the
signer name `display.liken.sh/api`. It keeps its CA in the `Secret`
`display-api-ca`, and publishes the CA as a `ClusterTrustBundle` with
the label `display.liken.sh/api-ca: "true"`. The signer signs these
leaves:

* **A capture pod.** The leaf names only the capture pod's node, as
  `<node>.display-capture`. The signer takes the node from the
  request, and the admission policy below allows that request only
  from the kubelet of that node. `display-api` connects to a capture
  pod by the pod's IP address with the TLS server name
  `<node>.display-capture`, so the handshake with a capture pod of
  another node fails.
  The capture pod accepts a connection only from `display-api`'s
  leaf.
* **`display-api` itself.** Each replica reads the CA from the
  `Secret` and signs its own leaf in memory, because the kubelet
  cannot get a certificate for a pod from a signer that does not run
  yet. The leaf names the `Service` `display-api` and `localhost`.
  The replica serves it to each caller of the `Service` and presents
  it to each capture pod. The signer denies a request from a pod of
  `display-api`'s own `ServiceAccount` with the reason
  `SignedInMemory`.
* **A client pod.** A pod whose `ServiceAccount` is bound to the
  `ClusterRole` `display-api-client` can get a leaf that names its
  `ServiceAccount`, and call `display-api` with that leaf in place of
  a token. The
  [API reference](https://liken.sh/display/docs/reference/api/#leaf-of-a-signer) describes
  how the API identifies it.

The `ValidatingAdmissionPolicy` `display-api-certificate-requests`
allows a request for the signer only from the kubelet of the node
that the request names. Without it, a principal that may create
`PodCertificateRequest`s could ask for the leaf of another node's
capture pod.

`display-api` accepts TLS 1.3 only, with the hybrid post-quantum key
exchange groups only, and its CA signs with ML-DSA-87. These
environment variables of the `display-api` `Deployment` change that:

| Variable | Default | Values |
|---|---|---|
| `TLS_MIN_VERSION` | `1.3` | `1.3`, `1.2` |
| `TLS_KEY_EXCHANGE_GROUPS` | `X25519MLKEM768,SecP256r1MLKEM768,SecP384r1MLKEM1024` | those, `x25519`, `secp256r1`, `secp384r1`, `secp521r1` |
| `CA_KEY_TYPE` | `ML-DSA-87` | `ML-DSA-87`, `ECDSAP384` |
| `CA_LIFETIME` | `2160h` (90 days) | at least 3 times `CERTIFICATE_LIFETIME` |
| `CERTIFICATE_LIFETIME` | `168h` (7 days) | from `1h` to `2184h` |
| `BUNDLE_PROPAGATION` | `10m` | the wait after a new CA is published and before it signs |

`TLS_MIN_VERSION` and `TLS_KEY_EXCHANGE_GROUPS` apply to the clients of
`display-api`. The connection from `display-api` to a capture pod always
uses TLS 1.3 with the hybrid groups. When you change
`CERTIFICATE_LIFETIME`, also change `maxExpirationSeconds` in the
`podCertificate` volume of `capture.yaml` to the same time in
seconds. The API server sets an absent `maxExpirationSeconds` to
86400, so without the change each leaf lasts 24 hours.

A `curl`, browser, or Prometheus with no ML-KEM fails its handshake,
and `display_tls_handshake_failures_total` counts it. Add a classical
group such as `x25519` to `TLS_KEY_EXCHANGE_GROUPS` for such a client.
TLS 1.2 has no hybrid group, so `display-api` refuses to start with
`TLS_MIN_VERSION=1.2` and no classical group. A `curl` whose OpenSSL
is older than 3.5 cannot verify an ML-DSA chain, so set `CA_KEY_TYPE`
to `ECDSAP384` for it. A change of `CA_KEY_TYPE` starts a rotation of
the CA.

`curl`, Python, and other clients that use OpenSSL cannot present a
pod's leaf from an ML-DSA CA to `display-api`, even with OpenSSL 3.5 or
newer. Go 1.27 leaves ML-DSA out of the `signature_algorithms_cert`
list of its `CertificateRequest` on purpose
([go.dev/issue/82536](https://go.dev/issue/82536)), so the client
sends no certificate and `display-api` answers 401. Set `CA_KEY_TYPE` to
`ECDSAP384` for such a client, or have it send a bearer token.

Only the replica that holds the `Lease` `display-api-signer` mints
the CA and signs requests. A replica that loses the `Lease`, for
example while the API server is unreachable, stops signing and
competes for the `Lease` again. It keeps serving, so the captures in
progress continue. On a new cluster, no replica has a leaf
until that replica has minted the CA, and `/readyz` of each replica
answers 503 until then. To rotate the CA, delete the `Secret`
`display-api-ca`.

When the CA's key is compromised, set the annotation
`display.liken.sh/compromised` on that `Secret`. `display-api` then
mints a new CA and removes every old CA from the bundles. It deletes
each capture pod that was created before the compromise, and the
`DaemonSet` creates each one again with a leaf of the new CA. It also
posts the `Event` `CACompromiseRestartPods` on the `Secret`, because
a client pod in another namespace still has a leaf of the old CA.
Delete each such pod. [Troubleshoot](https://liken.sh/display/docs/guides/troubleshoot/)
lists each `Event` that the signer posts.

A release of `display-operator` before the signer kept its CA in the
`Secret` `display-api-tls` and the capture container's leaf in the
`Secret` `display-capture-server`. The replica that holds the `Lease`
deletes `display-capture-server`, and deletes `display-api-tls` when
that `Secret` contains `ca.key`. It watches both `Secret`s and deletes
each one again if it reappears.

A `display-api-tls` that you supplied, such as one from cert-manager,
has no `ca.key`, so `display-api` does not delete it. `display-api` no
longer reads it, because the API signs its own leaf. Delete it when
you no longer need it:

    kubectl -n liken-system delete secret display-api-tls

The older release published its CA in the `ConfigMap`
`display-api-ca`. So the replica that holds the `Lease` also writes
the signer's CAs into that `ConfigMap`, for a `kubectl liken display`
plugin or a `media-api` of the older release. It writes the
`ConfigMap` again when someone deletes or edits it.

## Keep the pods off nodes with no graphics card

The `display-operator` and `display-capture` `DaemonSet`s make no pod
on a node labeled `liken.sh/display: absent`. `liken` labels every
`Node` `liken.sh/display: present` or `liken.sh/display: absent` from
the hardware that it finds, so on `liken` you need no step. A
`Machine` can't declare a label that starts with `liken.sh/`. When a
label changes, the
[`DaemonSet`](https://kubernetes.io/docs/concepts/workloads/controllers/daemonset/)
controller deletes or creates the pods on that node to match.

Both `DaemonSet`s in the base have this node affinity, so you need no
patch:

```yaml
affinity:
  nodeAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      nodeSelectorTerms:
        - matchExpressions:
            - key: display.liken.sh/display
              operator: NotIn
              values: ["none"]
            - key: liken.sh/display
              operator: NotIn
              values: ["absent"]
```

Both expressions must match, so either label keeps the pods off a
node. `NotIn` also matches a node that has no such label ([set-based
requirements](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#set-based-requirement)),
so a node with neither label gets the pods. On a node with no graphics
card, their claims match no device, and the pods stay `Pending`.

On a cluster without `liken`, label each node with no graphics card:

    kubectl label node node-1 liken.sh/display=absent

To run the pods on the node again, remove the label:

    kubectl label node node-1 liken.sh/display-

A node that is removed and registers again has a new `Node` without
the label, and you must label it again.

The old label, `display.liken.sh/display: none`, still works for a
cluster whose `liken` doesn't write `liken.sh/display` yet. A later
release removes it. Declare it in the node's `Machine`:

    spec:
      nodeLabels:
        display.liken.sh/display: none

A `Machine` accepts a key in a `liken.sh` subdomain from `liken`
2026.09.28-002 on. On an older release, label the node with `kubectl`:

    kubectl label node node-1 display.liken.sh/display=none

To undo this, remove the key from `spec.nodeLabels`, or run `kubectl
label` again with the key and a trailing `-` in place of `=none`.

A patch that sets a node affinity on either `DaemonSet` replaces the
base's list of terms, so copy both expressions into each term of your
patch.

## Running a development build

A push to `main` that changes the operator publishes a development
build of it. Its version is the most recent release tag with a suffix.
For example, `2026.09.03-007-dev-003-abcdef01` is three commits after
release `2026.09.03-007`, at commit `abcdef01`. Every image of the
operator has the same version, and `:latest` is still the most recent
release.

A development build has no git tag. Pin the manifests to the full
commit sha, and pin each image to the version:

```yaml
resources:
  - https://github.com/liken-sh/liken//display-operator/deploy?ref=<full 40-character sha>
images:
  - name: ghcr.io/liken-sh/display-operator
    newTag: 2026.09.03-007-dev-003-abcdef01
  - name: ghcr.io/liken-sh/display-capture
    newTag: 2026.09.03-007-dev-003-abcdef01
  - name: ghcr.io/liken-sh/display-api
    newTag: 2026.09.03-007-dev-003-abcdef01
```

The operator `DaemonSet` runs `display-operator`, the
`display-capture` `DaemonSet` runs `display-capture`, and the
`display-api` `Deployment` runs `display-api`. Pin each of
them to the same version, because an image that you don't pin stays on
`:latest`.

A git fetch by sha needs all 40 characters, not the 8 in the version.
The summary of the CI run for that commit shows the full sha and the
version.

The same build publishes the manifests as the OCI artifact
`oci://ghcr.io/liken-sh/display-operator-deploy:<version>`, with each
image of the operator set to that version. A Flux `OCIRepository`
can pull that artifact by version, with no sha.

A Flux `Kustomization` that applies the base must not set
`targetNamespace`, because Flux sets that namespace on every object,
as a top-level `namespace:` field does. The `RoleBinding` in
`api-authentication.yaml` must stay in `kube-system`, where the
built-in `Role` that it binds is.

## Remove the operator

Delete the manifests. Then delete the slice on each node that
published one:

    kubectl delete -n liken-system \
      -f https://liken.sh/display/deploy/api.yaml \
      -f https://liken.sh/display/deploy/capture.yaml \
      -f https://liken.sh/display/deploy/rbac.yaml \
      -f https://liken.sh/display/deploy/operator.yaml \
      -f https://liken.sh/display/deploy/admission-policy.yaml \
      -f https://liken.sh/display/deploy/client-role.yaml
    kubectl delete -f https://liken.sh/display/deploy/api-authentication.yaml
    kubectl delete resourceslice <node>-display.liken.sh

The CA of the API stays after you delete the `Deployment`. Delete the
`Secret` and the `ConfigMap` `display-api-ca` and the `Lease`
`display-api-signer` in `liken-system`, and the CA's
`ClusterTrustBundle`s:

    kubectl -n liken-system delete secret,configmap display-api-ca
    kubectl -n liken-system delete lease display-api-signer
    kubectl delete clustertrustbundles \
      --field-selector spec.signerName=display.liken.sh/api \
      -l display.liken.sh/api-ca=true

The operator never deletes its slice, because when a device leaves
the slice while a claim still refers to it, the kubelet can't finish
the prepare call for that claim. So the operator taints a device that
is gone and keeps it in the slice, and the slice stays after every pod
is gone. Delete the device classes yourself too, once nothing claims
through them.

**Deleting the `Display` CRD deletes every `Display`**, including the
brightness that an active override captured, so a panel that the
override turned dark has no saved value to restore. Remove every
override, and check that each panel shows what you expect, before you
delete `displays.yaml`.

Deleting `layouts.yaml` deletes every `Layout` and the arrangements
in them. Delete it after the last screen that uses a `Layout` no
longer needs one.
