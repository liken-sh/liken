# 01, Pod certificates for the operators' APIs

Proposed on 2026-12-05, and built on 2026-12-05. This plan builds the capture-server item of
part 2 and the capture-CA item of part 3 of
[root plan 96](../../../plans/96-cryptography-after-the-2026-12-post-quantum-advisory.md).
It also moves the signers of `mqtt-operator` and `library-operator`
onto the package that it adds.

Status on 2026-12-05: built, and released in 2026.12.05-005. The
design below describes what was built, where the build changed it:
the names of the capture leaves, the denial `SignedInMemory`, the
`Lease` of each API's signer, the time that a rotation counts its
wait from, the rule that names the caller of a client certificate,
and the RBAC of the viewers. A drill on `liken-1` on 2026-12-05
proved each item of "How the work will be proved", except the loss
of a `Lease` and a rotation of the `mqtt-operator` CA, which did not
run. The drill found that an OpenSSL client such as `curl` cannot
present a leaf that an ML-DSA-87 CA signed to a Go 1.27 server
(https://go.dev/issue/82536), so the guides give `curl` a bearer
token.

## The problem

`display-operator`, `audio-operator`, and `media-operator` each serve
an HTTPS API, and `display-operator` and `audio-operator` also run a
capture server on each node. Each of these operators mints its own
TLS material in code:

- The API mints an ECDSA P-256 CA that lasts ten years and a leaf
  that lasts one year. It renews the leaf on a timer: 12 hours in
  `display-operator/serving.go`, one hour in `audio-operator/api.go`
  and in `media-operator/apiserve.go`.
- The CA and the API's leaf are in the `Secret`s `display-api-tls`,
  `audio-api-tls`, and `media-api-tls`. Each capture server's leaf is
  in the `Secret` `display-capture-server` or `audio-capture-server`.
  While that `Secret` is missing, the capture server makes a
  self-signed leaf of its own, so that its liveness probe can
  complete a handshake.
- The API publishes its CA in the `ConfigMap` `display-api-ca`,
  `audio-api-ca`, or `media-api-ca` in `liken-system`. The
  `kubectl liken` plugins, `media-api`, and the pods in the guides read
  the CA from it.
- A hop between pods authenticates with a projected `ServiceAccount`
  token, and the server sends a `TokenReview` to the API server for
  each one. The hops are the API to its capture servers, with the
  audiences `display-capture` and `audio-capture`, and `media-api` to
  `display-api` and `audio-api`, with the audiences `display-api` and
  `audio-api`.
- Each server and client sets `MinVersion: tls.VersionTLS12` and no
  `CurvePreferences`, so a client with no hybrid group still
  connects with a classical exchange.

Each of these items is code of the project's own where Kubernetes now
has a mechanism. Kubernetes 1.37 issues a certificate to a pod: the
kubelet makes the pod's key, sends a `PodCertificateRequest` to a
signer, and writes the key and the certificate into a
`podCertificate` projected volume. A pod reads a signer's CAs from a
`clusterTrustBundle` projected volume. `display-operator` plan 22,
`audio-operator` plan 09, and `media-operator` plan 34 chose the
`ConfigMap` because `liken` shipped k3s 1.36, and named
`ClusterTrustBundle` as the change for 1.37. `liken` now ships k3s
v1.37.2+k3s1.

`display-operator` plan 22 also set mutual TLS aside on the hop to the
capture server, because it was "one more `Secret` that has to exist
before a capture works, and a second identity system beside the one
Kubernetes has." Neither reason applies to a pod certificate. The
kubelet writes the key and the certificate into the pod, so no
`Secret` exists. The certificate names the pod's `ServiceAccount`,
which the signer checks against the pod that the API server serves,
so the identity is the one that Kubernetes has.

`mqtt-operator` and `library-operator` already sign
`PodCertificateRequest`s, for `mqtt.liken.sh/client` and
`library.liken.sh/gossip`. Each one has its own copy of the same
signer: the checks of a request against its pod, the admission
policy, the final `Denied` and `Failed` writes, the CA in a `Secret`,
its rotation, and the `ClusterTrustBundle`. A copy in each of the
operators of this plan would repeat each fault that review found in
the first copy.

Root plan 96 also asks that these servers accept TLS 1.3 and the
hybrid groups only by default, that the owner can change that, and
that a metric shows which group each handshake negotiated.

## The design

### The signer package

`kubernetes/podcertificates` is a signer for `PodCertificateRequest`s.
It does the parts that `mqtt-operator` and `library-operator` do in
the same way, and it calls the operator for each part that differs.

The operator gives it these values:

- The signer name, the namespace and name of the CA's `Secret`, the
  label of the signer's `ClusterTrustBundle`s, the prefix of the
  annotations that record the CA's state, and the name of the
  compromise annotation. The annotations of `mqtt-operator` start
  with `mqtt.liken.sh/ca-`, and those of `library-operator` with
  `library.liken.sh/gossip-ca-`. Each operator keeps its prefix, so a
  rotation that is in progress during the upgrade continues.
- The settings of the CA and the leaves. The package checks only the
  limits that every operator has today: a leaf's lifetime is from 1h
  to 2184h, which the API server enforces, and the CA lives at least
  three times as long as a leaf. A rule that only one operator has,
  such as `mqtt-operator`'s rule on `BUNDLE_PROPAGATION` against the
  CA's lifetime, stays in that operator.
- The prefix of its `Event` reasons, so that the reasons that each
  operator posts today keep their names.

The operator also gives it these functions:

- **The sources.** Functions that answer the pending requests, the
  signer's bundles, and whether the watches behind them have synced.
  `mqtt-operator` and `library-operator` already keep these in their
  own watches. The package also has a helper that starts these watches
  through `kubernetes/informer`, for an operator that has none.
- **The pod lookup.** A function that answers the pod that a request
  names, or that the API server answered that the pod does not exist.
  `mqtt-operator` reads each pod from the API server, because its
  clients can be any pod in the cluster and it keeps no watch of pods.
  `library-operator` reads its member cache first, and reads the API
  server before it denies. The package imposes no watch of pods.
- **The decision.** A function that takes a request and its pod, and
  answers one of three results. The first is the template of a leaf:
  its subject, its URI SAN, its DNS names, and its extended key usages.
  The second is a denial, with its reason. The third is a retry, for a
  fact that the operator could not read, such as the
  `ServiceAccount` that `mqtt-operator` reads for a broker's names.
  `library-operator` names each store in its URI SAN,
  `spiffe://library.liken.sh/ns/<namespace>/store/<store>`, and its
  leaves have no common name, so the operator chooses both.
- **Authorization.** The decision function can ask the package for a
  `SubjectAccessReview` for the verb `use` on the resource `signers`
  with the signer's name, for the pod's `ServiceAccount`.
  `mqtt-operator` and the signers of this plan ask for it. The review
  names the pod's namespace, so a `RoleBinding` there grants the
  signer as well as a `ClusterRoleBinding`.
  `library-operator` does not, because it authorizes a member by its
  label, its projection, and the store that its request names, and its
  members run as `ServiceAccount`s in the owners' namespaces.
- **The reports.** Functions that the package calls after it issues a
  leaf, after it denies or fails a request, when the list of requests
  first succeeds, when the API server answers that it does not serve
  the kind or forbids the list, and after each read of the CA. The
  report of a refusal receives no pod when the pod does not exist, and
  when a pod of another UID replaced the pod that sent the request.
  `library-operator` records a member's certificate times and refusals
  on its pod, reports `CertificatesUnavailable` in `GossipSecured`, and
  counts its metrics through them. The
  `kubernetes/` module gains no Prometheus dependency.
- **The compromise.** A function that runs after a compromise, with
  the time that the compromise started.

The package does these things the same way for every signer:

- It handles no request until the sources have synced and the list of
  requests has succeeded once.
- It denies a request when the pod is gone or being deleted, runs on
  another node, runs as another `ServiceAccount`, or has no
  `podCertificate` source for the signer. It posts an `Event` on the
  pod for each refusal except `WrongNode`, which it logs. The kubelet
  of another node sent a `WrongNode` request, so an `Event` would let a
  compromised kubelet put a warning on any pod of any node, one for
  each request. A `PodGone` refusal whose pod name now has a pod of
  another UID is about the earlier pod, so the package logs it, posts
  no `Event` on the pod that replaced it, and reports it with no pod.
  It leaves the request pending while the pod has no node.
- `Denied` and `Failed` are final, because the API server allows one
  status write and the kubelet does not ask again. So the package
  denies only a request whose pod the API server answered for, and
  writes `Failed` only after it reads the request again and finds it
  still pending. It retries after a backoff from 1 second to 2
  minutes, and writes `Failed` on the eighth try, as
  `mqtt-operator/authority.go` does. A refused write of `Failed`
  waits like any other try. The wait of a request that the API server
  deleted is dropped.
- It signs the leaf with the lesser of its setting and the request's
  `maxExpirationSeconds`, `notBefore` a minute in the past, and
  `beginRefreshAt` at two thirds of the lifetime. A leaf ends no later
  than its CA. The status carries the leaf alone, because each peer
  has the CA from its bundle, and an ML-DSA-87 CA would add about
  7.6 KB to each handshake.
- It signs a leaf in memory for a pod of the operator itself, which
  cannot project the signer: the kubelet would wait for a signature
  that only the running operator can make.
  `mqtt-operator/identity.go` does this today. `ReadAuthority` reads
  the CA for such a leaf from the API server, and
  `AuthorityFromSecret` from a copy of the `Secret` in a watch cache.
- It reads the CA's `Secret` from the API server at each round, and
  runs the CA and the signer only in the leader of a `Lease`, because
  two signers would race on the `Secret` and on each request's one
  status write. For `mqtt-operator` and `library-operator` this is the
  operator's `election` `Lease`. For the APIs of this plan it is the
  signer's own `Lease`, which the table below names.

The CA has this life, which is `mqtt-operator`'s today, with
`library-operator`'s compromise procedure:

- The operator mints the CA when its `Secret` does not exist, posts
  `CAMinted` on the `Secret`, and publishes the certificate as a
  `ClusterTrustBundle` named `<signer name with : for />:<serial>`,
  with the signer name and the signer's label.
- The operator renews the CA at two thirds of its lifetime. It
  publishes the new CA beside the old one, waits the bundle
  propagation time for the kubelets to write the new bundle into the
  pods, signs from the new CA, and removes the old CA from the bundles
  when the last leaf it signed has expired. The wait counts from the
  time that the signer first reads the new CA in a published bundle,
  because a kubelet cannot write a bundle that the API server has not
  accepted yet. Each step and each time is an annotation on the
  `Secret`, under the operator's prefix: `step`, `published-at`,
  `bundle-seen-at`, `retire-at`, `compromise-minted`, and
  `compromise-started`. So a restart continues the rotation.
- A change of the CA's key type in the settings starts a rotation, and
  so does the deletion of the `Secret`. After a deletion, the CAs that
  are still in the bundles stay trusted as retired CAs until their
  leaves expire. This is how an owner rotates the CA, and how a
  cluster moves to another algorithm.
- When a person sets the compromise annotation on the `Secret`, the
  operator removes every old CA from the bundles at once, mints a new
  CA, records the time, and runs the operator's compromise function.
  Then it removes the annotation and posts `CACompromiseHandled`.

After a compromise, every leaf from the old CA is refused, because a
person who has the old key could have signed any of them. A pod keeps
its leaf until the kubelet refreshes it at `beginRefreshAt`, about 4.7
days into a leaf of 7 days. So each pod that holds an old leaf fails
its handshakes until it is replaced or refreshed:

- `library-operator` deletes each member pod that it built and that
  was created before the compromise started, as it does today.
- The signers of this plan delete their capture pods, which are in the
  operator's namespace. The APIs sign their own leaves again in memory.
- `mqtt-operator` cannot delete its clients, which can be any pod in
  the cluster, and its `ClusterRole` reads pods and does not delete
  them. It posts a warning `Event`, `CACompromiseRestartPods`, on the
  `Secret`, and the manual's guide gives the command that lists each
  pod that projects `mqtt.liken.sh/client` and deletes it, the broker
  pods included. The signers of this plan post the same `Event` for
  the client pods that they did not build.

### The pod package

`kubernetes/podtls` is for a Go program that serves or connects with
these certificates: each API, each capture server, `media-api` as a
client, and the bus clients of `media-operator` and
`library-operator`. Gossip is TLS in `corrosion`, which is Rust, so
`podtls` is not for gossip. `podtls` links no `k8s.io` package, so a
capture server stays small, and `kubernetes/Makefile` holds it to the
limit of `apiclient` and `endedpods`. It does these things:

- It reads the credential bundle that the kubelet wrote, and the
  trust bundle, at each handshake. The kubelet replaces both files
  before the leaf ends and when a CA changes, so a read at each
  handshake always gets the current files with no timer and no watch.
  `media-operator/busaddress.go` reads the bus client's bundle the same
  way today.
- It builds a server `tls.Config` and a client `tls.Config` from the
  TLS settings below.
- It calls a function of the caller after each handshake with the
  negotiated version and group, and after each failed handshake, so
  that each component counts them in its own metrics.

### The signers of this plan

Each domain has one signer and one CA. This table is the contract
between the components, so that the agents who build them in parallel
use the same names. `<ns>` is the namespace of the operator's
deployment, `liken-system` by default.

| | `display-operator` | `audio-operator` | `media-operator` |
|---|---|---|---|
| Signer name | `display.liken.sh/api` | `audio.liken.sh/api` | `media.liken.sh/api` |
| Signer runs in | `display-api` | `audio-api` | `media-api` |
| CA `Secret` in `<ns>` | `display-api-ca` | `audio-api-ca` | `media-api-ca` |
| CA state annotations | `display.liken.sh/ca-` | `audio.liken.sh/ca-` | `media.liken.sh/ca-` |
| `ClusterTrustBundle` | `display.liken.sh:api:<serial>` | `audio.liken.sh:api:<serial>` | `media.liken.sh:api:<serial>` |
| Bundle label, value `"true"` | `display.liken.sh/api-ca` | `audio.liken.sh/api-ca` | `media.liken.sh/api-ca` |
| Compromise annotation | `display.liken.sh/compromised` | `audio.liken.sh/compromised` | `media.liken.sh/compromised` |
| Client `ClusterRole` | `display-api-client` | `audio-api-client` | `media-api-client` |
| `ValidatingAdmissionPolicy` of the requests | `display-api-certificate-requests` | `audio-api-certificate-requests` | `media-api-certificate-requests` |
| `ValidatingAdmissionPolicy` of the bundles | `display-api-trust-bundles` | `audio-api-trust-bundles` | `media-api-trust-bundles` |
| Viewer `ClusterRole` | `display-capture-viewer` | `audio-capture-viewer` | `media-capture-viewer` |
| Signer `Lease` in `<ns>` | `display-api-signer` | `audio-api-signer` | `media-api-signer` |
| Capture `DaemonSet` and its `ServiceAccount` | `display-capture` | `audio-capture` | none |
| DNS name of the capture leaf on a node | `<node>.display-capture` | `<node>.audio-capture` | none |
| Capture ports | `capture` 9201, mutual TLS; `metrics` 9200, plain HTTP | the same | none |

`mqtt-operator` and `library-operator` keep their signer names, their
`Secret`s, their bundle labels, their annotations, their settings, and
their `Event` reasons. `mqtt-operator` gains the annotation
`mqtt.liken.sh/compromised`.

Each leaf of these signers names the pod's namespace and
`ServiceAccount`, and nothing else about the pod. Its URI SAN is
`spiffe://<domain>.liken.sh/ns/<namespace>/sa/<serviceAccount>`, and
its common name is `system:serviceaccount:<namespace>:<serviceAccount>`,
as in `mqtt-operator`. A signer issues two kinds of leaf:

- **A serving leaf** goes to a pod of the domain's own, which the
  decision function knows by its namespace, `<ns>`, and its
  `ServiceAccount`. It has `ExtKeyUsageServerAuth` and
  `ExtKeyUsageClientAuth`, and the DNS names that the domain's clients
  check. An API's names are the forms of its `Service` name and
  `localhost`: `display-api`, `display-api.<ns>`,
  `display-api.<ns>.svc`, `display-api.<ns>.svc.cluster.local`, and
  `localhost`, and the same forms for `audio-api` and `media-api`.
  `localhost` is for a client of a port-forward, which the guides show
  as `curl https://localhost:8443`. A capture server's name is
  `<node>.display-capture` or `<node>.audio-capture`, where `<node>` is
  the `spec.nodeName` of its request. The API reaches each capture
  server by its pod IP and not through a `Service`, and dials it with
  the `ServerName` of the node that it means to reach. The signer
  checks that the pod runs on the node that the request names, and the
  admission policy allows the request only from that node's kubelet.
  So a capture pod on one node cannot answer for another node.
- **A client leaf** goes to any other pod whose `ServiceAccount` may
  `use` the signer, which a binding to the client `ClusterRole`
  grants. It has `ExtKeyUsageClientAuth` and no DNS name.

Each API signs its own leaf in memory, a serving leaf with both
usages, because its pod would wait for a signature that only it can
make. It does not wait for the `Lease` to sign it, because any replica
can read the CA's `Secret`. On a new cluster, a replica waits until
the leader has minted the CA. The signer denies a request from the
API's own `ServiceAccount` with the reason `SignedInMemory`, whose
message says to remove the projection, because a pod with that
projection would never start.

A replica that loses the signer's `Lease` stops only the signer, and
competes for the `Lease` again. The API keeps serving with the leaf
that it signed. The default of `kubernetes/election` exits the
process, which would end each capture and stream that the replica
serves, for example when the API server is unreachable for longer
than the renewal deadline. The write guard of the signer's client
refuses each write once the last renewal is older than the renewal
deadline, so a signer that is still stopping cannot write after
another replica takes the `Lease`. `media-api` runs the full build of
`media-operator`'s program, because the pod build leaves out the
leader election.

Each projection sets `keyType: ECDSAP384` and `maxExpirationSeconds`
to the leaf lifetime of the signer's setting. The API server sets an
absent `maxExpirationSeconds` to 86400, so without it each leaf would
last 24 hours. It accepts from 3600 to 7862400 seconds (91 days). The
`keyType`s that the API accepts in `k8s.io/api` v0.37.2 are `RSA3072`,
`RSA4096`, `ECDSAP256`, `ECDSAP384`, `ECDSAP521`, and `ED25519`, and
P-384 is the strongest default that root plan 96 allows among them.

Each `ValidatingAdmissionPolicy` allows a request for its signer name
only from the kubelet of the node that the request names, as
`mqtt-operator/deploy/admission-policy.yaml` does. A request does not
record who created it, so without the policy a principal with
`create` on `podcertificaterequests` could name another node's pod.

The API's `ClusterRole` gains these rules, as `mqtt-operator/deploy/rbac.yaml`
has them: `get` on `pods` in every namespace, `get`, `list`, and
`watch` on `podcertificaterequests`, `update` on
`podcertificaterequests/status`, `sign` and `attest` on `signers` with
the signer's name, and `get`, `list`, `watch`, `create`, `patch`, and
`delete` on `clustertrustbundles`. The API server accepts a bundle
with a signer name only from a principal that may `attest` for it, so
a create is limited to the API's own signer. RBAC limits a verb to an
object only by its name, and a bundle is cluster-scoped, so the rule
grants `delete` on every bundle. The `ValidatingAdmissionPolicy` of
the bundles in the table lets the API's `ServiceAccount` delete only a
bundle with its signer name and its label. Its `Role` in `<ns>`
gains the CA's `Secret`, the `Lease`, and `delete` on the capture
pods. Each API
already has `system:auth-delegator`, which creates
`subjectaccessreviews`. The signer keeps no watch of pods, so the
memory limit of each API does not change for it.

### The capture servers in their own pods

A pod with a `podCertificate` volume does not start until the kubelet
has the certificate, and the volume cannot be optional. Today each
capture container is in its operator's `DaemonSet` pod, with the
`declare` init container and the DRA kubelet plugin. A capture volume
there would make every claim on the node wait for the API. So each
capture server moves to a `DaemonSet` of its own, with its own
`ServiceAccount`, as the table names. Only captures then wait for the
API.

- `audio-capture` reaches PipeWire through the `hostPath`
  `/var/run/audio.liken.sh`, which the operator's pod mounts today. The
  move adds the same `hostPath` to the new pod.
- `display-capture` reads frames from the Wayland socket
  `/etc/weston/wayland-capture`, which weston's layout module opens in
  the pod's `weston-config` `emptyDir`. The socket is not in the
  runtime directory, because CDI mounts that directory into every
  consumer, and a consumer must not capture the screen. So the layout
  module will open the socket in a `hostPath` directory that CDI does
  not mount, and `display-capture` will mount it. `display-capture`
  takes its render node through a `ResourceClaimTemplate` of its own
  with the device class `display-render`, because render nodes are
  shareable. On a machine with two GPUs, the claim cannot require the
  compositor's GPU. Frames reach the encoder through `wl_shm`, so the
  encoder still works on the other GPU, at the cost of a copy.

Each capture server serves its captures on the port `capture` with
mutual TLS, and requires a client certificate. It accepts only a chain
to its domain's CA whose URI SAN names the API's `ServiceAccount`,
`display-api` or `audio-api` in `<ns>`. It serves `/metrics`,
`/healthz`, and `/readyz` on the port `metrics` over plain HTTP, as
each API's probes do today. The kubelet and Prometheus have no client
certificate, and these routes give out no frame or sound. So the
liveness probe and the `PodMonitor` use the `metrics` port, and the
`PodMonitor` loses its `insecureSkipVerify`. The capture container no
longer needs `create` on `tokenreviews`.

After a reboot, a capture pod waits for its API to start and sign.
When the API's pod crashed, its `Lease` stays held for 30 to 41
seconds after the last renewal, as `kubernetes/election` sets it, and
the kubelet retries the mount after a backoff of up to 2 minutes.

### `media-api` and its siblings

`media-api` signs its own leaf in memory from the media CA, and
presents it when it calls `display-api` or `audio-api`. `display-api`
and `audio-api` accept a client leaf from the media signer as well as
from their own, through a `clusterTrustBundle` projection of
`media.liken.sh/api` with `optional: true`. `media-api` reads the
serving CAs of `display-api` and `audio-api` through projections of
their signers with `optional: true`. So `media-api` starts on a
cluster that has no `audio-operator` or no `display-operator`, and
`display-api` and `audio-api` start with no `media-operator`. A
`SubjectAccessReview` for the `ServiceAccount` `media-api` still
decides what it may do.

### How an API authenticates a caller

Each API accepts these credentials on its public port, with
`VerifyClientCertIfGiven`:

- A client certificate from the API server's client CA, as today,
  from the `ConfigMap` `kube-system/extension-apiserver-authentication`.
  The user is the common name, and the groups are the organizations.
  This is a person's kubeconfig certificate.
- A client leaf from its domain's signer, or from the media signer.
  The API reads the namespace and the `ServiceAccount` from the URI
  SAN. The user is `system:serviceaccount:<namespace>:<serviceAccount>`,
  and the groups are `system:serviceaccounts`,
  `system:serviceaccounts:<namespace>`, and `system:authenticated`,
  which are the user and groups that a `TokenReview` gives for that
  `ServiceAccount`'s token.
- A bearer token, which the API sends to the API server in a
  `TokenReview`, as today. A person whose kubeconfig has no
  certificate uses this.

The listener verifies a chain against every CA at once. For each
request, the API then finds which pool, as it is now, contains the
root of the chain: the client CA, or the current CAs of one signer. A
connection stays open after its handshake, and in that time a CA can
retire, or leave the bundles after a compromise. That pool chooses the
mapping. A chain to the client CA is a person's certificate, and a
chain to a signer's CA is a `ServiceAccount`'s leaf of that signer's
domain. A chain to neither pool names nobody, and the request goes on
to the bearer token. Each API server also sets an `IdleTimeout`, so an
idle connection closes and its next request makes a new handshake. So
a leaf of a retired or compromised CA is never read as a kubeconfig
certificate, and a certificate of one CA is never read as another
kind. The `SubjectAccessReview` after authentication does not change.

### The plugins and the pods of the guides

`kubectl liken display`, `audio`, and `media` read the CAs from the
`ClusterTrustBundle`s of their own signer, with the field selector
`spec.signerName=<signer name>` and the bundle label. The `media`
plugin needs only the media bundles, because it requests only the
`media` routes, and `media-api` fetches the screen and the sound
itself.

The API server binds `system:cluster-trust-bundle-discovery`, which
reads every `ClusterTrustBundle`, to the group `system:serviceaccounts`
only. A person who authenticates with a kubeconfig is not in that
group: on `liken-1`, `kubectl auth can-i list clustertrustbundles` as a
user in `system:authenticated` answers `no`. So each viewer
`ClusterRole`, `display-capture-viewer`, `audio-capture-viewer`, and
`media-capture-viewer`, gains `get` and `list` on
`clustertrustbundles`. A bundle contains only CA certificates, which
are public. A rule's `resourceNames` does not apply to `list`, so the
rule cannot name the bundles. A bundle is cluster-scoped, so this rule
takes effect only through a `ClusterRoleBinding`. A person whom a
`RoleBinding` grants a viewer role in one namespace cannot read the
bundles, and the plugins fail for that person. The guides of the
plugins, `guides/screenshot.md`, `guides/listen.md`, and
`guides/record.md`, say so.

The pods in `display-operator`'s `guides/screenshot.md`,
`audio-operator`'s `guides/listen.md`, and `media-operator`'s
`guides/record.md` mount the CA `ConfigMap` as a projected source,
and so must run in `liken-system`. They will mount a
`clusterTrustBundle` projection of the signer, so they can run in any
namespace.

### TLS settings

Every server and client of these operators uses the same settings,
which each API `Deployment` and each capture `DaemonSet` read from
environment variables:

| Variable | Default | Values |
|---|---|---|
| `TLS_MIN_VERSION` | `1.3` | `1.3`, `1.2` |
| `TLS_KEY_EXCHANGE_GROUPS` | `X25519MLKEM768,SecP256r1MLKEM768,SecP384r1MLKEM1024` | those, `x25519`, `secp256r1`, `secp384r1`, `secp521r1` |

The names are those of the IANA TLS Supported Groups registry,
compared without case, so the values that `library-operator` accepts
for `GOSSIP_KEY_EXCHANGE_GROUPS` are also valid here. The hybrid
groups exist only in TLS 1.3. So a component refuses to start with
`TLS_MIN_VERSION=1.2` and no classical group, because no TLS 1.2
handshake could complete. An owner whose `curl`, browser, or
Prometheus has no ML-KEM adds a classical group.

The signer's settings are in each API `Deployment`, with the names
that `mqtt-operator` uses:

| Variable | Default |
|---|---|
| `CA_KEY_TYPE` | `ML-DSA-87`, or `ECDSAP384` |
| `CA_LIFETIME` | `2160h` (90 days) |
| `CERTIFICATE_LIFETIME` | `168h` (7 days), from `1h` to `2184h` |
| `BUNDLE_PROPAGATION` | `10m` |

### The CA's algorithm

The CA signs with ML-DSA-87 by default, and `CA_KEY_TYPE` lets the
owner choose `ECDSAP384`. Root plan 96 makes ML-DSA-87 the default
where every verifier is `liken`'s own code. Here each server and
client is Go 1.27, and so is each plugin. A person's `curl` verifies
the chain when its OpenSSL is 3.5 or newer. An owner whose `curl`,
browser, or Prometheus cannot verify ML-DSA sets `ECDSAP384`.

`mqtt-operator` defaults to P-384 for a reason that does not apply
here. Mosquitto's OpenSSL refuses to present a chain whose signature
algorithm the client did not offer, and Go's `crypto/tls` does not
offer ML-DSA. A Go server does not make that check. On 2026-12-05 a Go
1.27.4 program completed a mutual TLS handshake over `net.Pipe` with
an ML-DSA-87 CA and P-384 leaves on both sides, and negotiated TLS 1.3
with `X25519MLKEM768`.

The evidence for the API server, on 2026-12-05:

- Go 1.27.4 mints an ML-DSA-87 CA and signs a P-384 leaf with it.
- go1.26.10, the toolchain of k3s v1.37.2+k3s1, parses both with
  `x509.ParseCertificate`, with no error, and reports the signature
  algorithm as unknown.
- OpenSSL 3.5.5 verifies the chain.
- On the testbed `liken-1`, which runs k3s v1.37.2+k3s1, the
  `ClusterTrustBundle` of `library.liken.sh/gossip` contains an
  ML-DSA-87 CA, and a `Catalog` reports `GossipSecured` `True` with
  the reason `MutualTLS`. So the API server accepted the ML-DSA
  bundle, and accepted leaves that the ML-DSA CA signed in
  `PodCertificateRequest` status. The first drill confirms this for
  these signers.

The guides run `curlimages/curl:8.23.0`, which `toolchains/images.toml`
pins by tag only. The repository does not record the OpenSSL version
of that image, so the first drill checks that its `curl` verifies an
ML-DSA chain and offers `X25519MLKEM768`.

### Metrics

Each component counts handshakes on each of its servers, under root
plan 65's rules:

- `display_tls_handshakes_total{listener, group}`, and the same with
  the prefixes `audio_` and `media_`. `listener` is `api` or `capture`.
  `group` is the negotiated group's name in the IANA registry.
- `display_tls_handshake_failures_total{listener}`, and the same for
  `audio_` and `media_`. A client that offers no group of the setting
  shows here.

Each hop has a server in one of these components, so the clients
count nothing. `display_api_certificate_expiry_seconds`,
`audio_api_certificate_expiry_seconds`, and
`media_api_certificate_expiry_seconds` stay, and report the leaf that
the API signed in memory. `display_capture_ready` and
`audio_capture_ready` stay.

### What is removed, and the upgrade

These are removed: the code that mints the CAs and the leaves, the
renewal timers, the self-signed leaves of the capture servers, the
owner-supplied serving leaves of `display-api` and `audio-api`, the
`Secret`s `display-api-tls`, `audio-api-tls`, `media-api-tls`,
`display-capture-server`, and `audio-capture-server`, the projected
tokens between pods, the capture containers in the operators'
`DaemonSet`s, and the rules that read and write these objects.

The APIs created these `Secret`s at run time, so removing them from
the manifests does not delete them. `audio-api` and `media-api` delete
their old `Secret`s when they start. `display-api` watches its old
`Secret`s from the replica that holds the signer's `Lease`, and
deletes each one again when it reappears. Each API's `Role` names its
old `Secret`s with `delete`.
Neither `display-api` nor `audio-api` supports a serving leaf that the
owner brings, such as one from cert-manager, because each API signs
its own leaf from its signer. `display-api` does not delete a
`display-api-tls` that has no `ca.key`, and `audio-api` does not
delete an `audio-api-tls` that has no `ca.key`, because such a
`Secret` is the owner's, and a controller of the owner would write it
again. Each install guide says that the API no longer reads it, and
that the owner can delete it.

For one release, each API also writes the CA certificates of its
signer's bundles into its `ConfigMap` `display-api-ca`,
`audio-api-ca`, or `media-api-ca`. A plugin of an older release, and
a `media-api` of an older release, read that `ConfigMap` to verify an
API's serving leaf. An older `media-api` sends a bearer token, which
the APIs of this plan still accept. So the upgrade order is
`display-operator` and `audio-operator`, then `media-operator`. A
`media-api` of this release next to a `display-api` or `audio-api` of
an older release fails its handshakes, because the older API does not
trust the media signer. The release after this one removes the
`ConfigMap`s and deletes them. The install guides say to update the
plugins with the operators.

During the rollout, the new API and an old capture container do not
trust each other's CA, so captures on a node fail until its
`display-capture` or `audio-capture` pod starts.

## Alternatives set aside

- **A signer of its own in each operator.** It is what
  `mqtt-operator` and `library-operator` have, and each copy needs the
  same review of its final status writes, its retries, and its CA
  rotation. The package does the work once, and the operator supplies
  only what differs.
- **cert-manager.** It is one more component to install and keep
  current, and it writes each private key into a `Secret`, which the
  datastore stores unencrypted. With a `PodCertificateRequest`, the
  kubelet makes the key on the node, and the key never reaches the
  API server. Root plan 96's policy ranks a Kubernetes mechanism
  before another project's.
- **One signer for every domain of `liken`.** One CA key would then
  sign for every domain, so one compromise would cover all of them.
  The signer would also need to know the serving pods of every
  operator, and each operator would need the component that runs it.
  Each operator installs alone today.
- **P-384 for each CA.** Every verifier here can check ML-DSA-87, so
  root plan 96 makes it the default. P-384 stays as the owner's
  setting.
- **Tokens between pods, over TLS 1.3.** A token is a bearer
  credential, so a server that receives it can replay it within its
  lifetime and audience. Each request also costs a `TokenReview`.
  Mutual TLS authenticates both ends, and the check is local.
- **The signer in the operator's `DaemonSet`, behind a `Lease`.** A
  pod that projects a signer cannot run that signer, so the capture
  pods could not start on a new cluster.
- **The capture container in the operator's pod.** Every claim on the
  node would wait for the API, as "The capture servers in their own
  pods" says.
- **`media-api` with a client leaf from each sibling's signer.** A
  projection of a signer that no operator runs never gets a
  certificate, so `media-api` would not start on a cluster without
  `audio-operator` or `display-operator`.
- **Health and metrics on the capture port, with
  `VerifyClientCertIfGiven` and a check on each route.** One mistake
  in the routes would give the screen to a caller with no certificate.
  A port that requires a certificate refuses such a caller before any
  route runs.

## How the work will be proved

The unit tests run in `synctest` bubbles against
`kubernetes/apiservertest`, with connections on `net.Pipe`, as the
`testing` skill describes. A fake for other packages' tests,
`kubernetes/podcertificates/podcertificatestest/`, supplies a CA, a
leaf for a pod, and a trust bundle, so a component's test makes a
handshake without a signer.

- The signer issues a serving leaf to the domain's own pod and a
  client leaf to a permitted pod. It denies each case of the checks
  above, writes `Denied` and `Failed` once, retries a conflict and a
  failed write, and retries when the decision function asks.
- The CA is minted, renewed, rotated after its `Secret` is deleted and
  after its key type changes, and replaced after a compromise. Each
  step continues after a restart, and state under each operator's
  annotation prefix is read.
- A handshake between a `podtls` server and client with an ML-DSA-87
  CA negotiates TLS 1.3 and `X25519MLKEM768`. A client with only
  classical groups fails against the default and succeeds after the
  owner's setting adds a classical group. A setting of TLS 1.2 with
  hybrid groups only refuses to start.
- A capture server refuses a client with no certificate and a client
  leaf of another `ServiceAccount`, and serves `/healthz` on the
  `metrics` port with none. An API maps a leaf of each CA to the right
  user and groups.
- The handshake metrics change after a handshake, in a test that
  scrapes them.
- The tests of `mqtt-operator` and `library-operator` keep what they
  assert. Their tests that call `round`, `newAuthority`,
  `newGossipAuthority`, `handleCompromise`, or `signLeaf` directly are
  rewritten against the package, and the sources that they inject as
  functions over maps stay functions.

The drills run on the `lab` fleet:

- The API server accepts an ML-DSA-87 CA in each `ClusterTrustBundle`
  and the leaves it signs in `PodCertificateRequest` status.
- `openssl s_client -groups X25519MLKEM768` reaches each API through a
  port-forward and shows TLS 1.3 and the hybrid group, and
  `-groups X25519` fails until the owner's setting adds `x25519`.
- `kubectl liken display capture` and `kubectl liken media capture`
  record a screen and a player end to end, and so does the `curl` pod
  of each guide, outside `liken-system`.
- `media-api` starts on a cluster with no `audio-operator`.
- Deleting each CA `Secret` rotates the CA with no failed capture, and
  a compromise of the display CA replaces the capture pods.

## The build sequence

Each step names the files that it changes. Steps on one line run in
parallel, and no file is in two steps that run at the same time.

1. **The packages.** `kubernetes/podcertificates/`, with
   `podcertificatestest/`, `kubernetes/podtls/`, `kubernetes/Makefile`,
   and `kubernetes/README.md`. The step ends with the package's API and
   its tests.
2. **`mqtt-operator` and `library-operator`, in parallel.** Each
   replaces its signer and CA with the package, and keeps its names,
   annotations, settings, `Event`s, conditions, and metrics.
   `mqtt-operator` adds the compromise annotation and
   `CACompromiseRestartPods`, and its manual's guides describe them.
   `library-operator`'s `gossip-ca` guide keeps its procedure.
3. **`display-operator`, `audio-operator`, and `media-operator`, in
   parallel.** Each changes only its own directory: the code,
   `deploy/`, `deploy/monitoring/`, the `cli/`, the tests, the OpenAPI
   description, and the manual. `display-operator` and `audio-operator`
   move the capture server into its `DaemonSet`, and
   `display-operator` changes where weston's layout module opens the
   capture socket. `media-operator` uses the names in the table for the
   other domains, and does not edit their files. The text to update:
   - The OpenAPI descriptions of authentication:
     `display-operator/openapi.go`, `audio-operator/openapi.go`, and
     `media-operator/openapi.json`.
   - `display-operator`: `guides/install.md`, `guides/screenshot.md`,
     `reference/api.md`, `reference/metrics.md`, `reference/routes.md`.
   - `audio-operator`: `guides/install.md`, `guides/listen.md`,
     `reference/api.md`, `reference/metrics.md`, `reference/routes.md`.
   - `media-operator`: `concepts/how-the-pieces-fit.md`,
     `guides/handing-the-idle-screen-to-another-controller.md`,
     `guides/install.md`, `guides/record.md`, `reference/api.md`,
     `reference/metrics.md`, `reference/players.md`,
     `reference/plays.md`, `reference/routes.md`.

   The manual paths are under each component's `docs/content/docs/`.
   Each step runs `make -C docs skills` and `make test-docs`, which
   write the generated skills under `skills/` again.
4. **The skills and the plans.** A reference of the `operators` skill,
   `.agents/skills/operators/references/pod-certificates.md`, says
   when an operator signs pod certificates, what the package needs
   from it, and why a pod never projects its own signer. The
   `operators` skill links it from its RBAC and certificate topics.
   The `testing` skill names `podcertificatestest`. This step moves
   this plan to `completed/`, and adds the status to root plan 96.
