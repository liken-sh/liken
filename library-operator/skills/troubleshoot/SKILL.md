---
name: troubleshoot
description: "Find why a pod with a Corrosion agent waits for its gossip certificate, why the signer or the admission policy refused a certificate request, why a Catalog reports GossipSecured False with CertificatesUnavailable, CertificateDenied, CertificatePending, or Switching, and why a switch of spec.gossip.mode does not finish. Use when a catalog copy, a progress copy, a screen, or a library Job stays in ContainerCreating or Init with a FailedMount Event for a gossip-certificate volume, when a GossipCertificateDenied or GossipCertificateFailed Event appears, or when the GOSSIP column of kubectl get catalogs stays Permissive."
---

This skill is the guide at https://liken.sh/library/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot gossip certificates and switches

Each pod that runs a Corrosion agent in a namespace in `MutualTLS` or
`Permissive` gets a certificate from `library-operator` before its
containers start
([how gossip is secured](https://liken.sh/library/docs/guides/catalog/#how-gossip-is-secured)).
Start from the `Catalog` of the namespace. Its condition
`GossipSecured` gives the first problem that applies:

    kubectl -n media get catalog media -o jsonpath='{range .status.conditions[?(@.type=="GossipSecured")]}{.reason}: {.message}{"\n"}{end}'

Each section below starts from one reason or symptom.

## A pod that waits for its certificate

A pod with an agent starts none of its containers until the kubelet
has written the pod's certificate and the CA into its volumes. While
it waits, `kubectl get pods` shows the pod as `ContainerCreating`, or
as `Init:0/1` for a pod whose agent is a native sidecar. The kubelet
posts a `FailedMount` `Warning` `Event` on the pod that names the
volume: `gossip-certificate-catalog`, `gossip-certificate-progress`, or
`gossip-trust`.

    kubectl -n media describe pod media-catalog-0
    kubectl -n media get podcertificaterequests

A pod waits in these cases:

- **The operator is not running, or no copy leads.** The kubelet tries
  the mount again after a backoff of up to 2 minutes, so a pod starts
  up to 2 minutes after the operator signs its request. Check the
  operator's pod and its log:

      kubectl -n liken-system get pods -l app=library-operator
      kubectl -n liken-system logs deploy/library-operator

- **The request is pending for more than 2 minutes.** The `Catalog`
  reports `GossipSecured` as `False` with the reason
  `CertificatePending`. The same reason shows when a member's
  certificate expires in less than a sixth of its lifetime, because
  the kubelet has not received a new one. The signer records the start
  and the end of each certificate on the pod, in the annotations
  `library.liken.sh/gossip-certificate-not-before-<store>` and
  `library.liken.sh/gossip-certificate-not-after-<store>`, where
  `<store>` is `catalog` or `progress`. A pending pod whose annotations
  show a certificate for each of its stores waits on something else.
  Check the operator's log for the request's name.
- **The `gossip-trust` volume is empty.** The kubelet fills it from
  the `ClusterTrustBundle`s with the label
  `app.kubernetes.io/name: library-gossip-ca`. The operator publishes
  the first one when it mints the CA, so a pod waits on this volume
  only until the operator's first pass after the install.

      kubectl get clustertrustbundles -l app.kubernetes.io/name=library-gossip-ca

- **The signer refused the request.** See the next section.

## A denied request

The signer denies a request only for a pod that it has read from the
API server and that does not qualify. A denied or failed request is
final, because the API server allows one status write and the kubelet
does not ask again. So the pod does not get that certificate for as
long as it lives. The operator does not delete it, because a denial
with a cause that is still there would repeat for the new pod.

The operator posts a `GossipCertificateDenied` or
`GossipCertificateFailed` `Warning` `Event` on the pod, whose message
names the request. On a member pod it also records the reason and the
time in the annotation
`library.liken.sh/gossip-certificate-refused-catalog` or
`library.liken.sh/gossip-certificate-refused-progress`, and the
`Catalog` reports `GossipSecured` as `False` with the reason
`CertificateDenied` and the pod's name. After a `WrongNode` denial it
records nothing on the pod, because another node sent that request and
the pod's own certificate is not affected.

Fix the cause from the table below, and then delete the pod, so its
owner creates a new one that asks again:

    kubectl -n media get pods -o custom-columns=NAME:.metadata.name,CATALOG:.metadata.annotations.library\.liken\.sh/gossip-certificate-refused-catalog,PROGRESS:.metadata.annotations.library\.liken\.sh/gossip-certificate-refused-progress
    kubectl -n media delete pod <pod>

The API server deletes the request 15 minutes after its creation, so
the `Event` and the annotation are the record.

    kubectl -n media get events --field-selector reason=GossipCertificateDenied
    kubectl -n media get events --field-selector reason=GossipCertificateFailed

The reason of the request's `Denied` or `Failed` condition says why:

| Reason | Meaning |
|---|---|
| `PodNotMember` | The pod is not a member of the store that the request names. A member has the label `library.liken.sh/catalog=member` or `library.liken.sh/progress=member` and a `podCertificate` volume for that store, and only the operator creates such pods. |
| `UnknownStore` | The request's `library.liken.sh/store` annotation names no store, or a store other than `catalog` and `progress`. |
| `WrongNode` | The pod does not run on the node that the request names. |
| `PodGone` | The pod does not exist, or it is being deleted. |
| `SigningFailed` | The operator could not sign the certificate. Its log line gives the cause. |

The admission policy `library-gossip-certificate-requests` refuses a
request for this signer from any principal other than the kubelet of
the node that the request names. A request that it refuses is never
created, so it posts no `Event` of the operator. The API server
returns the policy's message to the sender, which names the node and
the username. A kubelet's refused request shows in its `FailedMount`
`Event`, and a request sent with `kubectl` shows the message in the
terminal.

## CertificatesUnavailable

The cluster does not serve `podcertificaterequests` in
`certificates.k8s.io/v1`. Kubernetes serves it from release 1.37. The
operator retries its list after a backoff, and each namespace stays in
`Plaintext` until the list succeeds. A failed list never moves a
namespace back to `Plaintext`. Check whether the API server serves the
kind:

    kubectl api-resources --api-group=certificates.k8s.io

Upgrade the cluster to a release that serves `PodCertificateRequest`
and `ClusterTrustBundle`. Until then, each namespace gossips in
plaintext. When the list succeeds, each namespace whose `Catalog` asks
for `MutualTLS` starts its switch. Set
[`Plaintext`](https://liken.sh/library/docs/guides/catalog/#choosing-plaintext) on a `Catalog`
whose namespace should stay in plaintext after the upgrade.

## A switch that does not finish

During a switch of `spec.gossip.mode`, `status.gossip.mode` is
`Permissive`, and `GossipSecured` is `False` with the reason
`Switching`. Its message names the step, the direction, and the
members that are left. List each member with its mode:

    kubectl -n media get pods -l library.liken.sh/catalog=member -L library.liken.sh/gossip-mode
    kubectl -n media get pods -l library.liken.sh/progress=member -L library.liken.sh/gossip-mode

A member with no value in the `GOSSIP-MODE` column comes from an
operator that has no `spec.gossip`, and counts as `Plaintext`.

A switch waits in these cases:

- **A durable copy is not ready or not caught up.** The operator moves
  one copy at a time, and only when the copy that it moved last is
  ready and caught up. `CopiesCaughtUp` on the `Catalog` names the
  copies that are behind, and
  [the cost of a release](https://liken.sh/library/docs/guides/catalog/#the-cost-of-a-release)
  explains the wait. A `PodDisruptionBudget` can also refuse the
  eviction of a copy while another copy is behind.
- **A `Job` runs in the old mode.** A `Job` that started before the
  switch finishes in its own mode, and the last step waits for it,
  also while the `Job` has no pod, such as between two retries. The
  message names it as `Job <name>`. Each library `Job` has an
  `activeDeadlineSeconds`, so it ends after 2 hours at most, or after
  24 hours for a heavy worker. A suspended `Job` does not hold the
  switch. To end the wait sooner, delete the `Job`, and the operator
  starts its work again in the new mode on a later pass:

      kubectl -n media get jobs -l app.kubernetes.io/name=library-worker -L library.liken.sh/gossip-mode
      kubectl -n media delete job <name>
- **A new member waits for its certificate.** See
  [a pod that waits for its certificate](#a-pod-that-waits-for-its-certificate).
