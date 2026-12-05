# The cluster's ports accept a classical key exchange

Open problem, recorded on 2026-12-05. Root plan 96, part 2, asked
`liken` to refuse every TLS client that offers no hybrid ML-KEM key
exchange. A probe on the `lab` fleet found that k3s v1.37.3+k3s1 cannot
do that on port 6443 or on etcd's ports, so the maintainer accepted the
gap until a later k3s release.

Every listener of k3s uses TLS with certificates. Each one negotiates
X25519MLKEM768 with a client that offers it, and every Go client,
including `kubectl`, Flux, the operators, and k3s itself, offers the
hybrid groups first. So the traffic of these clients is protected
against a later quantum computer today. A client that offers only
classical groups, such as an old `kubectl` or a program on OpenSSL
older than 3.5, still gets a classical session. A person who records
that session can decrypt it when a quantum computer can break X25519
or P-256.

The k3s supervisor serves port 6443, which is the API that people and
pods use. It builds its own TLS configuration and copies only
`tls-min-version` from `kube-apiserver-arg`, not
`tls-curve-preferences`. The API server itself listens on 127.0.0.1
port 6444. Embedded etcd, which serves the traffic between the leaders
of a cluster with more than one leader on ports 2379 and 2380, has no
setting for its key exchange groups.

## Evidence

- k3s `pkg/cluster/https.go:59-69` at v1.37.3+k3s1 gives
  `dynamiclistener` a `tls.Config` with `MinVersion` and
  `CipherSuites`, and no `CurvePreferences`.
- k3s `pkg/cli/server/server.go:431-465` copies `tls-min-version` and
  `tls-cipher-suites` from `kube-apiserver-arg` to the supervisor.
- etcd's `embed/config.go` has a TLS minimum version and no setting
  for groups.

## The reproduction

On a single-leader `lab` fleet, a drop-in in
`/etc/rancher/k3s/config.yaml.d/` set `tls-min-version=VersionTLS13`
and `tls-curve-preferences=4588,4587,4589` in `kube-apiserver-arg`,
`kube-controller-manager-arg`, and `kube-scheduler-arg`. A
`KubeletConfiguration` file set `tlsCurvePreferences` to the same
IDs. Each listener was then probed with OpenSSL 3.5 using
`openssl s_client -tls1_3 -groups X25519MLKEM768`, then
`-tls1_3 -groups X25519`, then `-tls1_2`:

```
listener                    hybrid          X25519 only   TLS 1.2
6443 k3s supervisor         X25519MLKEM768  accepted      refused
6444 kube-apiserver         X25519MLKEM768  refused       refused
10250 kubelet               X25519MLKEM768  refused       refused
10257 controller-manager    X25519MLKEM768  refused       refused
10259 scheduler             X25519MLKEM768  refused       refused
2379, 2380 etcd             X25519MLKEM768  accepted      accepted
```

Before the change, every listener accepted all three handshakes.

## What a fix has to decide

The question for the maintainer: when k3s or etcd can refuse a
classical key exchange, should `liken` turn the refusal on by default?
Check again at each k3s bump. Root plan 96 records the design for that
day:

- A `Cluster` field sets the minimum TLS version and the set of key
  exchange groups. Its default is TLS 1.3 and the hybrid groups, and
  its validation refuses a set with no hybrid group, so an owner can
  choose stronger groups but cannot turn the floor off.
- A generator builds the table from group names to IDs from Go's
  `tls.CurveID.String()`. The table must come from the Go version that
  builds k3s, because k3s refuses at startup an ID that its Go does not
  know. A pure ML-KEM group, such as `MLKEM1024` in Go 1.27, is not a
  hybrid.
- Until 6443 can refuse classical groups, the field would protect only
  the kubelet and the listeners on 127.0.0.1, which the hybrid already
  covers for every client `liken` ships.
