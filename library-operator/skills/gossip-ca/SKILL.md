---
name: gossip-ca
description: "Watch and start a rotation of the CA that signs each Corrosion agent's gossip certificate, move the CA to another key type, and recover from a compromised CA key with the library.liken.sh/compromised annotation. Use when the library-gossip-ca Secret or its ClusterTrustBundles change, when a GossipCA Event appears, when the CA's key type must change, or when the CA's key could have leaked."
---

This skill is the guide at https://liken.sh/library/docs/guides/gossip-ca/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Rotate the gossip CA

`library-operator` signs the certificate of each pod that runs a
Corrosion agent, so that the agents of each namespace's catalog and
progress store gossip over mutual TLS
([how gossip is secured](https://liken.sh/library/docs/guides/catalog/#how-gossip-is-secured)).
The operator rotates the CA that signs them on its own, with no gap in
gossip. This guide shows how to watch a rotation, how to start one
early, and what to do when the CA's key could have leaked. You need
`kubectl` access to the operator's namespace, `liken-system` in the
base.

## The CA and its bundles

The CA is in the `Secret` `library-gossip-ca` in the operator's
namespace. The operator creates the `Secret` when none exists and posts
a `GossipCAMinted` `Event` on it. The `Secret` contains these keys:

| Key | Contents |
|---|---|
| `issuing.crt`, `issuing.key` | The CA that signs certificates now. |
| `next.crt`, `next.key` | A new CA that is published but does not sign yet. Present only during a rotation. |
| `retired.crt` | The certificates of earlier CAs that the members still trust until the last certificate that each one signed expires. |

The operator publishes the certificate of each CA that the members
trust as a `ClusterTrustBundle` named
`library.liken.sh:gossip:<serial>`, where `<serial>` is the CA's serial
number in lowercase hexadecimal. Each bundle has the signer name
`library.liken.sh/gossip` and the label
`app.kubernetes.io/name: library-gossip-ca`, and the kubelet writes
every such bundle into each member's `gossip-trust` volume:

    kubectl get clustertrustbundles -l app.kubernetes.io/name=library-gossip-ca

The CA signs with ML-DSA-87 and is valid for 90 days by default. The
operator's `GOSSIP_CA_KEY_TYPE` and `GOSSIP_CA_LIFETIME` change both
([gossip settings](https://liken.sh/library/docs/guides/install/#gossip-settings)).

## A rotation

The operator starts a rotation at two thirds of the CA's lifetime,
after 60 days with the defaults. It records each step in the
annotation `library.liken.sh/gossip-ca-step` on the `Secret`, so an
operator that restarts continues the rotation:

1. **`Publishing`.** The operator mints a new CA into `next.crt` and
   `next.key`, publishes its bundle beside the old one, and posts
   `GossipCARotationStarted`. It records the time in
   `library.liken.sh/gossip-ca-published-at`. When the operator first
   reads the new CA's bundle back from the API server, it records that
   time in `library.liken.sh/gossip-ca-bundle-seen-at`. The kubelet
   gives no signal when it has written a pod's bundle, so from that
   time the operator waits `GOSSIP_BUNDLE_PROPAGATION`, 10 minutes by
   default, while each kubelet writes the new CA into its pods. A
   kubelet can write only a bundle that exists, so while the API server
   refuses the new CA's bundle, the operator stays in this step and the
   old CA signs.
2. **`Retiring`.** The new CA signs each new certificate, and the
   operator posts `GossipCAIssuingFromNew`. The old CA's certificate
   moves to `retired.crt` and stays in its bundle, so a member still
   accepts a peer whose certificate the old CA signed.
   `library.liken.sh/gossip-ca-retire-at` records when the last of
   those certificates expires.
3. **`Steady`.** At that time, the operator deletes the old CA's
   bundle and removes it from `retired.crt`, and posts
   `GossipCARetired`.

A pod whose kubelet is down for longer than
`GOSSIP_BUNDLE_PROPAGATION` does not have the new CA when the new CA
starts to sign. That pod refuses the peers with new certificates until
its kubelet returns and writes the bundle.

## Watch a rotation

Read the step and its times from the `Secret`:

    kubectl -n liken-system get secret library-gossip-ca -o jsonpath='{.metadata.annotations.library\.liken\.sh/gossip-ca-step}{"\n"}'
    kubectl -n liken-system get secret library-gossip-ca -o jsonpath='{.metadata.annotations}{"\n"}'

Read the `Event`s that each step posts:

    kubectl -n liken-system get events --field-selector involvedObject.kind=Secret,involvedObject.name=library-gossip-ca

The API server deletes an `Event` an hour after it was posted. For a
record that lasts longer, the operator also reports the step as
`library_gossip_ca_rotation_step` and the CA's expiry as
`library_gossip_ca_not_after_timestamp_seconds`
([metrics](https://liken.sh/library/docs/reference/metrics/)).

To read the CA that signs now, decode its certificate. OpenSSL 3.5 or
later reads an ML-DSA-87 certificate:

    kubectl -n liken-system get secret library-gossip-ca -o jsonpath='{.data.issuing\.crt}' | base64 -d | openssl x509 -noout -serial -enddate

## Start a rotation early

Start a rotation before the CA's two thirds in one of these ways. Each
one runs the steps above, with no gap in gossip.

**Change the key type.** Set `GOSSIP_CA_KEY_TYPE` to the other type
with a patch in your kustomization, as
[gossip settings](https://liken.sh/library/docs/guides/install/#gossip-settings) shows, and
apply it. This is also how a cluster moves its CA to another
algorithm. On a cluster that you do not manage through a
kustomization:

    kubectl -n liken-system set env deployment/library-operator GOSSIP_CA_KEY_TYPE=ECDSAP384

**Delete the `Secret`.** The operator mints a new CA and rotates to
it:

    kubectl -n liken-system delete secret library-gossip-ca

## A compromised CA

When a person or a program that should not have the CA's key could
have read it, the holder of the key can sign a certificate that joins
any namespace's stores. A rotation does not stop that, because the old
CA stays trusted until its last certificate expires. So mark the CA
compromised:

    kubectl -n liken-system annotate secret library-gossip-ca library.liken.sh/compromised=true

The operator then:

1. Mints a new CA. The signer signs each new certificate from it at
   once.
2. Removes every old CA from the bundles, and publishes the new CA, so
   no member accepts a certificate that an old CA signed.
3. Records when the procedure started, in the annotation
   `library.liken.sh/gossip-ca-compromise-started` on the `Secret`,
   once the bundles no longer hold an old CA. A pod created after that
   trusts the new CA alone.
4. Deletes every pod with an agent that it built with a certificate,
   and that was created before the procedure started, the pods of
   running `Job`s included: each such pod with the label
   `library.liken.sh/catalog=member` or
   `library.liken.sh/progress=member`. A pod from an operator before
   mutual TLS has no certificate, so it keeps running. The operator deletes the pods all
   at once, with no eviction, so the `PodDisruptionBudget`s do not hold
   them. The members can no longer gossip with each other, and a
   rollout of one copy at a time would wait on each copy forever. A
   restart of the operator deletes only the pods that are left from
   before, and a new pod gets its certificate while the procedure
   continues.
5. Removes the annotation, and posts a `GossipCACompromiseHandled`
   `Warning` `Event` on the `Secret`.

Gossip stops until the new pods have certificates from the new CA. The
durable copies keep their rows on their claims, and each copy
continues from its rows when its new pod starts. Each screen is
replaced too, which interrupts what it plays.

Watch the `Event`s, and then check that each namespace's gossip is
secured again:

    kubectl -n liken-system get events --field-selector involvedObject.kind=Secret,involvedObject.name=library-gossip-ca
    kubectl get catalogs -A

Each `Catalog` shows `MutualTLS` in `GOSSIP` and `Ready` `True` when
its members run again. Then find how the key could leak, and remove
that access: [the gossip CA's key](https://liken.sh/library/docs/guides/install/#the-gossip-cas-key)
says which principals can read it.
