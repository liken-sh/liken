# Sign and use pod certificates

Read this file before you write or review a signer of
`PodCertificateRequest`s, a `podCertificate` or `clusterTrustBundle`
projection, the RBAC or admission policy of a signer, a server or a
client that uses a pod's certificate, or the code that maps a caller's
client certificate to a user. `kubernetes` plan 01 has the design and
the reasons, in `kubernetes/plans/`.

Contents:

- When an operator signs pod certificates
- What the signer needs from the operator
- A pod never projects its own signer
- The serving leaf of a pod on each node
- The admission policies and the RBAC of a signer
- The CA's life
- The refusals
- The Lease
- How a server names the caller of a client certificate
- `podtls`
- The projections and the ports
- The reference files

## When an operator signs pod certificates

Kubernetes 1.37 issues a certificate to a pod. The kubelet makes the
pod's key, sends a `PodCertificateRequest` to the signer that a
`podCertificate` projection names, and writes the key and the signed
leaf into the pod. A pod reads a signer's CAs from a
`clusterTrustBundle` projection. The key never leaves the node, and no
`Secret` contains it. So when the pods of an operator authenticate to
each other, or a pod of an owner authenticates to an operator's
server, the operator runs a signer. Do not mint leaves into a
`Secret`, and do not send a projected `ServiceAccount` token between
pods: a token is a bearer credential that the receiver can replay, and
each one costs a `TokenReview`.

Every signer uses `kubernetes/podcertificates`. The package checks
each request against its pod, writes the one status of each request,
runs the CA and its rotation, and publishes the `ClusterTrustBundle`s.
The operator supplies only the decisions that differ between signers.
The signers that use it are `mqtt-operator/signer.go`,
`display-operator/apisigner.go`, `audio-operator/apisigner.go`,
`media-operator/apisigner.go`, and
`sqlite-operator/signer.go`. Read the one closest to your case before
you write another.

## What the signer needs from the operator

Fill a `podcertificates.Config` and call `podcertificates.New`:

- **The names.** `SignerName`, the `Namespace` and `SecretName` of the
  CA's `Secret`, `CASubject`, `BundleLabel` and `BundleLabelValue` for
  each `ClusterTrustBundle`, `AnnotationPrefix` for the annotations
  that record the CA's state, and `CompromiseAnnotation`.
  `CAReasonPrefix` and `CertificateReasonPrefix` start the reasons of
  the signer's `Event`s, so an operator keeps the reasons it already
  posts. A new signer takes its names from the table in `kubernetes`
  plan 01, because other components project its bundles by those
  names.
- **`Settings`.** Read them with `podcertificates.ReadSettings`, which
  refuses a leaf lifetime outside 1h to 2184h, because the API server
  refuses one, and a CA lifetime under three leaf lifetimes, because
  the CA must outlive the leaves it signs. `DefaultSettings` is an
  ML-DSA-87 CA for 90 days and leaves for 7 days.
  `DefaultVariables` names the variables `CA_KEY_TYPE`, `CA_LIFETIME`,
  `CERTIFICATE_LIFETIME`, and `BUNDLE_PROPAGATION`.
- **`Decide`.** It runs only for a request whose pod passed the checks
  that every signer makes, and it answers one of these:
  `podcertificates.Issue` with a `Leaf`, `podcertificates.Deny` with a
  reason and a message, or `podcertificates.Retry` with an error, for
  a fact that the operator could not read. A denial is final, so deny
  only on a fact that you read. `ServiceAccountLeaf` builds the leaf
  that names a `ServiceAccount`, and `MayUse` sends the
  `SubjectAccessReview` for the verb `use` on the signer. A signer for
  any pod of the cluster asks `MayUse`. `library-operator` does not,
  because it authorizes a member by its label and its store.
- **`Reports`.** Each function is optional. `Issued` runs after a
  leaf is written, and `Refused` after `Denied` or `Failed` is
  written. The pod that `Refused` receives is nil when the pod does
  not exist, and when a pod of another UID replaced the pod that sent
  the request, so check for nil. `RequestsListed` and
  `RequestsUnserved` run when the list of the requests first succeeds,
  and when the API server does not serve the kind or forbids the list.
  `CA` runs after each round that read the CA. An operator records
  its metrics and its conditions through these. The `kubernetes/` module has no Prometheus dependency, so the
  metrics stay in the operator.
- **`Sources`**, or a call of `Signer.Watch`. `Watch` starts watches
  of the requests and the bundles with the field selector
  `spec.signerName=<signer>`, and of the CA's `Secret`, and wakes the
  signer on each change. Its `ready` argument is for an operator whose
  `CachedPod` reads watches of its own. An operator that already
  watches these kinds sets `Sources` to its own reads and calls
  `Signer.Wake` on each change, as `mqtt-operator` does.
- **`CachedPod`**, optional. The signer reads each pod from the API
  server, unless `CachedPod` answers it. It reads a cached pod again
  from the API server before it denies, because a cache can be behind.
- **`Compromised`**, optional. It runs after a compromise, once the
  bundles contain only the new CA. It deletes the pods that the
  operator owns and that were created before the start time, and posts
  the warning `Event` `CACompromiseRestartPods` on the `Secret` for the
  pods that it cannot delete.

Then call `Signer.Run` in the leader of the signer's `Lease` only.
"The Lease" below has the reason and the form.

## A pod never projects its own signer

A pod with a `podCertificate` volume does not start until the kubelet
has its leaf, and the volume cannot be optional. When a pod projects
the signer that it runs, the kubelet waits for a signature that only
the running pod can make, and the pod never starts. So a server that
runs a signer signs its own leaf in memory:

1. Read the CA with `podcertificates.ReadAuthority`, or with
   `AuthorityFromSecret` from a copy of the `Secret` in a watch cache.
   Each answers `ErrNoCA` until the leader has minted the CA. Any
   replica can read the `Secret`, so a replica that does not hold the
   `Lease` signs and serves too.
2. Sign a leaf with `Authority.Identity`. It makes a new P-384 key and
   signs it for at most the leaf lifetime of the settings.
3. Watch the CA's `Secret`, and sign a new leaf when another CA signs:
   after a rotation, a compromise, or a deletion of the `Secret`. Sign
   a new leaf at the first handshake after two thirds of the leaf's
   life, as the kubelet refreshes a projected leaf.
   `display-operator/apiidentity.go` and
   `audio-operator/apiidentity.go` sign it at that handshake, so no
   timer runs. `media-operator/apiidentity.go` signs it at a deadline,
   because media-api also uses the leaf as a client of its siblings,
   and a client has no handshake of its own server to wait for.
4. Report not ready, and serve no handshake, until the first leaf
   exists.

The decision function denies a request from the server's own
`ServiceAccount` with the reason `SignedInMemory`, and its message
says to remove the projection. Without that denial, a person who adds
the projection gets a pod that never starts and no reason in its
`Event`s. `mqtt-operator/identity.go` signs the operator's client leaf
in memory in the same way.

## The serving leaf of a pod on each node

When an operator's server dials one pod of a `DaemonSet` by its pod
IP, the client checks the server's leaf for the node that it meant to
reach. The decision function gives the `DaemonSet`'s pods a serving
leaf whose DNS name is `<node>.<x>-capture`, such as
`node-1.display-capture`, from `request.Spec.NodeName`. The client
dials with that `ServerName`. The package checks that the pod runs on
the node that the request names, and the admission policy allows a
request only from that node's kubelet. So a pod on one node cannot get
the leaf of another node, and a compromised kubelet can get only the
leaves of its own node.

## The admission policies and the RBAC of a signer

A `PodCertificateRequest` does not record who created it. So each
signer has a `ValidatingAdmissionPolicy` that allows a request for its
signer name only when `request.userInfo.username` is
`system:node:<spec.nodeName>`, with `failurePolicy: Fail`. Without it,
any principal with `create` on `podcertificaterequests` could name
another node's pod and receive that pod's identity.
`display-operator/deploy/admission-policy.yaml` is an example.

The `ClusterRole` of the signer's `ServiceAccount` has these rules:

- `get` on `pods`, because the signer reads each request's pod.
- `get`, `list`, and `watch` on `podcertificaterequests`, and
  `update` on `podcertificaterequests/status`.
- `sign` and `attest` on `signers`, with `resourceNames` set to the
  signer name. The API server accepts a status write only from a
  principal that may `sign` for the request's signer, and a
  `ClusterTrustBundle` with a signer name only from a principal that
  may `attest` for it. So the create of a bundle is already limited to
  the operator's own signer.
- `get`, `list`, `watch`, `create`, `patch`, and `delete` on
  `clustertrustbundles`. A bundle is cluster-scoped, and RBAC limits a
  verb to an object only by its name, so the role grants `delete` on
  every bundle. A second `ValidatingAdmissionPolicy` lets the
  `ServiceAccount` delete only a bundle with the signer's name and the
  signer's label, so a fault in the operator cannot delete the CAs of
  another signer. `audio-operator/deploy/signer.yaml` has the policy
  `audio-api-trust-bundles`.
- `create` on `subjectaccessreviews`, from a binding to
  `system:auth-delegator`, when the decision function calls `MayUse`.

The namespaced `Role` grants the CA's `Secret`, the `Lease`, and
`delete` on the pods that `Compromised` deletes.

A client pod's `ServiceAccount` gets a leaf when a binding grants it
`use` on the signer, such as the `ClusterRole` `display-api-client`.
A `RoleBinding` in the pod's namespace is enough, because `MayUse`
names the namespace.

The API server binds `system:cluster-trust-bundle-discovery` only to
the group `system:serviceaccounts`. So a person who runs a `kubectl`
plugin that reads a signer's bundles needs `get` and `list` on
`clustertrustbundles` in the viewer `ClusterRole`. A bundle contains
only CA certificates, which are public, and `resourceNames` does not
apply to `list`. A bundle is cluster-scoped, so the rule takes effect
only through a `ClusterRoleBinding`. A person whom a `RoleBinding`
grants the viewer role in one namespace cannot read the bundles, and
the plugin fails for them.

## The CA's life

The CA is in the `Secret` that the config names. The data keys are
`issuing.crt` and `issuing.key` for the CA that signs, `next.crt` and
`next.key` for a CA that is published and does not sign yet, and
`retired.crt` for the older CAs that stay trusted. The signer reads
the `Secret` from the API server at each round, because it writes the
`Secret` and acts on what it wrote in the same round.

- **Minting.** The leader mints the CA when the `Secret` does not
  exist, with the key type of `CA_KEY_TYPE`: `ML-DSA-87` by default,
  or `ECDSAP384`. It publishes each trusted CA as a
  `ClusterTrustBundle` named `BundleName(signer, serial)`, which is the
  signer name with `:` in place of `/`, then `:`, then the serial.
- **Rotation.** The signer starts a rotation at two thirds of the
  CA's lifetime, when the CA's key type differs from the setting, and
  when a person deletes the `Secret`. After a deletion, the CAs that
  are still in the bundles stay trusted as retired CAs. The steps are
  `Steady`, `Publishing`, and `Retiring`. In `Publishing`, the signer
  publishes the new CA beside the old one, records the time when it
  first reads the new CA in a published bundle, waits
  `BUNDLE_PROPAGATION` from that time for the kubelets to write the
  bundle into the pods, and then signs from the new CA. In `Retiring`,
  it removes the old CAs one leaf lifetime and one minute later, when
  their last leaf has expired. The wait counts from the bundle that
  the signer read, because a kubelet cannot write a bundle that the API
  server has not accepted yet.
- **The annotations.** Each step and each time is an annotation on
  the `Secret`, under the operator's `AnnotationPrefix`, so a restart
  continues the rotation: `<prefix>step`, `<prefix>published-at`,
  `<prefix>bundle-seen-at`, `<prefix>retire-at`,
  `<prefix>compromise-minted`, and `<prefix>compromise-started`. The
  prefix is `display.liken.sh/ca-` for `display-api`, and
  `sqlite.liken.sh/ca-` for `sqlite-operator`.
- **Compromise.** When a person sets the `CompromiseAnnotation` on the
  `Secret`, the signer mints a new CA, removes every old CA from the
  bundles at once, records the start, runs `Compromised`, removes the
  annotation, and posts `CACompromiseHandled`. Every leaf of an old CA
  then fails, so each pod that has one must be replaced.
- **The `Event`s.** The signer posts `CAMinted`, `CARotationStarted`,
  `CAIssuingFromNew`, and `CARetired` on the `Secret` as `Normal`
  `Event`s, and `CACompromiseHandled` as a warning, each after
  `CAReasonPrefix`. Each step is in the `Event` and in the annotation,
  so a person can follow a rotation with `kubectl describe secret`.

A failed read or write of the CA is tried again after
`CARetryWait`, 30 seconds. A `Secret` whose step does not match its
CAs is logged and left alone until a person corrects it.

## The refusals

The package denies a request when the pod is gone, has another UID,
or is being deleted (`PodGone`), runs on another node (`WrongNode`),
runs as another `ServiceAccount` (`WrongServiceAccount`), or has no
`podCertificate` projection of the signer (`NoProjection`). It leaves
the request pending while the pod has no node. `Denied` and `Failed`
are final, because the API server allows one status write and the
kubelet does not ask again.

For each refusal, the signer posts a warning `Event` on the pod, with
the reason `CertificateDenied` or `CertificateFailed` after
`CertificateReasonPrefix`, except in these cases:

- **`WrongNode`.** The signer logs it and posts no `Event`. The kubelet
  of another node sent the request, so an `Event` would let a
  compromised kubelet put a warning on any pod of the cluster, one for
  each request.
- **A pod that replaced the requester.** When the pod of the request's
  name has another UID, the refusal is about the earlier pod. The
  signer logs it, posts no `Event`, and passes a nil pod to
  `Reports.Refused`.

The signer tries a request again after a wait that starts at 1 second
and doubles up to 2 minutes. On the eighth try it reads the request
again, and writes `Failed` only when the request is still pending.

## The Lease

Two signers would race on the CA's `Secret` and on each request's one
status write, so `Signer.Run` runs only in the holder of the signer's
`Lease`, with a client whose write guard is `Lead.MayWrite`. The
server in the same process does not need the `Lease`, because it signs
its own leaf from the `Secret`.

Losing the `Lease` stops the signer and never stops the server. The
default of `kubernetes/election` exits the process, which would end
every open capture and stream of the replica when the API server is
unreachable for longer than the renewal deadline. So set
`election.Options.Exit` to a function that cancels the signer's
context, run the signer for that term, and compete again.
`signerCampaign` in `audio-operator/apisigner.go` and in
`media-operator/apisignerlead.go` has this form. The write guard
refuses each write once the last renewal is older than the renewal
deadline, so a signer that is still stopping cannot write after
another replica takes the `Lease`. Some operators have a second, smaller
build that leaves out `kubernetes/election`. A program that runs a leader
election must run the full build.

## How a server names the caller of a client certificate

A server that accepts client certificates from more than one CA, such
as a person's kubeconfig certificate and a pod's leaf, must never read
a certificate of one CA in the form of the other. The listener
verifies a chain against a pool of every CA, with
`VerifyClientCertIfGiven`, so that a caller with no certificate can
send a bearer token. Then, for each request:

1. Find which pool, as it is now, contains the root of the chain: the
   cluster's client CA from the `ConfigMap`
   `kube-system/extension-apiserver-authentication`, or the current
   CAs of one signer. A connection stays open after its handshake,
   and a CA can retire, or leave the bundles after a compromise, in
   that time. Verifying the leaf again against each current pool also
   finds a leaf that expired after the handshake.
2. Choose the mapping by that pool. A
   chain to the cluster's client CA names the user in its common name
   and the groups in its organizations. A chain to a signer's CA names
   the `ServiceAccount` in the URI SAN
   `spiffe://<domain>/ns/<namespace>/sa/<serviceAccount>`, with the
   user `ServiceAccountUser` and the groups `ServiceAccountGroups`,
   which are what a `TokenReview` gives that `ServiceAccount`'s token.
   Check the URI's domain against the signer's domain.
3. A chain to neither pool names nobody. Do not fall back to the
   kubeconfig mapping. The request goes on to the bearer token, and
   gets a `401` without one.

Set `IdleTimeout` on the `http.Server`, so an idle connection closes
and its next request makes a new handshake against the current CAs.
With these steps, a leaf of a retired or compromised CA is never read
as a kubeconfig certificate, and a kubeconfig certificate with a URI
SAN never names a `ServiceAccount`.
`display-operator/clientcerts.go` and
`media-operator/apiclientca.go` verify the chain again for each
request, and `audio-operator/apicallers.go` looks up the verified root
in the current pools.

A server that accepts only one caller, such as a capture server that
accepts only its API, requires a certificate with
`RequireAndVerifyClientCert`, and in `VerifyConnection` accepts only a
leaf whose URI SAN is that caller's. The Rust crate `podtls` does this
for a server in Rust.

## `podtls`

`kubernetes/podtls` builds the TLS configuration of a Go program that
uses a pod's certificate. It links no `k8s.io` package, so a small
program can use it.

The same directory has the Rust crate `podtls`, which the capture
servers use. It is the server of a connection with one caller. Its
settings are fixed, and it also reads the files of the pod again at each
handshake. An API dials such a server with `DefaultSettings`, which are
the same. The list below is about the Go package.

- `ReadSettings` reads `TLS_MIN_VERSION` and
  `TLS_KEY_EXCHANGE_GROUPS`. The default is TLS 1.3 with
  `X25519MLKEM768`, `SecP256r1MLKEM768`, and `SecP384r1MLKEM1024`. A
  setting of TLS 1.2 with no classical group stops the program at
  start, because the hybrid groups exist only in TLS 1.3.
- `CredentialFile` and `TrustFiles` read their files again at each
  handshake. The kubelet replaces the credential bundle before the leaf
  ends, and the trust bundle when a CA changes, so the program needs no
  timer and no watch to follow them.
- `TrustFiles` skips a file that does not exist. The kubelet writes no
  file for an optional `clusterTrustBundle` projection whose signer
  has no bundle, such as `media.liken.sh/api` on a cluster without
  `media-operator`. A pool with no CA at all fails the handshake with a
  message that names the files.
- `Settings.ServerConfig` and `Settings.ClientConfig` build the
  configurations. The client verifies the server in `VerifyConnection`
  against the CAs it read for that handshake, because `crypto/tls`
  reads `RootCAs` only once.
- `Listen` completes each handshake before `Accept` returns the
  connection, and calls an `Observer` after each handshake and each
  failure. `net/http` does not report a failed handshake to the
  program, so the observer is where a component counts
  `<prefix>_tls_handshakes_total` and
  `<prefix>_tls_handshake_failures_total` in its own metrics.
  `GroupName` gives the IANA name for the `group` label.

## The projections and the ports

- Set `maxExpirationSeconds` on every `podCertificate` projection, to
  the leaf lifetime of the signer's setting. The API server sets an
  absent value to 86400, so each leaf would last 24 hours, whatever
  the setting says. `Settings.MaxExpirationSeconds` gives the value.
  When an owner changes `CERTIFICATE_LIFETIME`, the projection must
  change with it, and the manifest's comment says so.
- Set `keyType: ECDSAP384` on each projection.
- Set `optional: true` on a `clusterTrustBundle` projection of
  another operator's signer, so the pod starts on a cluster without
  that operator.
- Serve the routes that need a certificate on their own port, with
  mutual TLS. Serve `/healthz`, `/readyz`, and `/metrics` on the
  `metrics` port, 9200, over plain HTTP. The kubelet and Prometheus
  have no client certificate, and these routes give out nothing that
  needs one. A port that requires a certificate refuses a caller with
  none before any route runs, so a mistake in one route cannot expose
  the others.

## The reference files

- `kubernetes/podcertificates/signer.go`: the package's doc comment,
  `Config`, `Reports`, and the checks of a request.
- `kubernetes/podcertificates/ca.go` and `casecret.go`: the CA's
  steps, its annotations, and its `Event`s.
- `kubernetes/podcertificates/podcertificatestest`: a CA, the files
  that the kubelet writes, a pod, and a request, for tests. The
  `testing` skill describes its use.
- `kubernetes/podtls/handshake_test.go`: real mutual TLS handshakes
  over `net.Pipe` in a `synctest` bubble.
- `audio-operator/apisigner.go`: a signer with serving leaves for each
  node, client leaves through `MayUse`, `SignedInMemory`, and a
  `Lease` whose loss stops only the signer.
