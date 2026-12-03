# 96, Cryptography after the 2026-12 post-quantum advisory

Proposed on 2026-12-03. Nothing is built.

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
network with no encryption, and private keys on disk with no
encryption. Those come first, because a recording of a plaintext link
needs no cryptanalysis.

## Policy

Each component follows these rules for new code, and the work below
brings the existing code to them.

- **Key exchange is a hybrid of ML-KEM and a classical exchange.**
  Each TLS server and client that `liken` configures uses TLS 1.3
  and offers the hybrid groups. A server that only `liken`'s own
  clients reach accepts only the hybrid groups. A server that people
  or other software reach, such as Prometheus, a browser, or an older
  `curl`, also accepts a classical group, and reports the negotiated
  group in a metric. A post-quantum exchange without a classical half
  is not used, because of the lattice result above. WireGuard is an
  exception: its exchange is Curve25519, and its preshared key is the
  post-quantum protection.
- **A key that `liken` mints and that is trusted for more than a
  release uses P-384 or a signature with a post-quantum half.**
  P-384 is the CNSA 1.0 curve, and the advisory accepts it for roots.
  P-256, Ed25519, and RSA below 3072 bits are not used for a new key.
- **A signature that a machine or a person checks for years has a
  hash-based or ML-DSA half, beside a classical half.** Both halves
  must verify. This covers release signatures and the boot chain.
- **Every key that `liken` mints can be rotated by a documented
  procedure**, and the procedure is tested on the `lab` fleet. The
  advisory's "cryptographic agility" is this rule.
- **Every link between pods that carries a credential or a person's
  data is encrypted and authenticated.**
- **Content digests stay SHA-256.** A pin, an OCI digest, and a
  `release.yaml` entry are addressed by SHA-256, OCI requires it, and
  a quantum computer does not make a SHA-256 collision practical.
  New signature schemes hash with SHA-384 or SHA-512, as CNSA 2.0
  requires.

## Where `liken` uses cryptography

The survey covered every component, the `corrosion` fork, CI, and the
release channel. This table lists each use whose algorithm `liken`
chooses or whose exposure is worth a decision. Content hashes used as
names or cache keys, HMAC on webhooks, and `crypto/rand` for request
IDs are not listed, because none of them needs a change.

| Use | Where | Today | Exposure |
|---|---|---|---|
| Cluster identity: the CAs, `service.key`, the join token, the admin kubeconfig | `liken/identity/mint.go`, `kubeconfig.go` | ECDSA P-256. The CAs last ten years and the admin certificate one year. No rotation code. An adopted cluster keeps k3s's own CAs | Forgery of any cluster identity for ten years. The keys are unencrypted on every machine and install stick |
| k3s TLS (API server, kubelet, etcd) | k3s v1.37.2+k3s1, built with go1.26.10 | Go defaults: hybrid offered first, classical accepted | Harvest of every `Secret` read over the LAN |
| Pod network between nodes | `liken/init/k3s.go`, flannel VXLAN | No encryption. `NetworkPolicy` is not enforced unless the `network-policy` feature is on | Every plaintext link below crosses the LAN in the clear |
| MQTT bus | `media-operator/deploy/bus.yaml` | Plaintext, `allow_anonymous true`. `rumqttc` is built without TLS | Any pod can read and send presses, plays, progress |
| `corrosion` gossip | `library-operator/corrosion/*.toml`, the `corrosion` fork | `plaintext = true`: no encryption, no peer authentication, and an unkeyed checksum. The only check is a public `u16` cluster ID | Any pod can read the catalog and each person's playback position, pull the whole database with one sync request, and write rows as any actor |
| `library-operator` inbound webhooks | `library-operator/webhookserver.go` | Plain HTTP, no authentication | Any pod can start a scan |
| Jellyfin API key | `library-operator/jellyfinapi.go`, the Jellyfin guide | Sent over the `http://` URL that the guide shows | An administrator key on the pod network |
| Capture APIs of display, audio, media | each operator's `apitls.go` or `certs.go` | Go 1.27 TLS, minimum 1.2. Each operator mints a P-256 CA for ten years | Screen, sound, and microphone over port-forward |
| `transect`, the media display's `ureq`, `corrosion` | `Cargo.toml` of each | rustls 0.23.46 with `ring`: X25519, P-256, P-384 only | No hybrid on any Rust client |
| Flux deploy key | `liken/cluster-operator/flux.go` | Ed25519 | Write access to the fleet's repository |
| git-csi SSH | `git-csi-driver/credentials.go` | The person's key. Without `known_hosts`, any host key is accepted on every run | Impersonation of the forge |
| Release signatures | `liken/releases/sign.sh`, `ci/sign.go`, `liken/verify/` | cosign keyless: P-256 leaf, P-384 Fulcio, P-256 and Ed25519 logs. Machines check only the catalog's SHA-256 | Forgery of a release that people verify |
| Boot chain | `liken/init/bootentries.go`, `liken/kernel/` | No Secure Boot, no verity, no TPM. Module signatures are RSA and not enforced | Anyone who can write a disk replaces the kernel |
| Upstream signatures at bump time | `trust/keys/`, each `latest.sh` | OpenPGP, mostly RSA-4096. The kernel PPA key is RSA-2048 | Forged input at the next bump |
| Release channel certificate | `.github/workflows/releases-cert.yaml` | lego, default key type, downloaded with no digest | The job holds the storage token and the TLS key |
| Capsules, dbx, fwupd | `firmware-operator/` | Vendor RSA-2048 checked by board firmware. fwupd ships an ML-DSA-87 LVFS CA beside the RSA-3072 one | Fixed by hardware |
| Bluetooth pairing | `bluetooth-operator/` | Just Works, P-256 or P-192 ECDH, by the Bluetooth specification | Radio range. Fixed by the protocol |
| Receivers, TVs, INDI, PHD2 | `equipment-operator/`, `observatory-operator/` | Plaintext, or TLS that cannot be verified | Fixed by vendor firmware |

The Go clients already offer a hybrid by default. Every Go module
pins `go 1.27.4`, whose `crypto/tls` offers X25519MLKEM768,
SecP256r1MLKEM768, and SecP384r1MLKEM1024 before the classical
groups. No module sets `GODEBUG` or `CurvePreferences` to turn them
off. So the calls to the metadata providers and the release channel
need no change, and a toolchain bump moves them all. The SSH clients
are OpenSSH in `git-csi-driver` and x/crypto in Flux's
source-controller, and each chooses its own key exchange.

## The work

Each part below becomes a plan in the component that owns it, or
extends a plan that exists. This plan keeps the policy and the
inventory, and links to each part's plan when it is written.

### 1. Encrypt and authenticate the pod network

This part comes first, because it removes the plaintext links.

- `liken`: a `Cluster` field that turns on WireGuard between nodes,
  with a preshared key from the cluster identity. The template that
  k3s renders for `wireguard-native` has no preshared key, so `liken`
  renders flannel's whole `net-conf.json` through k3s's
  `flannel-conf` setting, with `Backend.PSK`. The switch on a running
  cluster interrupts the pod network on each node, so the plan needs
  a drill on the `lab` fleet.
- `liken`: leaders render k3s's `secrets-encryption`, so a `Secret`
  is encrypted in the datastore. Its key is on the same disk, so this
  protects a copy of the datastore, and disk encryption (part 4)
  protects a stolen disk.
- `media-operator` and `media-screen`: the bus listens with TLS and
  requires a client certificate or a password for each client. The Go
  clients and `rumqttc` gain TLS, on the rustls provider of part 2,
  so that change lands first or with this one. The broker's OpenSSL
  must be 3.5 or newer for the hybrid.
- `library-operator` and `corrosion`: gossip uses the fork's mTLS
  mode. `corrosion` loads a CA and a certificate for each agent from
  files, and checks that each peer's certificate chains to the CA.
  Each agent, including the agents of short-lived scan Jobs, gets its
  certificate through a `podCertificate` projected volume, which
  Kubernetes issues for each pod, and trusts the CA through a
  `ClusterTrustBundle`. Whether k3s turns on the feature gates of
  these APIs is checked first. The client in the fork checks the server's
  IP, which a pod does not know when its volumes mount, so the fork
  checks a fixed name instead. A catalog cluster switches all of its
  agents at once, because a plaintext agent and a TLS agent cannot
  talk to each other.
- `library-operator`: the inbound webhooks require a shared secret,
  as `git-csi-driver/verify.go` does, and the Jellyfin guide uses an
  `https://` URL.

### 2. Require the hybrid where `liken` has both ends

- Each Rust crate moves from rustls's `ring` provider to `aws-lc-rs`
  with its `prefer-post-quantum` feature, which offers X25519MLKEM768
  first: `transect`, the media display, and `corrosion`. In `corrosion`,
  quinn moves to its `rustls-aws-lc-rs` feature, and `main` installs
  the provider, because rustls cannot choose between two providers on
  its own. `aws-lc-rs` builds C and assembly, as `ring` already does,
  so the build and the SBOM of each image change. The `corrosion` change
  is a commit to the fork that can also go upstream, where nobody has
  proposed it.
- The capture servers of `display-operator`, `audio-operator`, and
  `media-operator` require TLS 1.3, offer the hybrid groups, and
  report the negotiated group in a metric. They still accept a
  classical group, because Prometheus, browsers, and a person's own
  `curl` reach them, and an OpenSSL older than 3.5 has no ML-KEM.
- `liken` renders `tls-min-version` and `tls-curve-preferences` for
  the API server, and `tlsCurvePreferences` for the kubelet, after
  `transect` can negotiate a hybrid. The flag takes the numeric group
  IDs, and Go ignores their order, so the setting chooses a set, not
  a preference. Whether k3s's listener on port 6443 honors these flags
  is checked on the `lab` fleet with `openssl s_client -groups`.

### 3. Mint and rotate keys under the policy

- `liken mint` makes P-384 CAs, a P-384 `service.key`, and a P-384
  admin certificate, if k3s and the API server accept ES384
  `ServiceAccount` tokens, which is not checked yet. This changes only
  new clusters, so rotation, below, is what moves the clusters that
  exist. ML-DSA certificates wait for a k3s built with Go 1.27
  or newer and Kubernetes support for an ML-DSA token algorithm.
- `liken` gains a CA rotation procedure built on
  `k3s certificate rotate-ca`, with a guide, and a drill on the `lab`
  fleet. Today `Mint` never replaces a key, and the roots last ten
  years. The procedure also covers an adopted cluster, whose CAs k3s
  made.
- The CA private keys move off the agents. Today every machine and
  the install stick boot one deployment layer with the whole identity,
  and the join token is a server token, so any machine can join as a
  server and read the keys from the datastore. `liken mint` makes a
  separate agent token, only leaders receive the server token and the
  CA keys, and the stick's layer is split by role.
- The capture CAs of each operator move to P-384, or to ML-DSA-87,
  since Go 1.27's `crypto/x509` supports it and both ends are
  `liken`'s. Deleting the CA's `Secret` rotates it.
- The Flux deploy key becomes ECDSA P-384, if the forges accept it.
  `git-csi-driver`'s guides recommend P-384 keys and give the
  `known_hosts` of each forge.

### 4. Sign releases and boot with a post-quantum half

- `liken` milestones 91 and 92 decide how a machine and the toolkit
  check a release. Under this plan, a release carries a second
  signature beside the Sigstore bundle, from a key that `liken` holds,
  and both must verify. Sigstore marks ML-DSA as experimental and has
  no plan for SLH-DSA, so its bundle stays the classical half until it
  moves. Go 1.27 has `crypto/mldsa` and no hash-based scheme.
- Milestone 95 builds the kernel from source, and leaves the
  persistent signing key and enforcement to the Secure Boot
  milestone. This plan asks that milestone to sign modules with
  ML-DSA-87, if the kernel supports it as a module signing key, and
  to enforce signatures. Building from the kernel.org source, which an
  RSA-4096 key signs, also removes the RSA-2048 PPA key from the
  chain.
- The Secure Boot milestone, when it is written, chooses its db key
  from what board firmware verifies. UEFI 2.11 requires only RSA-2048
  Authenticode, so a db key that must work on every board is RSA-2048.
  The UEFI Forum has proposed ML-DSA for the key databases, so the
  milestone records which boards support it.
- This plan asks the Secure Boot milestone to include disk encryption
  for the deployment layer, sealed with the TPM, because a stolen disk
  or install stick gives the whole cluster identity today.

### 5. The supply chain

- The lego download in `releases-cert.yaml` gets a SHA-256 pin, and
  its certificate a P-384 key.
- `trust/keys/README.md` records each key's algorithm and size, and
  the expired key in `weston/signing-keys.asc` is removed.
- The `[run]` images in `toolchains/images.toml` are pinned by
  digest.
- `ci` gains a check that fails when code generates a P-256, Ed25519,
  or RSA key below 3072 bits, or turns off a hybrid group, unless a
  comment names the reason. The check keeps this inventory true after
  the work.

### 6. What `liken` cannot change

The advisory's step 6 is to isolate what cannot be upgraded and to
record it. `liken` records these in each component's manual:

- Bluetooth pairing is fixed by the Bluetooth specification.
  `bluetooth-operator` can offer `SecureConnections=only`, which
  refuses P-192 and refuses older controllers.
- Receivers, TVs, INDI, and PHD2 have no usable cryptography. They
  belong on a separate network segment, and the operators that talk
  to them run on the host network.
- Capsule and dbx signatures are checked by board firmware.
  `firmware-operator` reports which algorithm each board's capsule
  and key databases use, so a person can see which machines need new
  hardware. Whether fwupd requires the ML-DSA-87 signature on a jcat,
  or accepts either one, is checked first.
- TPM attestation would use the chip's fixed RSA-2048 or P-256 keys.

## Alternatives set aside

- **Post-quantum only.** ML-KEM or ML-DSA without a classical half
  depends only on lattices, whose long-term strength the 2026-11-30
  results put in doubt.
- **Wait for upstream.** Most of the exposure is plaintext traffic and
  unencrypted keys, which no upstream release fixes.
- **LMS or XMSS for releases.** CNSA 2.0 prefers them for software
  signing, but both are stateful. A signer that reuses a state can be
  forged, and a CI runner has no safe place to keep the state.
  SLH-DSA is stateless. The choice between ML-DSA-87 and SLH-DSA is
  left to milestone 91.

## Open questions

- Is the second release signature ML-DSA-87, from Go's standard
  library, or SLH-DSA, from a module outside it?
- Where is the private key of that signature kept: a GitHub Actions
  secret, a cloud KMS, or offline with the maintainer?
- Does WireGuard become the default pod network for new clusters, or a
  field that a person turns on?

## How the work will be proved

Each part is proved in its own plan. Tests use the fake API server and
in-memory connections, as the repository requires. A test asserts
which TLS version and group a handshake negotiated. A drill on the
`lab` fleet confirms the negotiated group on the API server and on the
bus with `openssl s_client -groups`, rotates the cluster CAs, and
switches the pod network to WireGuard.
