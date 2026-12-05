---
name: troubleshoot
description: "Find out why a display-capture pod or a client pod waits for its certificate from the signer display.liken.sh/api, or what the API's CA did, from the Events that display-api writes, start a rotation of the CA, and replace a compromised CA. Use when a pod is stuck in ContainerCreating with a podCertificate volume of display.liken.sh/api, when a pod has a CertificateDenied or CertificateFailed Event, when the CA must be rotated or replaced, or when its key is compromised or the Secret display-api-ca has a CACompromiseRestartPods Event."
---

This skill is the guide at https://liken.sh/display/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot

Each section starts from what you see, and says where to look and what
to change. `display-api` posts an `Event` on a pod whose certificate it
refuses, and an `Event` on the CA's `Secret` for each step of a
rotation. Its own log has the detail of each try:

    kubectl -n liken-system logs deployment/display-api

## A pod waits for its certificate

A pod with a `podCertificate` volume of the signer
`display.liken.sh/api` stays in `ContainerCreating` until the kubelet
has written its certificate. Each `display-capture` pod has such a
volume, and so does a client pod that presents a leaf to the API. When
the pod waits, look at its `Event`s:

    kubectl -n <namespace> describe pod <pod>

When `display-api` refuses the certificate, it posts a `Warning`
`Event` on the pod with the reason `CertificateDenied` or
`CertificateFailed`. The message names the request, the reason of the
refusal, and the detail.

The kubelet posts its own `Warning` `Event` on the pod too, with the
reason `Denied` or `Failed`. Its message starts with the reason of the
refusal, followed by `%!(EXTRA string=` and the kubelet's text. The
kubelet passes the reason to a format function as the format, in
`pkg/kubelet/podcertificate/podcertificatemanager.go` of Kubernetes,
so the text is garbled. The `Event` of `display-api` has the same
reason and detail.

A refusal is final. The kubelet does not request the certificate
again, so the pod waits until you delete it. Correct the cause, and
then delete the pod. Its `DaemonSet`, `Deployment`, or other
controller creates a new pod, and the kubelet requests a new
certificate for it.

The reasons of `CertificateDenied`:

* **`NotPermitted`**: the pod's `ServiceAccount` may not use the
  signer. Bind the `ServiceAccount` to the `ClusterRole`
  `display-api-client` with a `RoleBinding` in its namespace, as
  [Take a picture of a screen](https://liken.sh/display/docs/guides/screenshot/) shows. A
  `display-capture` pod in the namespace of `display-api` needs no
  binding.
* **`SignedInMemory`**: the pod runs as the `ServiceAccount`
  `display-api` in the namespace of `display-api`. The API signs its
  own leaf in memory, so remove the `podCertificate` volume from that
  pod.
* **`WrongServiceAccount`**: the pod runs as another `ServiceAccount`
  than the request names.
* **`NoProjection`**: the pod has no `podCertificate` volume for the
  signer `display.liken.sh/api`.
* **`PodGone`**: the pod that the request names does not exist, has
  another UID, or is being deleted.
* **`WrongNode`**: the pod runs on another node than the request
  names. `display-api` writes a line to its log and posts no `Event`
  for this reason, because the request came from the kubelet of
  another node, and the pod's own certificate is not affected.

`CertificateFailed` has the reason `SigningFailed`. `display-api`
tried to sign the certificate 8 times and failed each time, for
example because it could not read the pod from the API server. Its
message has the last error, and the log of `display-api` has a line
for each try.

The API server keeps each `PodCertificateRequest` for 15 minutes after
it was created, and then deletes it. While it exists, its conditions
show the outcome:

    kubectl -n <namespace> get podcertificaterequests

When the pod has no `Event` from `display-api` and no request exists,
check that `display-api` runs and that a replica holds the `Lease`,
and that the CA exists:

    kubectl -n liken-system get lease display-api-signer
    kubectl get clustertrustbundles \
      --field-selector spec.signerName=display.liken.sh/api \
      -l display.liken.sh/api-ca=true

The admission policy `display-api-certificate-requests` refuses a
request that does not come from the kubelet of the node that the
request names. The kubelet then retries the request after a backoff,
and the API server's refusal is in the kubelet's log on that node.

## The CA

`display-api` posts an `Event` on the `Secret` `display-api-ca` in
`liken-system` for each step of the CA:

    kubectl -n liken-system get events \
      --field-selector involvedObject.kind=Secret,involvedObject.name=display-api-ca

* **`CAMinted`**: `display-api` made the first CA.
* **`CARotationStarted`**: `display-api` published a new CA beside the
  old one. It waits for `BUNDLE_PROPAGATION` before it signs from the
  new CA, and the wait starts when its watch first shows the new CA's
  `ClusterTrustBundle`.
* **`CAIssuingFromNew`**: `display-api` signs from the new CA. The
  message gives the time when the old CAs leave the bundles.
* **`CARetired`**: `display-api` removed the old CAs from the bundles,
  because each certificate they signed has expired.
* **`CACompromiseHandled`**: a `Warning`. `display-api` replaced every
  CA after you marked the CA compromised, as
  [Replace a compromised CA](#replace-a-compromised-ca) describes. The
  message gives the number of `display-capture` pods that it deleted.
* **`CACompromiseRestartPods`**: a `Warning`. Each pod outside
  `display-capture` that projects the signer still has a certificate
  of the compromised CA, and you delete each one.

The API server deletes an `Event` an hour after it was posted. The
`Secret`'s annotations show the CA's state at any time:

* **`display.liken.sh/ca-step`**: the step of a rotation, `Steady`,
  `Publishing`, or `Retiring`.
* **`display.liken.sh/ca-published-at`**: when `display-api` made the
  new CA and started to publish it.
* **`display.liken.sh/ca-bundle-seen-at`**: when the watch of
  `display-api` first showed the new CA's bundle. `display-api` signs
  from the new CA `BUNDLE_PROPAGATION` after this time.
* **`display.liken.sh/ca-retire-at`**: when the old CAs leave the
  bundles.
* **`display.liken.sh/ca-compromise-minted`** and
  **`display.liken.sh/ca-compromise-started`**: the serial of the CA
  that replaced a compromised CA, and when the replacement started.
  `display-api` removes both when it has handled the compromise.

Each replica of `display-api` signs its own leaf again as soon as a
new CA signs, so the API's leaf follows each step without a restart.

When the `Secret` contains a CA that `display-api` cannot read, the
signer signs nothing and writes a line to its log that names the
`Secret`. Correct the `Secret` or delete it.

### Start a rotation

`display-api` rotates the CA on its own at two thirds of
`CA_LIFETIME`. To rotate it at another time, do one of these:

* Change `CA_KEY_TYPE` in the `display-api` `Deployment`.
  `display-api` starts a rotation to a CA of the new type.
* Delete the `Secret` `display-api-ca`. `display-api` makes a new CA,
  and keeps the old CAs in the bundles until every certificate they
  signed has expired. So the certificates that the old CA signed stay
  valid until they expire. The old CA's key is gone, so no pod gets a
  new certificate until the new CA signs, after `BUNDLE_PROPAGATION`.
  A `display-capture` pod that starts in that time waits in
  `ContainerCreating`.

### Replace a compromised CA

When someone could have read the key in the `Secret` `display-api-ca`,
they can sign a certificate for any `ServiceAccount`, and a rotation
does not help, because it keeps trusting the old CA until its
certificates expire. Mark the CA compromised instead:

    kubectl -n liken-system annotate secret display-api-ca display.liken.sh/compromised=true

`display-api` makes a new CA, signs from it at once, and removes every
old CA from the bundles at once. It deletes each `display-capture` pod
that was created before the compromise, and the `DaemonSet` creates
each one again with a certificate of the new CA. Then it removes the
annotation and posts `CACompromiseHandled` and
`CACompromiseRestartPods` on the `Secret`. From then on, the API
refuses each certificate of an old CA, also on a connection that is
already open, and each new `display-capture` pod trusts only the new
CA.

A client pod keeps its certificate until the kubelet renews it at two
thirds of its lifetime. `display-api` does not delete a client pod,
because a client can be any pod in the cluster. Delete each pod in
another namespace that projects the signer `display.liken.sh/api` and
was created before the compromise.
