# Every machine carries the keys of the whole cluster identity

Open problem, recorded on 2026-12-04. The survey of root plan 96
found it. It is not a post-quantum problem, so it is recorded here and
not in that plan.

`liken mint` makes the cluster identity: the CAs of k3s and etcd with
their private keys, `service.key`, and the join token. Every machine
and every install stick boots one deployment layer, and
`liken/image/layer.go` copies the whole identity into it, unencrypted.
So each follower, and each install stick, has every CA private key of
the cluster. A person who takes one follower's disk or one install
stick can sign a certificate for any identity in the cluster, such as
`system:admin`, and sign `ServiceAccount` tokens.

The join token is a server token, `K10<hash>::server:<secret>`, which
`liken/identity/mint.go` writes. Any machine that holds it can also
join as a server and read the whole datastore.

## Evidence

- `identity.Bundle` in `liken/identity/mint.go` lists every CA
  certificate and its `.key`, `service.key`, and `token`.
- `liken/image/layer.go` copies each path of `identity.Bundle` into
  the layer, with no check of the machine's role, and the layer has no
  encryption.
- `mint.go` formats the token with `::server:`, and makes no agent
  token.

## What a fix has to decide

The question for the maintainer: which part comes first, and which
part waits for the Secure Boot milestone?

- **Split the identity by role.** `liken mint` makes a separate agent
  token, as k3s supports with `--agent-token`. Only leaders receive
  the server token and the CA keys, and the install stick's layer is
  split by role. A follower then holds the CA certificates and the
  agent token only. A machine that is promoted to leader needs the
  keys delivered at that time.
- **Encrypt the deployment layer on disk, sealed with the TPM.** This
  protects a stolen disk or install stick, and it belongs with the
  Secure Boot milestone, because a TPM seal without a measured boot
  chain protects little.
- Each part is independent of the algorithm of the keys, which root
  plan 96 decides.
