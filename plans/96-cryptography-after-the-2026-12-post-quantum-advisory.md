# 96, Cryptography after the 2026-12 post-quantum advisory

Proposed on 2026-12-03. Parts 1 to 3 are partly built, and part 5 is
built but for the `ci` check.

## The problem

On 2026-12-02 the NSA told the owners and vendors of national
security systems to move to post-quantum cryptography now, in a
[press release](https://www.nsa.gov/Press-Room/Press-Releases-Statements/Press-Release-View/Article/4662430/nsa-advises-immediate-transition-to-post-quantum-cryptography-to-protect-nation/)
and an advisory,
[PP-26-4956, "Immediate Actions to Push Toward Post-Quantum"](https://media.defense.gov/2026/Dec/01/2004039413/-1/-1/0/CSA_Immediate_Actions_Push_Toward_PQC.PDF).
The release says that "Frontier SI companies" disclosed "recent
discoveries that impact the security of some cryptographic systems
currently in use". It names no company and no algorithm. The advisory
tells an organization to inventory where it uses cryptography, move
TLS to 1.3 with a hybrid post-quantum key exchange (RFC 10024), stand
up post-quantum roots of trust, re-sign software and firmware, turn
on what its software already supports, and isolate what it cannot
change. Its inventory step flags every curve other than P-384 and
P-521, and EdDSA. The release names firmware signatures and hardware
roots of trust as the hardest part, because a device keeps its
algorithms for its whole life.

These readings in the coverage of 2026-12-02 and 2026-12-03 matter for
`liken`, and neither is confirmed by the NSA:

- Anthropic published lattice cryptanalysis on 2026-11-30, which it
  says lowers "long-term confidence in structured lattices". ML-KEM
  and ML-DSA are structured lattices. Reviewers call the attack far
  more expensive than the known ones.
  ([VentureBeat](https://venturebeat.com/security/nsa-cites-ai-discoveries-in-encryption-warning-as-a-cryptographer-says-the-threat-may-not-require-quantum-computers))
- Filippo Valsorda reads the advisory's list of curves as a sign that
  256-bit curves (P-256, X25519, Ed25519) are weaker than assumed,
  possibly without a quantum computer. The same article reports this.

So neither a classical algorithm alone nor a lattice algorithm alone
is a safe default for something that must stay secure for years. A
hybrid stays secure while either half holds. A hash-based signature
(LMS, XMSS, SLH-DSA) depends only on its hash function.

A survey of the repository on 2026-12-03 found where `liken` uses
cryptography and how. The largest exposure is traffic on the pod
network with no encryption. That comes first, because a recording of a
plaintext link needs no cryptanalysis. The survey also found problems
with no cryptographic algorithm in them, and each is an open problem in
the component that owns it:

- [A `Secret` is stored unencrypted in the datastore](../liken/plans/open-problems/a-secret-is-stored-unencrypted-in-the-datastore.md).
- [Every machine carries the keys of the whole cluster identity](../liken/plans/open-problems/every-machine-carries-the-keys-of-the-whole-cluster-identity.md).
- [The images a manifest runs are pinned by tag only](../ci/plans/open-problems/the-images-a-manifest-runs-are-pinned-by-tag-only.md).
- [Any pod can start a scan through the inbound webhook](../library-operator/plans/open-problems/any-pod-can-start-a-scan-through-the-inbound-webhook.md).

## Policy

These rules decide each choice below, and each component follows them
in new code.

- **`liken` changes only what it is in charge of.** That is the
  cryptography that `liken` mints, ships, or configures: its keys and
  certificates, its servers and clients, its defaults, its releases,
  and its build. A key, URL, or device that a person brings is theirs
  to choose, and `liken` does not refuse or replace it.
- **The cluster owner decides each cluster's cryptography.** Each
  algorithm, key type, and protocol setting that `liken` uses in a
  running cluster is a field that the owner can change, with a
  default from `liken`. Each key that `liken` mints has a rotation
  procedure that the owner runs, and that procedure is also how a
  cluster moves to a new algorithm. `liken` fixes no choice at mint
  time that the owner cannot undo later.
- **Each default is the most post-quantum choice that its verifiers
  support.** An owner who needs an older client to connect can lower
  a setting. `liken` does not lower it for them.
  - Key exchange is a hybrid of ML-KEM and a classical exchange,
    because the 2026-11-30 results put lattices alone in doubt and
    the advisory puts 256-bit curves alone in doubt. TLS is 1.3.
  - A key that `liken` mints signs with ML-DSA-87 where every
    verifier is `liken`'s own code. Where an upstream verifier cannot
    check ML-DSA yet, the default is P-384, the CNSA 1.0 curve, and
    the default moves to ML-DSA when the verifier can. P-256, Ed25519,
    and RSA are not defaults.
  - A signature that people and machines check for years carries a
    hash-based half beside a classical half, and both must verify. A
    hash-based signature depends only on its hash function, so neither
    a lattice result nor a curve result weakens it.
  - Traffic between pods that `liken` sends is encrypted and
    authenticated by default.
- **Content digests stay SHA-256.** A pin, an OCI digest, and a
  `release.yaml` entry are addressed by SHA-256. OCI requires it, and
  no known attack, quantum or classical, makes a SHA-256 collision
  practical. A new signature scheme hashes with SHA-384 or SHA-512, as
  CNSA 2.0 requires.

## Where `liken` uses cryptography

On 2026-12-03 we surveyed every component, the `corrosion` fork, CI,
and the release channel. The table lists the algorithms `liken` chose
at the time, with later updates where dated. See “The work” below
for progress since then and `liken/k3s/VERSION` for the current k3s pin.

We left out content hashes used as names or cache keys, HMAC on
webhooks, and `crypto/rand` for request IDs because none of them
needs a change.

| Use | Where | At the survey or date shown | Exposure |
|---|---|---|---|
| Cluster identity: the CAs, `service.key`, the join token, the admin kubeconfig | `liken/identity/mint.go`, `kubeconfig.go` | ECDSA P-256. The CAs last ten years and the admin certificate one year. No rotation code. An adopted cluster keeps k3s's own CAs | Forgery of any cluster identity for ten years. The keys are unencrypted on every machine and install stick |
| k3s TLS (API server, kubelet, etcd) | k3s v1.37.2+k3s1, built with go1.26.10 | Go defaults: hybrid offered first, classical accepted | Harvest of every `Secret` read over the LAN |
| Pod network between nodes | `liken/init/k3s.go`, flannel VXLAN | No encryption. `NetworkPolicy` is not enforced unless the `network-policy` feature is on | Every plaintext link below crosses the LAN in the clear |
| MQTT bus | `media-operator/deploy/bus.yaml` | Plaintext, `allow_anonymous true`. `rumqttc` is built without TLS | Any pod can read and send presses, plays, progress |
| `corrosion` gossip | `library-operator/corrosion/*.toml`, the `corrosion` fork | `plaintext = true`: no encryption, no peer authentication, and an unkeyed checksum. The only check is a public `u16` cluster ID | Any pod can read the catalog and each person's playback position, pull the whole database with one sync request, and write rows as any actor |
| Capture APIs of display, audio, media | each operator's `apitls.go` or `certs.go` | Go 1.27 TLS, minimum 1.2. Each operator mints a P-256 CA for ten years | Screen, sound, and microphone over port-forward |
| `transect`, the media display's `ureq`, `corrosion` | `Cargo.toml` of each | rustls 0.23.46 with `ring`: X25519, P-256, P-384 only | No hybrid on any Rust client |
| Flux deploy key | `liken/cluster-operator/flux.go` | Ed25519 | Write access to the fleet's repository |
| Release signatures | `liken/releases/sign.sh`, `ci/sign.go`, `liken/verify/` | cosign keyless: P-256 leaf, P-384 Fulcio, P-256 and Ed25519 logs. Machines check only the catalog's SHA-256 | Forgery of a release that people verify |
| Boot chain | `liken/init/bootentries.go`, `liken/kernel/` | No Secure Boot, no verity, no TPM. Module signatures are RSA and not enforced | Anyone who can write a disk replaces the kernel |
| Upstream signatures at bump time | `trust/keys/`, each `latest.sh` | OpenPGP, mostly RSA-4096. The kernel PPA key is RSA-2048 and mpv's is Ed25519 | Forged input at the next bump |
| Release channel certificate | `.github/workflows/releases-cert.yaml` | lego, P-384 since 2026-12-06 | The job holds the storage token and the TLS key |

At the time of the survey, Go 1.27.4's `crypto/tls` offered
X25519MLKEM768, SecP256r1MLKEM768, and SecP384r1MLKEM1024 before the
classical groups. No module set `GODEBUG` or `CurvePreferences` to
turn them off. The clients of the metadata providers and the release
channel use the Go defaults. Each module's `go.mod` gives the current
Go version.

The survey also found cryptography that `liken` is not in charge of,
and this plan leaves it out: the SSH keys and host keys that a person
gives `git-csi-driver`, the URLs and keys of a person's Jellyfin and
metadata providers, Bluetooth pairing, the protocols of receivers,
TVs, INDI, and PHD2, and the signatures that board firmware checks on
capsules and Secure Boot updates.

## The work

Each part below becomes a plan in the component that owns it, or
extends a plan that exists. This plan keeps the policy and the
inventory, and links to each part's plan when it is written. Each
setting named below is a field with the default that the policy gives.

### 1. Encrypt and authenticate the pod network

This part comes first, for the reason in "The problem".

- `liken`: a `Cluster` field for encryption between nodes, off by
  default: WireGuard with a preshared key that `liken mint` makes.
  WireGuard's own exchange is Curve25519, and the preshared key is the
  protocol's post-quantum protection, so this is the policy's hybrid in
  WireGuard's form. The template that k3s renders for
  `wireguard-native` has no preshared key, so `liken` renders flannel's
  whole `net-conf.json` through k3s's `flannel-conf` setting, with
  `Backend.PSK`. The owner turns it on and can rotate the preshared
  key. It is off by default because it costs CPU on small machines,
  lowers the pod MTU, and makes the LAN harder to debug, and a cluster
  on one trusted LAN may not want that. With the field off, the pod
  network between nodes is plaintext, and the bus and gossip are
  encrypted by their own TLS. Turning it on in a running cluster
  interrupts the pod network on each node, so the plan needs a drill
  on the `lab` fleet.
- The bus: a new component, `mqtt-operator`, runs each MQTT broker
  with mutual TLS by default and signs a certificate for each client
  pod, and the clients of `media-operator`, `library-operator`, and
  `media-screen` connect with TLS on the rustls provider of part 2.
  The broker's OpenSSL must be 3.5 or newer for the hybrid.
  [`mqtt-operator` plans 01, 02, and 03](../mqtt-operator/plans/completed/)
  have the rest.

  Status on 2026-12-04: this item is built. `mqtt-operator` runs each
  `Broker` and `Bridge`, and `media-operator`, `library-operator`, and
  `media-screen` connect to their `Broker` with mutual TLS and the
  hybrid key exchange.
- `library-operator` and `corrosion`: gossip always uses mutual TLS,
  with a certificate that Kubernetes issues to each pod and
  `library-operator` signs, and a post-quantum hybrid key exchange.
  [`library-operator` plan 104](../library-operator/plans/completed/104-gossip-over-mutual-tls-with-certificates-from-kubernetes.md)
  has the design, and the fix of the plaintext mode's panic.

### 2. The hybrid key exchange in every server and client of `liken`

- Each Rust crate moves from rustls's `ring` provider to `aws-lc-rs`
  with its `prefer-post-quantum` feature, which offers X25519MLKEM768
  first: `transect`, the media display, and `corrosion`. In
  `corrosion`, quinn moves to its `rustls-aws-lc-rs` feature, and
  `main` installs the provider, because rustls cannot choose between
  two providers on its own. `aws-lc-rs` builds C and assembly, as
  `ring` already does, so the build and the SBOM of each image change.
  The `corrosion` change stays a commit on the fork's stack, because
  the provider is upstream's choice, and gossip names its groups in
  place of `prefer-post-quantum`, as `library-operator` plan 104
  designs.

  Status on 2026-12-04: this item is built. `corrosion` moved with
  `library-operator` plan 104, and `transect` and the media display
  moved in 0792269bd and b64abdd9c. No other workspace in the
  repository builds rustls with TLS.

  Status on 2026-12-05: `transect` was removed from the repository in
  499cd6076. Its mentions in this plan record the repository as it was
  before the removal.
- The capture servers of `display-operator`, `audio-operator`, and
  `media-operator` accept TLS 1.3 and the hybrid groups only, by
  default, and report the negotiated group in a metric. An owner whose
  Prometheus, browser, or `curl` has no ML-KEM adds a classical group
  in the operator's settings.
  [`kubernetes` plan 01](../kubernetes/plans/completed/01-pod-certificates-for-the-operators-apis.md)
  has the design, with mutual TLS on each hop between their pods.

  Status on 2026-12-05: this item is built, and released in
  2026.12.05-005.
- `liken` renders `tls-min-version` and `tls-curve-preferences` for
  the API server, and `tlsCurvePreferences` for the kubelet, from a
  `Cluster` field whose default is TLS 1.3 and the hybrid groups. This
  default ships after `transect` can negotiate a hybrid. `transect`
  negotiated a hybrid from 0792269bd, and was removed from the
  repository on 2026-12-05, so this default no longer waits for it. The flag
  takes the numeric group IDs, and Go ignores their order, so the
  field chooses a set, not a preference. Whether k3s's listener on
  port 6443 honors these flags is checked on the `lab` fleet with
  `openssl s_client -groups`.

  Status on 2026-12-05: this item waits for a later k3s. The `lab`
  probe with k3s v1.37.3+k3s1 found that every listener already
  negotiates X25519MLKEM768 with a client that offers it, so the field
  would only refuse classical clients. The kubelet and the listeners
  on 127.0.0.1 follow the flags. The k3s supervisor on port 6443 takes
  only the minimum version, and etcd has no setting for groups. The
  maintainer accepted the gap until k3s can close it.
  [The cluster's ports accept a classical key exchange](../liken/plans/open-problems/the-cluster-ports-accept-classical-key-exchange.md)
  has the probe and the design to check at each k3s bump.

### 3. The keys that `liken` mints

- `liken mint` takes the algorithm of the cluster identity as a
  setting, and records it in the `Cluster`. The default is P-384 for
  the CAs, `service.key`, and the admin certificate, because k3s
  v1.37.2+k3s1 is built with go1.26.10, which cannot verify ML-DSA,
  and Kubernetes has no ML-DSA algorithm for `ServiceAccount` tokens.
  Whether k3s and the API server accept an ES384 `service.key` is
  checked first. When k3s and Kubernetes can verify ML-DSA, the
  default moves to ML-DSA-87.
- `liken` gains a CA rotation procedure built on
  `k3s certificate rotate-ca`, with a guide and a drill on the `lab`
  fleet. The owner runs it to replace a key or to move the cluster to
  another algorithm. Today `Mint` never replaces a key, and the roots
  last ten years. The procedure also covers an adopted cluster, whose
  CAs k3s made.
- The capture CA of each operator signs with ML-DSA-87 by default,
  because Go 1.27's `crypto/x509` verifies it and the operator and its
  CLI are both `liken`'s. A Prometheus or a browser that cannot verify
  ML-DSA cannot connect, so the operator's settings let the owner
  choose P-384. Deleting the CA's `Secret` rotates it under the
  current setting.
  [`kubernetes` plan 01](../kubernetes/plans/completed/01-pod-certificates-for-the-operators-apis.md)
  designs this CA as a `PodCertificateRequest` signer for each of these
  operators, with its `ClusterTrustBundle`.

  Status on 2026-12-05: this item is built, and released in
  2026.12.05-005.
- The Flux deploy key uses ECDSA P-384 by default, as a field of the
  `flux` feature, because SSH has no post-quantum signature yet and
  forges accept P-384. Deleting the key's `Secret` mints a new one.

### 4. Releases and the boot chain

- A release carries a second signature beside the Sigstore bundle,
  SLH-DSA from a key that `liken` holds, and `liken` milestones 91 and
  92 check both. SLH-DSA depends only on SHA-2. Sigstore marks ML-DSA
  as experimental and has no plan for SLH-DSA, so its bundle stays the
  classical half until it moves. Go 1.27 has no hash-based scheme, so
  the verifier takes a module outside the standard library, which the
  milestone chooses. Each release can name the public key of the next
  one, so the key can rotate without a new trust root on each machine.
- Milestone 95 builds the kernel from source, and leaves the
  persistent signing key and enforcement to the Secure Boot
  milestone. This plan asks that milestone to sign modules with
  ML-DSA-87, if the kernel supports it as a module signing key, and
  to enforce signatures. Building from the kernel.org source, which an
  RSA-4096 key signs, also removes the RSA-2048 PPA key from the
  chain.
- The Secure Boot milestone, when it is written, lets the owner enroll
  their own db key, and chooses a default from what board firmware
  verifies. UEFI 2.11 requires only RSA-2048 Authenticode, so a db key
  that must work on every board is RSA-2048. The UEFI Forum has
  proposed ML-DSA for the key databases, so the default moves when
  boards support it.

### 5. The build and the release channel

- The channel's certificate gets a P-384 key. The lego download that
  makes it is pinned by SHA-256 since c8180f0e4.
- `trust/keys/README.md` records each key's algorithm and size. The
  expired key in `weston/signing-keys.asc` was removed in 779e5aa24.
- `ci` gains a check that fails when `liken`'s code generates a
  P-256, Ed25519, or RSA key, or turns off a hybrid group, as a
  default. A setting that an owner chooses is not flagged. The check
  keeps this inventory true after the work.

Status on 2026-12-06: the channel's certificate is P-384, from the
`--key-type EC384` of the `lego run`, and the next run of the workflow
proves it. `trust/keys/README.md` and the comment of each script that
reads a key beside it name that key's algorithm and size. The `ci`
check is not built.

## Alternatives set aside

- **Post-quantum only.** ML-KEM or ML-DSA without a classical half
  depends only on lattices, whose long-term strength the 2026-11-30
  results put in doubt.
- **Fixed algorithms in the cluster.** A choice fixed at mint time
  would need a new cluster to change, and the next advisory can
  arrive before upstream catches up.
- **Wait for upstream.** Most of the exposure is plaintext traffic and
  unencrypted keys, which no upstream release fixes.
- **LMS or XMSS for releases.** CNSA 2.0 prefers them for software
  signing, but both are stateful. A signer that reuses a state can be
  forged, and a CI runner has no safe place to keep the state.
  SLH-DSA is stateless.
- **ML-DSA-87 for releases.** Go's standard library has it, but it
  depends on lattices, the same doubt that the hybrid key exchange
  answers.

## Open questions

- Where is the private key of the release signature kept: a GitHub
  Actions secret, a cloud KMS, or offline with the maintainer?
- Which module provides SLH-DSA to `liken verify` and
  `machine-operator`?

## How the work will be proved

Each part is proved in its own plan. Tests use the fake API server and
in-memory connections, as the repository requires. A test asserts
which TLS version and group a handshake negotiated, and that an owner's
setting changes it. A drill on the `lab` fleet confirms the negotiated
group on the API server and on the bus with `openssl s_client -groups`,
rotates the cluster CAs to another algorithm, and switches the pod
network to WireGuard.
