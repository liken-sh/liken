---
name: install-the-theater-operator
description: "Install the Theater definition and theater-operator from the kustomize base. Use when adding room control to a cluster, pinning a development image, upgrading or removing the operator."
---

This skill is the guide at https://liken.sh/theater/docs/guides/install-the-theater-operator/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the theater operator

You need cluster administrator access and the `liken-system` namespace.
Install [display](https://liken.sh/display/),
[equipment](https://liken.sh/equipment/) and
[media](https://liken.sh/media/) first. The operator watches all three
even for a room with only a receiver. Check that the equipment definitions
have `spec.controlMode` and that media serves `PlayerControl`.

Schedule equipment and media upgrades between plays. Restarting a CEC
pod can disturb the picture even while playback continues. Install the
resource definitions before updating their controllers. Leave existing
players and equipment on their legacy controls.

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
compare decisions. If rooms already exist, check their modes before
starting a new leader. A room in `Control` can act on new requests.

## Upgrade or remove

For an upgrade, update both pins, apply the base again and check the
Lease and each room's `Ready` condition. The new leader adopts existing
requests so a restart does not repeat a power or volume command.

Before removing the operator, [return every room to legacy
control](https://liken.sh/theater/docs/guides/move-a-room-to-theater-control/#return-to-legacy-control).
Delete the rooms while the operator can still finish cleanup. Remove
the base from your deployment only after the rooms are gone. Removing
the definition deletes every `Theater` in every namespace. Keep
`PlayerControl` objects that another provider still uses.
