---
name: troubleshoot
description: "Find why a pod with a Corrosion agent waits for its gossip certificate, why the signer or the admission policy refused a certificate request, and why a Catalog reports GossipSecured False with CertificatesUnavailable, CertificateDenied, CertificatePending, or PlaintextMember. Use when a catalog copy, a progress copy, a screen, or a library Job stays in ContainerCreating or Init with a FailedMount Event for a gossip-certificate volume, when a GossipCertificateDenied or GossipCertificateFailed Event appears, when the GOSSIP column of kubectl get catalogs shows anything other than MutualTLS, when the library-operator pod stays in ContainerCreating while it waits for its bus certificate from mqtt-operator, or when a container of a Job ended for memory with the reason OOMKilled and exit code 137."
---

This skill is the guide at https://liken.sh/library/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot gossip certificates

Each pod that runs a Corrosion agent gets a certificate from
`library-operator` before its containers start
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
posts no `Event` and records nothing on the pod, because another node
sent that request and the pod's own certificate is not affected. Its
log line names the request and the pod. After a `PodGone` denial for a
pod that a new pod of the same name replaced, it records nothing on the
new pod, because the new pod's own request can still be issued.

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
| `NoProjection` | The pod has no `podCertificate` volume for the signer `library.liken.sh/gossip`. |
| `WrongNode` | The pod does not run on the node that the request names. |
| `WrongServiceAccount` | The pod does not run as the `ServiceAccount` that the request names. |
| `PodGone` | The pod does not exist, it is being deleted, or a pod of the same name with another UID replaced it. |
| `SigningFailed` | The operator could not sign the certificate after 8 tries. Its log line for each try gives the cause. |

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
`certificates.k8s.io/v1`, or the operator's role does not grant the
list. Kubernetes serves the kind from release 1.37. No member gets a
certificate, so each new member waits in `ContainerCreating`, and a
release that replaces the copies waits on the first copy that it
replaces. The members that already run keep their certificates until
the certificates expire. The operator retries its list after a
backoff. Check whether the API server serves the kind, and whether the
operator may list it:

    kubectl api-resources --api-group=certificates.k8s.io
    kubectl auth can-i list podcertificaterequests.certificates.k8s.io --as=system:serviceaccount:liken-system:library-operator

Upgrade the cluster to a release that serves `PodCertificateRequest`
and `ClusterTrustBundle`, or apply the operator's `rbac.yaml` again.
When the list succeeds, the signer issues each waiting certificate.

## PlaintextMember

A running member has no certificate volume, because an operator from
before mutual TLS built it. The message names the pod. Its agent
gossips in plaintext, and no member with a certificate accepts its
gossip. The operator replaces each copy and each screen from an older
operator, as [a release](https://liken.sh/library/docs/guides/catalog/#the-cost-of-a-release)
does, and a `Job`'s pod runs to its end, 2 hours at most for a library
`Job`. When the condition stays, follow
[upgrading from an operator without mutual
TLS](https://liken.sh/library/docs/guides/catalog/#upgrading-from-an-operator-without-mutual-tls).

## A container of a Job killed for memory

The kernel ends one container of a pod that passes its memory limit,
and the pod's other containers keep running. A `Job` of a walk or a
phase fails with that container, and `Ready` reports `JobFailed` and
names the `Job`. The container's state names the reason:

    kubectl -n media get pods
    kubectl -n media get pod <pod> -o jsonpath='{range .status.containerStatuses[*]}{.name}{": "}{.state.terminated.reason}{"\n"}{end}'
    kubectl -n media describe pod <pod>

`describe` shows that container as `Terminated`, with `Reason:
OOMKilled` and `Exit Code: 137`. A container that restarted shows the
same reason in its last state. The agent is an init container, so a pod
whose agent ended shows it in `.status.initContainerStatuses` instead.

Raise the memory limit of the container that ended, under its name in
`spec.containers`. A `probe` that ended gets
`spec.containers.probe.limits.memory`:

    spec:
      containers:
        probe:
          limits:
            memory: 1Gi

Raise the request beside the limit when the container holds that much
memory all the time, because the scheduler places the pod by its
request. A `Job` keeps the pod template it was created with, so delete
the `Job` of a walk or a phase, and the next pass creates the `Job` that
is due from the `Library` with the new numbers. [Running on a small
machine](https://liken.sh/library/docs/guides/small-machines/#change-the-numbers-of-a-container)
gives the numbers of each container and how to apply a change to a
worker.

## The operator waits for its bus certificate

The `library-operator` pod has a `podCertificate` volume,
`mqtt-certificate`, and mqtt-operator signs the certificate in it, not
`library-operator`. The kubelet starts none of the pod's containers
until it has written the certificate. So when mqtt-operator is not
running, each new `library-operator` pod stays in `ContainerCreating`,
also a pod that replaces one after a node restart or an upgrade. A pod
that already runs keeps its certificate and its connection to the bus.
The pods that the operator creates with a connection to the bus have
the same volume, and they wait the same way.

The kubelet posts a `FailedMount` `Event` on the waiting pod with the
message `credential bundle is not issued yet`, and the
`PodCertificateRequest` of the pod stays pending:

    kubectl -n liken-system describe pod -l app=library-operator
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

    kubectl -n liken-system delete pod -l app=library-operator

[mqtt-operator's troubleshooting guide](https://liken.sh/mqtt/docs/guides/troubleshoot/#a-pod-waits-for-its-certificate)
gives each reason of a refusal.
