# A `Secret` is stored unencrypted in the datastore

Open problem, recorded on 2026-12-04. The survey of root plan 96
found it. It is not a post-quantum problem, so it is recorded here and
not in that plan.

`liken/init/k3s.go` starts k3s without `--secrets-encryption`, so
every `Secret` is written to etcd in plaintext. A copy of the
datastore, such as an etcd snapshot or a leader's disk, gives every
`Secret` in the cluster: the deploy keys, the media servers' API keys,
and the gossip CA's private key.

## Evidence

- No file under `liken/` names `secrets-encryption`.
- k3s documents `--secrets-encryption` as off unless the server
  starts with it, and `k3s secrets-encrypt` as the command that turns
  it on and rotates its key in a running cluster.

## What a fix has to decide

The question for the maintainer: should `liken` turn it on by default,
and as a `Cluster` field that an owner can turn off?

- **On by default, as a `Cluster` field.** k3s keeps the encryption
  key on the same disk as the datastore, at
  `/var/lib/rancher/k3s/server/cred/encryption-config.json`. So this
  protects a snapshot or a copy of etcd, and not a stolen leader disk.
  Disk encryption covers the stolen disk, in the open problem
  [every machine carries the keys of the whole cluster identity](every-machine-carries-the-keys-of-the-whole-cluster-identity.md).
- **Turning it on in a running cluster** needs `k3s secrets-encrypt
  enable` and then `reencrypt` on a leader, and a restart of k3s on
  each leader. A drill on the `lab` fleet shows whether the rollout of
  `machine-operator` can do that without a pause in the API server.
