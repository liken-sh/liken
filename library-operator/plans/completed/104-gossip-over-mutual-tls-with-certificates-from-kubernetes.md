# 104, Gossip over mutual TLS with certificates from Kubernetes

Proposed on 2026-12-03. Built on 2026-12-03, with `corrosion`
2026.12.03-001. The drill on the `lab` fleet has not run. This plan
builds the `corrosion` part of part 1 of
[root plan 96](../../../plans/96-cryptography-after-the-2026-12-post-quantum-advisory.md),
and the part of part 2 that moves `corrosion` to a post-quantum key
exchange.

On 2026-12-04, the modes `Plaintext` and `Permissive` were removed
from the operator, and every agent gossips over mutual TLS. The
`Catalog` lost `spec.gossip.mode` and `status.gossip.mode`, and the
operator lost `GOSSIP_DEFAULT_MODE`. Each pod still has the label
`library.liken.sh/gossip-mode: MutualTLS`, which the operator reads
nowhere, because an operator of the 2026.12.03 releases counts a pod
without it as plaintext, and a rollback to that operator would start a
switch. A later change can remove the label when a rollback to those
releases no longer matters. The switch of "The setting and the
switch" is gone with them. `liken` ships k3s v1.37.2, where
`PodCertificateRequest` and `ClusterTrustBundle` are GA, so no cluster
that `liken` supports needs plaintext. On a cluster that does not
serve the kind, the pods wait for a certificate, and `GossipSecured`
is `False` with `CertificatesUnavailable`. The switch was for the move
that each installation makes once, and the drill on a home cluster
and on `liken-1` showed its faults: the order of its steps,
`GossipSecured` turning `True` before the last step, and a `PodFailed`
`Event` for a permissive copy that the switch replaced. `GossipSecured`
stays, because a member can still wait for its certificate or have it
refused, and it has the new reason `PlaintextMember` for a member that
an operator from before 2026.12.03-001 built. An installation on such
an operator upgrades to 2026.12.03-002 first and waits for
`MutualTLS`. The `corrosion` fork keeps upstream's plaintext code, so
that upstream merges stay simple, and `library-operator` no longer
configures it.

## The problem

Each namespace runs a Corrosion cluster for the catalog and another for
the progress store, and their agents gossip with `plaintext = true`
(`corrosion/config.toml`, `corrosion/progress.toml`). In that mode
`quinn-plaintext` replaces QUIC's TLS with no encryption, no peer
authentication, and an 8-byte checksum with no key. The agent checks
an incoming message only for the cluster ID, a public `u16`. So any pod
that can send UDP to a member's pod IP on 8787 or 8788 can:

- read every change to the catalog and to each person's progress;
- send a sync request that claims to have nothing, and receive the
  whole database;
- write rows under any actor ID, and win the merge with a higher
  column version;
- join the SWIM membership, or mark real members as down;
- stop the agent's gossip. `read_handshake` in `quinn-plaintext` 0.3.0
  calls `expect` on transport parameters that it cannot parse
  (`src/lib.rs:180`). quinn calls it while it holds the endpoint's
  mutex, so the panic poisons the mutex, and the agent accepts no
  gossip until it restarts.

An agent runs in each catalog copy, each progress copy, each screen
pod (an agent of each store), each library `Job` in the `walk` and
`gaps` modes, each cleanup `Job`, and each titles-place `Job`.

## The design

Kubernetes 1.37 issues a certificate to each pod. The kubelet makes
the pod's key, sends a `PodCertificateRequest` to a signer, and writes
the key and the issued certificate into a `podCertificate` projected
volume. A pod reads the signer's CA from a `clusterTrustBundle`
projected volume. Both APIs are in `certificates.k8s.io/v1` and on by
default in k3s v1.37.2+k3s1. Kubernetes has no signer for a name
outside `kubernetes.io`, so `library-operator` will be the signer.

### The identities

Each store will have its own identity, a URI SAN:

- `spiffe://library.liken.sh/ns/<namespace>/store/catalog`
- `spiffe://library.liken.sh/ns/<namespace>/store/progress`

An agent will accept a peer only with its own store's identity. So a
walk `Job`, which parses media files from outside the cluster, can
join the catalog and cannot join the progress store, and no agent can
join another namespace's stores. A screen pod will have a volume for
each identity, named `gossip-certificate-catalog` and
`gossip-certificate-progress`, so that the kubelet's messages name the
store.

An identity covers a whole store, so a member can still write rows
under any actor ID and mark other members down. This plan keeps other
namespaces and other stores out, and does not separate the members of
a store from each other.

### The signer

`library-operator` will sign for the signer name
`library.liken.sh/gossip`, in the leader.

- It will watch `PodCertificateRequest`s with that signer name through
  the reflector, and handle none until its watches of pods have
  synced. When the cluster does not serve the kind, the reflector
  retries after a backoff, and each namespace stays in plaintext until
  the list succeeds. A failed list never moves a namespace back to
  plaintext.
- A request does not record who created it, so the operator will ship
  a `ValidatingAdmissionPolicy` that allows a request for this signer
  name only from the node that runs the pod. The signer issues only
  when the pod exists, has no `deletionTimestamp`, runs on the
  request's node, carries the member label of the store that
  `spec.unverifiedUserAnnotations` names, and has a `podCertificate`
  source for that store.
- `Denied` and `Failed` are final, on a first request and on a
  refresh: the API server allows a single status write, and the
  kubelet does not ask again. So the signer will deny only a request
  for a pod that it has read and that does not qualify, with the reason
  `PodNotMember`, `UnknownStore`, `WrongNode`, or `PodGone`. When the
  pod is not in its cache, it will read the pod from the API server,
  and retry a failed read after a backoff. It retries a conflict and a
  `notBefore` refused for clock skew. It writes `Failed` only after it
  reads the request again and finds it still pending.
- The operator will not replace a member pod whose request it denied
  or failed, because a correct denial would repeat for each new pod,
  and a `Failed` from the signer's own fault, such as clock skew,
  would delete every member past the `PodDisruptionBudget`s. It will
  record the refusal in an annotation on the pod for `GossipSecured`
  and post an `Event`, and a person fixes the cause and deletes the
  pod.
- The leaf's lifetime will be the lesser of the setting and the
  request's `maxExpirationSeconds`, which the operator writes into each
  projection. The operator refuses to start with a lifetime under an
  hour, which the API server refuses. `notBefore` will be a minute
  before now, for peers whose clocks are behind, and `beginRefreshAt`
  at two thirds of the lifetime. The leaf will have the client and
  server usages, and the signer will return the leaf alone, because
  each peer has the CA from the bundle, and the ML-DSA-87 CA would add
  about 7.6 KB to each handshake.
- The CA will have no name constraints, because webpki refuses every
  certificate under a URI name constraint.

The kubelet starts to refresh a certificate at two thirds of its
lifetime, so the stores keep working through an operator outage of up
to a third of the leaf's lifetime: about 2 days with the default of 7
days. A pod created while the operator is down waits in
`ContainerCreating`, and up to 2 more minutes after the operator
returns, the longest backoff of the kubelet's mount.

### The CA

- The CA will be in the `Secret` `library-gossip-ca` in the operator's
  namespace, which the operator reads and writes through a namespaced
  `Role`. The operator will mint the CA when none exists, post an
  `Event` on the `Secret`, and publish its certificate as a
  `ClusterTrustBundle` named `library.liken.sh:gossip:<serial>`, with
  the signer name. Each pod will select bundles by signer name.
- The CA will sign with ML-DSA-87, which every verifier, the fork's
  rustls on `aws-lc-rs`, accepts over a P-384 leaf. ML-DSA depends on
  lattices alone, and webpki has no composite signature that would add
  a classical half, so the CA will live 90 days by default. The build
  will confirm that k3s v1.37.2's API server, built with go1.26,
  accepts the bundle, and will fall back to P-384 if it does not.
- The leaf will be P-384 (`ECDSAP384`) by default. The leaf only has to
  hold for the moment of a handshake, and the hybrid key exchange
  carries the post-quantum protection of the traffic.
- A rotation will have no gap. The operator will publish the new CA in
  the bundle, wait for the bundle to reach the pods, then issue from
  the new CA, and remove the old CA when the last leaf it issued has
  expired. The kubelet gives no signal when it has written a pod's
  bundle, so the wait is a deadline, and a pod whose kubelet is down
  for longer refuses the new leaves until its kubelet returns. The
  operator will record each step as an annotation on the `Secret`, so
  a restart continues the rotation, and post `GossipCARotationStarted`,
  `GossipCAIssuingFromNew`, and `GossipCARetired`.
- The operator will renew the CA at two thirds of its lifetime. A
  person starts a rotation early by changing the CA's key type, which
  is also how a cluster moves to a new algorithm, or by deleting the
  `Secret`.
- For a compromise, a person sets the annotation
  `library.liken.sh/compromised` on the `Secret`. The operator will
  remove the old CA from the bundle, mint a new one, and delete every
  member pod at once, `Job`s included, without eviction, because the
  members can no longer gossip with each other and plan 103's rollout
  would wait on each copy. Gossip stops until the new pods have
  certificates, and the durable copies keep their rows on disk. The
  operator then removes the annotation and posts
  `GossipCACompromiseHandled`.

Any principal that can read every `Secret` can read the CA's key, and
so can `bluetooth-operator`, whose `Role` reads every `Secret` in
`liken-system`. The install page will say so. Narrowing those rules,
such as `git-csi-driver`'s cluster-wide rule on `Secret`s, is left to
a later change.

### The operator's settings

The operator reads its settings from environment variables in
`deploy/operator.yaml`:

| Variable | Default |
|---|---|
| `GOSSIP_DEFAULT_MODE` | `MutualTLS`, for a namespace with no `Catalog` |
| `GOSSIP_CA_KEY_TYPE` | `ML-DSA-87` |
| `GOSSIP_CA_LIFETIME` | `2160h` (90 days) |
| `GOSSIP_LEAF_KEY_TYPE` | `ECDSAP384` |
| `GOSSIP_LEAF_LIFETIME` | `168h` (7 days), at least `1h` |
| `GOSSIP_KEY_EXCHANGE_GROUPS` | `X25519MLKEM768,SECP256R1MLKEM768` |
| `GOSSIP_BUNDLE_PROPAGATION` | `10m` |

The signer will need `get`, `list`, and `watch` on
`podcertificaterequests`, `update` on `podcertificaterequests/status`,
`sign` and `attest` on `signers` for its signer name, and `get`,
`list`, `watch`, `create`, `update`, and `delete` on
`clustertrustbundles`. The `Role` will grant `get`, `list`, `watch`,
`create`, and `update` on the CA's `Secret`.

### The pods

In a namespace in `MutualTLS`, each pod with an agent will get its
`podCertificate` volumes, with `credentialBundlePath`, which writes the
key and the certificate to one file, and a `clusterTrustBundle` volume.
Only the agent's container will mount them, and never with `subPath`,
which the kubelet does not update. A pod in a `Plaintext` namespace
gets no certificate. The pod will set `GOSSIP__PLAINTEXT=false` and the
agent's TLS settings in its environment, because the image's
`config.toml` sets plaintext and that setting wins over a `tls`
section. Each pod carries the label `library.liken.sh/gossip-mode`
with its mode.

### The fork

The `corrosion` fork will first be rebased onto upstream's newest
`main`, and will then take these commits, in this order. The `liken`
branch will get a CI job that runs the fork's tests, because the
commits that stay on the stack have no upstream pull request to run
them, and the stack table in `liken/README.md` gets a row for each.

1. **Scope.** The fork's `AGENTS.md` and `liken/README.md` will add
   security to what the fork is for. This joins the bottom commits.
2. **`quinn-plaintext`.** The crate's source will be copied into the
   fork as `crates/quinn-plaintext`, with its MIT license, and
   `[patch.crates-io]` will point to it, because upstream has not
   changed since 2025-08-27. The copy will return a transport error in
   place of the `expect`, and depend on `quinn-proto` without its
   default features, which enable rustls's `ring` provider. A test
   will send the datagram before the fix and show the panic.
3. **Post-quantum key exchange.** Every crate that uses rustls will
   move from `ring` to `aws-lc-rs`, so a single provider is linked. A
   setting in `TlsConfig` will name the key exchange groups as one
   comma-separated string, because the fork's environment parser has
   no list separator. Its default is `X25519MLKEM768,SECP256R1MLKEM768`
   on the server and the client, with no classical group, because
   every peer is this binary, and no group without a classical half,
   because root plan 96 rules that out.
4. **Identity.** A setting in `TlsConfig` will name the peer's expected
   URI SAN. Each side will check the peer's certificate against the CA
   and the SAN, and skip the check of a DNS name, because agents dial
   each other by IP. The agent will read the key and the certificate
   from the one bundle file. In `MutualTLS`, the agent refuses to start
   without a client CA or with `tls.insecure`.
5. **Reload.** The agent will watch each mount directory with inotify,
   and reload when the kubelet renames `..data`. It will open the watch
   before its first read, read every file again after an overflow, and
   keep the old configuration when a file does not parse. A new key
   and a new bundle take effect at the next handshake. After a new
   bundle, the agent closes each connection whose peer no longer
   verifies, and it closes each connection at its peer certificate's
   `notAfter`.
6. **Modes on one port.** quinn chooses a connection's initial keys by
   the QUIC version in its first packet, before the application sees
   the connection. So TLS gossip will use a private QUIC version,
   outside the versions that quinn accepts by default, and plaintext
   will keep version 1, which today's agents send. A wrapper around
   quinn's crypto configuration will choose TLS or plaintext by the
   version. The agent will have three modes:
   - `Plaintext` lists version 1 only, as today.
   - `Permissive` lists both versions and accepts both. It dials TLS
     first, and dials plaintext when the peer answers with Version
     Negotiation, which quinn reports after one round trip.
   - `MutualTLS` lists the private version only, so no plaintext code
     runs.

   SWIM and sync use a separate connection for each direction, so two
   peers can use different modes.
7. **Metrics.** The agent will report the `notAfter` of its
   certificate, the CAs it has loaded, the reloads that fail, the peers
   refused by reason, and the connections by mode and key exchange
   group. No label names a peer's IP or SAN, because the metrics port
   is open to every pod.

The fork's release will be pinned in `toolchains/images.toml` before
the operator's change lands.

### The setting and the switch

The `Catalog` will get `spec.gossip.mode`, with the values `MutualTLS`,
the default, and `Plaintext`, and `status.gossip.mode`, with
`Plaintext`, `Permissive`, and `MutualTLS`, which `kubectl get catalog`
shows in the column `GOSSIP`. The operator derives the status from the
labels of the running members, so a restart of the operator continues
a switch. A member with no label, from an older operator, counts as
`Plaintext`.

The switch from `Plaintext` to `MutualTLS` will use plan 103's rollout
for the durable copies: one copy at a time, copy 0 last, the next only
when the last is ready and caught up, with the `PodDisruptionBudget`s
in force. A plaintext member can reach a permissive copy, so only the
copies need the permissive mode:

1. Each durable copy moves to `Permissive`.
2. The operator replaces each screen in `MutualTLS`, and each new `Job`
   starts in `MutualTLS`. Each running plaintext `Job` finishes in its
   own mode.
3. When no member runs `Plaintext`, each durable copy moves to
   `MutualTLS`.

A switch to `Plaintext` runs the same steps in reverse. Each screen is
replaced once, which interrupts what it plays.

Each installation makes the switch once, and it is open to today's
attacks until it ends: a permissive copy accepts plaintext from any
pod, and any pod can answer a TLS dial with Version Negotiation to get
a plaintext connection. A `Job` runs for 2 hours at most, so the
window is a few hours.

An upgrade switches each namespace that has not chosen `Plaintext`. To
roll back to an older operator, the owner first sets `Plaintext` and
waits for `status.gossip.mode` to show `Plaintext`, because an older
operator starts plaintext copies that a `MutualTLS` copy refuses.

### Conditions, Events, and metrics

The `Catalog` will get the condition `GossipSecured`. It is `True`
with the reason `MutualTLS` when every member runs `MutualTLS`. When
it is `False`, the reason is the first of these that applies:

1. `CertificatesUnavailable`: the cluster does not serve
   `podcertificaterequests`.
2. `CertificateDenied`: the signer denied or failed a member's
   request. The message names the pod.
3. `CertificatePending`: a member has waited more than 2 minutes for
   its certificate, or its certificate expires in less than a sixth of
   its lifetime.
4. `Switching`: the message names the step, the direction, and the
   members left.
5. `Plaintext`: the owner chose `Plaintext`.

The operator will post an `Event` for each transition through
`Recorder.SetCondition`, and an `Event` on the pod, whose message names
the request, for each request that it denies or fails, because the
request is deleted after 15 minutes. The condition's description
will say that `GossipSecured` covers gossip only, and that the progress
store also takes writes from the MQTT bus, which root plan 96 secures
separately.

The operator will report the requests it issues, denies, and fails,
the CA's `notAfter`, and the step of a rotation. A new `PodMonitor`
will scrape the progress copies, as `podmonitor-catalog.yaml` scrapes
the catalog copies.

The progress role clears a mark from the broker 24 hours after the
press (`progressmark.go`). It will clear a mark only while its agent
has a peer alive, so a mark written while gossip is down is not only
on copy 0's disk.

### The manual

- The `Catalog` reference gets the field, the status, the column, and
  the condition, from the CRD's descriptions.
- The catalog guide and the `library:catalog` skill say how gossip is
  secured, how to choose `Plaintext`, what the switch replaces, and how
  to roll back. "The cost of a release" says that a release with a
  switch replaces each copy twice and each screen once.
- The install page lists the variables, the RBAC, the admission
  policy, and who can read the CA's key.
- A new guide covers a rotation and a compromise, with the commands.
- A new `guides/troubleshoot.md` covers a pod that waits for its
  certificate, a denied request, `CertificatesUnavailable`, and a
  switch that does not finish.
- `reference/metrics.md` gets the new metrics, and `small-machines.md`
  the measured memory of the agents on `aws-lc-rs`.
- The comments in `corrosion/config.toml` and `corrosion/progress.toml`
  that say gossip carries no TLS change with the code. `local/catalog`
  and `local/progress` stay plaintext, because they run on one machine.

## Alternatives set aside

- **A signer in its own `Deployment`.** It would keep signing when the
  operator's reconcile fails, but the 7-day leaf gives about 2 days to
  fix the operator, and a second `Deployment` is another thing to
  install and run.
- **Replacing every member at once.** Each durable copy would have to
  start again on its own node, and the operator does not pin a copy to
  a node.
- **A second port for TLS.** It would need a second endpoint and a
  second `Service` port, and it would stay after the switch.
- **A list of the peers that may use plaintext.** The operator would
  write the IPs of the plaintext members into each permissive copy,
  which closes the window of the switch, for a move that each
  installation makes once.
- **Cross-signing the new CA with the old.** It would remove the wait
  of a rotation, at the cost of a second ML-DSA-87 certificate in each
  handshake.
- **Certificates in `Secret`s that the operator writes for each pod.**
  The operator would have to know each pod's identity before the pod
  exists, and replace each `Secret` before it expires. Kubernetes does
  both, with a key that never leaves the node.
- **cert-manager.** `liken` does not ship it, and its
  `CertificateRequest` flow keeps each private key in a `Secret`.
- **`NetworkPolicy` and WireGuard between nodes.** Root plan 96 adds
  both. They decide which pods can reach the gossip ports, but they do
  not tell a store which agent sent a change, and `NetworkPolicy` is
  enforced only when the `network-policy` feature is on.
- **An IP SAN for each pod.** A `PodCertificateRequest` does not carry
  the pod's IP, and a pod's IP changes with each restart.
- **ML-KEM-1024 alone.** It depends on lattices alone, which root plan
  96 rules out.

## How the work will be proved

- The signer's tests will run against the fake API server:
  - a request for a member is issued with the identity, the lifetime,
    and the leaf alone;
  - a request for a pod of another store, on another node, or not a
    member, is denied with its reason;
  - a request that arrives before its pod is in the cache is issued,
    and never denied;
  - a conflict or a refused `notBefore` is retried;
  - a rotation keeps both CAs in the bundle until the old CA's last
    leaf expires and continues after an operator restart, and a
    compromise removes the old CA and deletes every member.
- The switch's tests will show each step, a restart of the operator in
  each step, and that no copy runs `MutualTLS` beside a `Plaintext`
  member.
- The fork's tests will start agents in one process with certificates
  from a test CA. A peer with the right SAN joins. A peer with another
  store's SAN, another namespace's SAN, or another CA is refused. A
  bundle replaced the way the kubelet writes it is used by the next
  handshake, and closes a connection whose peer no longer verifies. A
  permissive agent gossips with a plaintext agent and with a TLS agent.
  A test sets the key exchange groups and asserts the negotiated group.
  The plaintext datagram no longer stops gossip.
- Before the drill, a test runs the current release's agent beside the
  rebased fork's agent in plaintext and in the permissive mode.
- The memory of a screen pod's two agents is measured before and after
  commit 3.
- A drill on the `lab` fleet will:
  - upgrade from the current release, and show each namespace switch
    with gossip throughout, `GossipSecured` become `True`, and each
    person's progress intact;
  - switch back to `Plaintext`, and roll back to the older operator;
  - show a pod from another namespace refused on 8787, and a request
    from a pod's service account refused by the admission policy;
  - run a walk `Job` that waits for its certificate and hands off;
  - with a leaf lifetime of one hour, restart a kubelet and stop the
    operator for longer than the margin, and show the stores recover;
  - rotate the CA with no gap in gossip, and run the compromise
    procedure;
  - confirm that the API server accepts the ML-DSA-87 bundle.
