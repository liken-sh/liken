---
name: install-the-theater-operator
description: "Install the Theater definition and theater-operator from the kustomize base. Use when adding room control to a cluster, pinning a development image, upgrading or removing the operator."
---

This skill is the guide at https://liken.sh/theater/docs/guides/install-the-theater-operator/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the theater operator

You need cluster administrator access and the `liken-system` namespace.
For a new installation, install [display](https://liken.sh/display/),
[equipment](https://liken.sh/equipment/) and
[media](https://liken.sh/media/) first. A room needs only the ones whose
objects its `Theater` names, so a room with only a receiver needs
equipment. When a `Theater` names an object of a component that the
cluster doesn't have, its status says which operator to install, and
the room works within about a minute after you install it. Check that
equipment accepts direct commands and that media serves `PlayerControl`.

If equipment still uses control modes, read
[Upgrade or remove](#upgrade-or-remove) before changing any component.
Schedule upgrades between plays. Restarting a CEC pod can disturb
the picture even while playback continues.

## Pin the base and image

Add the [base](https://liken.sh/theater/deploy/kustomization.yaml) to your kustomization. For
a development build, replace `<ref>` with the commit and `<tag>` with
the image tag that CI published for that commit. For a release, use
the release tag for both.

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - https://github.com/liken-sh/liken//theater-operator/deploy?ref=<ref>
images:
  - name: ghcr.io/liken-sh/theater-operator
    newTag: <tag>
```

The base installs the [Theater definition](https://liken.sh/theater/deploy/theaters-crd.yaml),
a service account, its roles and bindings, and one unprivileged
Deployment. The leader holds the `theater-operator` Lease in
`liken-system`. Media can watch that Lease by name. The leader can
patch status on equipment and player controls across the cluster.
It needs no broker credentials, host network or CEC device.

Run these commands in your kustomization directory.

```sh
kubectl apply -k .
kubectl -n liken-system rollout status deployment/theater-operator --timeout=2m
kubectl -n liken-system get lease theater-operator
kubectl get theaters -A
```

Check for a holder identity. With no rooms, there is nothing to
control. [Declare a theater](https://liken.sh/theater/docs/guides/declare-a-theater/) to
preview decisions. If rooms already exist, check their modes before
starting a new leader. A room in `Control` can act on new requests.

## Upgrade or remove

This version requires `ControlReady=True` with reason `DirectControl`
at the current generation of every bound receiver and TV. If your
equipment definitions still include `spec.controlMode`, use the
[transition build at `600cb6545`](https://github.com/liken-sh/liken/commit/600cb6545255ab0c4f87d88224cfebc255498384)
before installing this version. Follow
[plan 99](https://github.com/liken-sh/liken/blob/main/plans/completed/99-theater-operator.md)
for the checks at each step.

1. Stop playback. Follow step B with the previous versions. Check
   `Direct` on every bound device, `External` on the corresponding
   player and `Control` on its theater. Set standalone players to
   `Local`. Save your working manifests.
2. Keep the previous resource definitions and permissions. Use image
   tag `2026.12.17-002-dev-013-600cb654` for the transition. Update
   theater first, then media. Wait for each rollout and check every
   room before starting the next.
3. The CEC pods and equipment controller share an image. Old CEC pods
   stop answering when the new controller drops the mode acknowledgment.
   Update only the `equipment-operator-cec` DaemonSet first. Wait for
   the adapters to rejoin their buses. Then update the
   `equipment-operator` Deployment. Wait for `ControlReady=True` with
   reason `DirectControl` on every bound device and `Ready=True` on
   each room at their current generations.
4. Apply the bases from the transition commit with the same image tag.
   Install the new resource definitions before removing
   `spec.controlMode` from your manifests. Remove the receiver's volume
   step and indicator. Keep its ceiling.
5. Check the device conditions again. If a device reports
   `ControlAccepted`, keep the transition build and check the equipment
   rollout. Once every bound device reports `ControlReady=True` with
   reason `DirectControl` at its current generation, follow the
   upgrade steps below.

Before updating theater, apply the current equipment base and wait
for the CEC pods to finish rolling out. The new `Television` definition
lets the API server store `alternateClaim`. The adapters need it to
keep the browser on screen when playback ends.

Update both theater pins, apply the base again and
check the Lease and each room's `Ready` condition. The new leader
adopts existing requests so a restart does not repeat a power or
volume command. If only the player session changes while the same
picture stays visible, the theater keeps the TV source ready.
[Watch the source during takeover](https://liken.sh/theater/docs/guides/trace-a-remote-press/#check-a-leader-change)
if the TV switches inputs.

Before removing the operator, [release every room](https://liken.sh/theater/docs/guides/move-a-room-to-theater-control/#release-the-room).
Delete the rooms while the operator can still finish cleanup. Remove
the base from your deployment only after the rooms are gone. Removing
the definition deletes every `Theater` in every namespace. Keep
`PlayerControl` objects that another provider still uses.
