---
name: install
description: "Install mqtt-operator, its Broker and Bridge resource definitions, the mqtt-client ClusterRole, and the admission policy of its signer, choose its CA and certificate settings, and pin a development build. Use when a cluster needs MQTT brokers or MQTT client certificates, when changing the CA key type or a certificate lifetime, when running a development build, or when removing the operator."
---

This skill is the guide at https://liken.sh/mqtt/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

This guide installs `mqtt-operator` on a Kubernetes cluster. At the
end, you can declare a `Broker`, and pods can get client certificates
from the signer `mqtt.liken.sh/client`.

You need:

* Kubernetes 1.37 or newer. The operator signs certificates through
  the `PodCertificateRequest` API and publishes its CA as a
  `ClusterTrustBundle`, and both are generally available from 1.37 on.
  A [`liken`](https://liken.sh/docs/) cluster runs Kubernetes 1.37.
* `kubectl` with cluster-admin access, because the install creates
  cluster-scoped objects: the `Broker` and `Bridge`
  `CustomResourceDefinition`s,
  `ClusterRole`s, and a `ValidatingAdmissionPolicy`.

## What runs

The operator is one `Deployment` named `mqtt-operator` in
`liken-system`, with one replica. Only the copy of the operator that
holds the `Lease` named `mqtt-operator` acts, so a rollout does not
start two copies that act at the same time. To see which pod leads,
run `kubectl -n liken-system get lease mqtt-operator`.

The operator runs a Mosquitto `StatefulSet` for each managed `Broker`,
in the `Broker`'s namespace. Each broker's pod also runs a second
container, `reloader`, from the same Mosquitto image. It tells
Mosquitto to read its certificate and its bridges again when they
change.

## The files

This site serves the repository's [`deploy/`](https://liken.sh/mqtt/deploy/kustomization.yaml)
directory as raw YAML, so the install needs no clone. The base
contains these files:

* [`brokers-crd.yaml`](https://liken.sh/mqtt/deploy/brokers-crd.yaml), the `Broker`
  `CustomResourceDefinition`.
* [`bridges-crd.yaml`](https://liken.sh/mqtt/deploy/bridges-crd.yaml), the `Bridge`
  `CustomResourceDefinition`.
* `rbac.yaml`, the operator's `ServiceAccount`, its `ClusterRole` and
  `ClusterRoleBinding`, and a `Role` and `RoleBinding` in
  `liken-system` for the CA's `Secret` and the `Lease`.
* [`client-role.yaml`](https://liken.sh/mqtt/deploy/client-role.yaml), the `ClusterRole`
  `mqtt-client`. A `ServiceAccount` that is bound to it may get a
  certificate from the signer.
* `admission-policy.yaml`, two `ValidatingAdmissionPolicy` objects
  with their bindings. `mqtt-client-certificate-requests` allows a
  `PodCertificateRequest` for the signer only from the kubelet of the
  node that the request names.
  [Client certificates](https://liken.sh/mqtt/docs/concepts/client-certificates/#who-may-get-a-certificate)
  says why. `mqtt-operator-trust-bundles` allows the operator to
  delete only the `ClusterTrustBundle`s that it creates.
* `operator.yaml`, the operator's `Deployment`.

## Apply the manifests

The image tag in `operator.yaml` is `latest`, which is the most recent
release. Until the operator's first release, `latest` does not exist,
so install a development build instead, as
[Run a development build](#run-a-development-build) shows.

Apply every file into `liken-system`:

    kubectl apply -n liken-system \
      -f https://liken.sh/mqtt/deploy/brokers-crd.yaml \
      -f https://liken.sh/mqtt/deploy/bridges-crd.yaml \
      -f https://liken.sh/mqtt/deploy/rbac.yaml \
      -f https://liken.sh/mqtt/deploy/client-role.yaml \
      -f https://liken.sh/mqtt/deploy/admission-policy.yaml \
      -f https://liken.sh/mqtt/deploy/operator.yaml

The `-n` flag puts the `ServiceAccount`, the `Role`, and the
`Deployment` in `liken-system`. The subject of the
`ClusterRoleBinding` is a `ServiceAccount` in that namespace, so the
operator works only there. The flag does not affect the cluster-scoped
objects.

For GitOps, point a `Kustomization` at the same URLs. `kustomize`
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
      - https://liken.sh/mqtt/deploy/brokers-crd.yaml
      - https://liken.sh/mqtt/deploy/bridges-crd.yaml
      - https://liken.sh/mqtt/deploy/rbac.yaml
      - https://liken.sh/mqtt/deploy/client-role.yaml
      - https://liken.sh/mqtt/deploy/admission-policy.yaml
      - https://liken.sh/mqtt/deploy/operator.yaml

The transformer sets `liken-system` only on objects that have no
namespace. A clone works too: `kubectl apply -k mqtt-operator/deploy/`
from the repository applies the same base through
[`deploy/kustomization.yaml`](https://liken.sh/mqtt/deploy/kustomization.yaml).

Watch the operator start:

    kubectl -n liken-system rollout status deployment/mqtt-operator

When the operator first leads, it creates the CA in the `Secret`
`mqtt-client-ca` in `liken-system`, and publishes the CA's
certificate as a `ClusterTrustBundle`:

    kubectl get clustertrustbundles -l mqtt.liken.sh/client-ca=true

Now [declare a broker](https://liken.sh/mqtt/docs/guides/declare-a-broker/).

## The settings

The operator reads its settings from environment variables in
`operator.yaml`. It refuses to start with a value it cannot use, and
its log names the variable. Change a setting with a patch of the
`Deployment` in your kustomization.

| Variable | Default | What it sets |
| --- | --- | --- |
| `MOSQUITTO_IMAGE` | `eclipse-mosquitto:2.1.4-alpine` | The image that each managed broker runs, unless its `Broker` sets `spec.image`. Its OpenSSL must be 3.5 or newer to offer the post-quantum hybrid key exchange. |
| `CA_KEY_TYPE` | `ECDSAP384` | The key type of the CA: `ECDSAP384` or `ML-DSA-87`. A change starts a rotation to a CA of the new type. |
| `CA_LIFETIME` | `2160h` | The lifetime of the CA. The operator starts a rotation at two thirds of it. It must be at least 3 times `CERTIFICATE_LIFETIME`. |
| `CERTIFICATE_LIFETIME` | `168h` | The longest lifetime of a pod's certificate. The API server accepts from `1h` to `2184h`. |
| `BUNDLE_PROPAGATION` | `10m` | How long a rotation waits before it signs from a new CA. The wait starts when the operator's watch first shows the new CA's `ClusterTrustBundle`. |

The kubelet renews a certificate at two thirds of its lifetime. So
with the default of `168h`, the brokers and the clients keep working
through an outage of the operator of up to a third of that time,
about 56 hours.

The CA's key type is P-384 by default, and not the post-quantum
ML-DSA-87, because a Go client cannot connect to a broker under an
ML-DSA-87 CA. Go's `crypto/tls` does not offer the ML-DSA signature
algorithms, and the broker's OpenSSL refuses to present a certificate
chain with a signature algorithm that the client did not offer. This
was tested on 2026-12-04 against `eclipse-mosquitto:2.1.4-alpine`,
with OpenSSL 3.5.9. Set `ML-DSA-87` only when every client of every
managed broker uses OpenSSL 3.5 or newer.

## Who can read the CA's key

The CA's key is in the `Secret` `mqtt-client-ca` in `liken-system`.
Each principal that can read `Secret`s in `liken-system` can read the
key, and can sign a certificate that each managed broker accepts.
Grant that access only to the people and programs that you trust with
every broker.

The operator itself can read and write each `Secret` in the cluster,
and read each `ConfigMap`. It reads the credentials and the CA of an
external `Broker` by the names that the `Broker` gives, it watches the
`Secret`s with the label `mqtt.liken.sh/broker`, and it writes the
`Secret` `<broker>-bridges` of each managed `Broker`. RBAC cannot limit
a rule to those names or to a label. The operator uses a credentials
`Secret` only when the `Secret`'s label `mqtt.liken.sh/broker` names
the `Broker`, so a person who may create a `Broker` or a `Bridge` but
not read a `Secret` cannot send that `Secret` to an address of their
choice.

RBAC cannot select objects by label, so the operator's rules on the
objects of a managed broker cover every object of each kind in the
cluster. The operator can patch and delete each `ServiceAccount`,
`ConfigMap`, `Service`, `Secret`, `StatefulSet`, `RoleBinding`, and
`ClusterTrustBundle`, and it can delete each `Deployment`, because an
earlier release ran each broker as a `Deployment`. It changes and
deletes only the objects that a `Broker` owns, the bundles of its own
signer, and the bundles with the label
`app.kubernetes.io/managed-by=mqtt-operator` that publish the CA of an
external `Broker`. The `ValidatingAdmissionPolicy`
`mqtt-operator-trust-bundles` enforces this limit on `delete`. It
allows the `ServiceAccount` `mqtt-operator`, in any namespace, to
delete only a `ClusterTrustBundle` of the signer `mqtt.liken.sh/client`
with the label `mqtt.liken.sh/client-ca: "true"`, or a bundle with no
signer, with the label `app.kubernetes.io/managed-by: mqtt-operator`,
and a name that starts with `mqtt.liken.sh.`.

## Run a development build

A push to `main` that changes the operator publishes a development
build. Its version is the most recent release tag with a suffix, such
as `2026.12.04-001-dev-003-abcdef01`. Read the version in the summary
of the CI run for that commit. A development build does not move
`:latest`.

The build publishes the manifests as the OCI artifact
`oci://ghcr.io/liken-sh/mqtt-operator-deploy:<version>`, with the
operator's image set to that version. Check that the artifact exists
before you pin it:

    docker buildx imagetools inspect --raw ghcr.io/liken-sh/mqtt-operator-deploy:<version>

A Flux `OCIRepository` pulls the artifact by its version:

```yaml
apiVersion: source.toolkit.fluxcd.io/v1
kind: OCIRepository
metadata:
  name: mqtt-operator
  namespace: flux-system
spec:
  interval: 1h
  url: oci://ghcr.io/liken-sh/mqtt-operator-deploy
  ref:
    tag: <version>
```

A release pins the same way, with the release's version as the tag.

Without Flux, pin the image in your kustomization with an `images`
entry:

```yaml
images:
  - name: ghcr.io/liken-sh/mqtt-operator
    newTag: <version>
```

A new operator image does not replace the brokers' pods, so the
brokers' clients stay connected and keep their retained messages. A
broker's pod is replaced when a release changes what the pod runs:
the Mosquitto image in `MOSQUITTO_IMAGE`, Mosquitto's configuration,
or the reloader's script. A change of `MOSQUITTO_IMAGE` does not
replace the pod of a `Broker` that sets `spec.image`.

An earlier release ran each managed broker as a `Deployment`. The
first release that runs it as a `StatefulSet` deletes the
`Deployment`, waits until its pod has stopped, and then creates the
`StatefulSet`, so two brokers never run at once. Each broker is down
from the stop of its old pod until its new pod is ready, once, and its
`Available` condition has the reason `PreviousPodStopping` while the
old pod stops.

## Remove the operator

Delete each `Bridge` and each `Broker` first. Kubernetes then deletes
the objects of each managed broker, because each one has an owner
reference to its `Broker`. The operator deletes the
`ClusterTrustBundle` of each external `Broker`.

    kubectl delete bridges --all --all-namespaces
    kubectl delete brokers --all --all-namespaces

The claim `data-<broker>-0` of each `Broker` that had `spec.storage`
stays, with the broker's retained messages. Delete it when you no
longer need them.

Then delete the manifests:

    kubectl delete -n liken-system \
      -f https://liken.sh/mqtt/deploy/operator.yaml \
      -f https://liken.sh/mqtt/deploy/admission-policy.yaml \
      -f https://liken.sh/mqtt/deploy/client-role.yaml \
      -f https://liken.sh/mqtt/deploy/rbac.yaml \
      -f https://liken.sh/mqtt/deploy/bridges-crd.yaml \
      -f https://liken.sh/mqtt/deploy/brokers-crd.yaml

The operator creates some objects itself, so they stay after you
delete the manifests. Delete them by hand:

    kubectl -n liken-system delete secret mqtt-client-ca
    kubectl -n liken-system delete lease mqtt-operator
    kubectl delete clustertrustbundles -l mqtt.liken.sh/client-ca=true

A client pod that still mounts a certificate from the signer keeps its
certificate until it expires, and the kubelet cannot renew it. Delete
the `RoleBinding`s to `mqtt-client` that you created for your clients.
