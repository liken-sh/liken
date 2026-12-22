---
name: install
description: "Install observatory-operator on a liken cluster, run the example observatory of INDI simulators, reserve its telescope, and connect KStars to it. Covers deploy/firmware/, the Firmware objects that load QHY cameras on a cluster that runs firmware-operator. Use when a cluster has no observatory.liken.sh resources yet, to try the operator with no hardware, or when removing the operator."
---

This skill is the guide at https://liken.sh/observatory/docs/guides/install/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Install the operator

This guide installs `observatory-operator` on a
[`liken`](https://liken.sh/docs/) cluster, and then runs a whole
observatory of INDI simulators: a dome, a weather station, two
telescopes, cameras, a filter wheel, a focuser, and a guider. At the
end, one telescope is reserved, and KStars on your desktop drives it.
No hardware is involved, so you can see every part of the operator
work before you describe your own equipment.

You need:

* A `liken` cluster. The simulators need no device, so any node can
  run them.
* `kubectl` with cluster-admin access, because the install creates
  CRDs.
* KStars on your desktop, for the last part. Any INDI client works
  the same way.

## Apply the manifests

Pin the manifests and the image to one release. The
[GitHub releases](https://github.com/liken-sh/liken/releases) list
each tag and the version of every component in it, and a component's
version is the tag that last released it. Write this
`kustomization.yaml`:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - https://github.com/liken-sh/liken//observatory-operator/deploy?ref=<version>
images:
  - name: ghcr.io/liken-sh/observatory-operator
    newTag: <version>
  - name: ghcr.io/liken-sh/sky
    newTag: <sky-version>
```

`sky` is a component of its own, which computes when each night ends
for the operator. For `<sky-version>`, use the version of `sky` that the
same release lists.

Then apply it:

```sh
kubectl apply -k .
```

The base creates:

* the CRDs of the `observatory.liken.sh` group
* a `ServiceAccount`, a `ClusterRole`, and a `ClusterRoleBinding`
* a `Role` and a `RoleBinding` that let the operator use its `Lease`,
  `observatory-operator` in `liken-system`, for leader election
* the operator, a `Deployment` with one replica in `liken-system`, the
  namespace of every `liken` operator. Its pod has two containers,
  `operator` and `sky`. Its label
  `cli.liken.sh/plugin: observatory` lets `liken plugins sync` find it
  and install the `kubectl liken observatory` plugin of the same
  version, from the image `ghcr.io/liken-sh/observatory-operator-cli`.

The operator watches every namespace. You choose the namespace for
your observatory, and the operator creates the observatory's pods,
`Service`s, and `Job`s in that namespace, next to its resources. So
the `ResourceQuota`, `NetworkPolicy`, Pod Security level, and RBAC
grants of that namespace apply to the observatory. All the resources
of one observatory go in one namespace, because they refer to each
other by name. This guide uses `observatory`:

```sh
kubectl create namespace observatory
```

This site also serves the [manifests](https://liken.sh/observatory/deploy/kustomization.yaml) as
raw YAML, if you want to read them first or write your own.

Check that the operator runs:

```sh
kubectl -n liken-system rollout status deployment/observatory-operator
kubectl -n liken-system logs deployment/observatory-operator
```

## Run the example observatory

The example declares a site named `lab` with two telescopes, `east`
and `west`, and a device of every kind the operator supports. Every
driver is an INDI simulator. Apply it:

```sh
kubectl apply -n observatory -f https://liken.sh/observatory/examples/simulators.yaml
```

Every kind is in the category `astro`, so one command lists the whole
observatory:

```sh
kubectl get astro -n observatory
```

The devices of `east` and `west` are `Idle`, because declaring
equipment starts nothing. The operator starts pods only for a
telescope that an active `Reservation` uses. The spare focuser is
`Inventory`, because it is in no optical train.

The last resource in the example is the `Reservation` `east-tonight`.
It has no start time, so it activates the `east` telescope at once.
Watch it work through its steps:

```sh
kubectl get rsv -n observatory -w
```

Each line shows the phase, the step that runs, and what that step
waits for. The first activation pulls the INDI images, so it takes
longer than later ones. The camera's activation cools the sensor to
-10 °C and waits until it gets there, which takes a few minutes on the
simulator.
To wait for the end in a script:

```sh
kubectl wait --for=condition=Ready reservation/east-tonight -n observatory --timeout=15m
```

When the reservation is `Ready`, the telescope's pods run, every
device is connected, the dome is open, the mount is unparked, and
PHD2 is connected to the guide camera and the mount:

```sh
kubectl get pods -n observatory
kubectl get mnt,cam,dome,guider -n observatory
```

[How a reservation runs](https://liken.sh/observatory/docs/concepts/how-a-reservation-runs/)
describes each step.

## Connect KStars

The reservation's status gives the address of the telescope's INDI
server:

```sh
kubectl get rsv east-tonight -n observatory -o jsonpath='{.status.endpoint.host}:{.status.endpoint.port}'
```

That address, `east-telescope.observatory.svc:7624`, works only inside
the cluster. From your desktop, forward the port:

```sh
kubectl port-forward -n observatory svc/east-telescope 7624
```

In KStars, open Ekos, create a profile, and set its mode to remote
with host `localhost` and port `7624`. Leave the device list empty, so
that Ekos uses every device the server offers. Start the profile, and the
INDI control panel lists the simulators by their INDI names, such as
`Telescope Simulator` and `CCD Simulator`.

For guiding, forward PHD2's event server too, in a second terminal:

```sh
kubectl port-forward -n observatory svc/east-guider 4400
```

In the Ekos guide module, choose PHD2 as the guider, with host
`localhost` and port `4400`. [Guide with PHD2](https://liken.sh/observatory/docs/guides/guide-with-phd2/)
covers the guider in full.

A port forward is enough for one person at one desktop. To reach the
telescope another way, see
[Reach the telescope from outside the cluster](https://liken.sh/observatory/docs/guides/reserve-a-telescope/#reach-the-telescope-from-outside-the-cluster).

## End the reservation

Delete the reservation to end the night:

```sh
kubectl delete reservation east-tonight -n observatory
```

The delete waits while the operator runs the deactivation steps. It
stops guiding, closes the dust cap, warms the camera, parks the mount,
parks the dome, and stops the pods. This takes a few minutes, mostly
for the camera to warm up. When the command returns, the equipment is
safe to power off.

## Collect metrics

The operator serves Prometheus metrics on port `9200`. If you run
prometheus-operator, add the monitoring component to your
`kustomization.yaml`, next to the base. It creates a `PodMonitor` in
`liken-system` and a Grafana dashboard in the `monitoring` namespace:

```yaml
resources:
  - https://github.com/liken-sh/liken//observatory-operator/deploy?ref=<version>
components:
  - https://github.com/liken-sh/liken//observatory-operator/deploy/monitoring?ref=<version>
```

[Metrics](https://liken.sh/observatory/docs/reference/metrics/) lists every series and suggests
alerts for a night of observing.

## Load the firmware of QHY cameras

Many QHY cameras power up as a bare chip with no firmware, and
`indi_qhy_ccd` cannot open one until the host writes the camera's
firmware into it. [`firmware-operator`](https://liken.sh/firmware/)
does that on every machine of the cluster, from the `Firmware`
objects in `deploy/firmware/`. There is one object for each bare QHY
chip that the `fxload` program of the `indi-qhy` image can load.
Install `firmware-operator` first, as its manual describes, because it
defines the `Firmware` resource. Then add the directory to your
`kustomization.yaml`, next to the base:

```yaml
resources:
  - https://github.com/liken-sh/liken//observatory-operator/deploy?ref=<version>
  - https://github.com/liken-sh/liken//observatory-operator/deploy/firmware?ref=<version>
```

The objects are cluster-scoped, and each one runs `fxload` from the
`indi-qhy` image of the same release as the operator's drivers. A
cluster without `firmware-operator` leaves this directory out. Every
other device works on such a cluster, but a QHY camera that needs
firmware stays a bare chip.
[QHY cameras that need firmware](https://liken.sh/observatory/docs/guides/connect-usb-equipment/#qhy-cameras-that-need-firmware)
lists which cameras the objects load.

The same directory has the objects for
[SBIG cameras](https://liken.sh/observatory/docs/guides/connect-usb-equipment/#sbig-cameras), which
run `fxload` from the `indi-sbig` image.

## Rollouts and failover

Only one copy of the operator acts at a time: the copy that holds the
`Lease` `observatory-operator` in `liken-system`. Two copies that
acted at once would both run the same reservation's steps on the same
devices. Every other copy only reads the `Lease`. It opens no watch,
creates no pod, and sends nothing to a device. To see which pod holds
the `Lease`:

```sh
kubectl -n liken-system get lease observatory-operator
```

A rollout starts the new pod next to the old one, and the new pod logs
that it is waiting for the `Lease`. When the old pod stops, it stops
running its reservations' steps and closes its INDI connections. It
waits until its last write to the API server returns, including the
`Event`s it posted, and then it releases the `Lease`. The new pod takes
the `Lease` within about 11 seconds. When an `Event` write does not
return within 5 seconds, the old pod exits without releasing the
`Lease`, and the new pod takes it when it expires, 30 to 41 seconds
later. The new pod reads which reservation uses each telescope from
the reservations' status, and continues each reservation from the step
that its status records. The INDI servers and the device pods keep
running during the rollout, so a connected device stays connected. When
the new version builds these pods in another way, a running session keeps
the old ones until it ends, as [Editing devices during a
session](https://liken.sh/observatory/docs/concepts/how-a-reservation-runs/#editing-devices-during-a-session)
explains.

When the pod that holds the `Lease` cannot renew it, for example
because its node lost the network, the pod stops writing 10 seconds
after its last successful renewal and exits within 25 seconds of it. A waiting
copy takes the `Lease` 30 to 41 seconds after the last renewal, so the
two copies never act at the same time. The base runs one replica, so
the waiting copy is either the replacement pod that Kubernetes starts
on another node, or the same pod after the kubelet restarts it.

Before you upgrade from a release whose `Mount` has no `status.lastPark`,
park every mount, because the new operator can't know that an older one
left a mount unparked under a dome.

## Upgrade from a base that created `observatory`

The base of releases before `2026.10.08-002` created the namespace
`observatory` and ran the operator in it. Later bases create no
namespace. A GitOps tool that prunes, such as Flux with `prune: true`,
deletes what a new version of a source no longer lists, so on the
upgrade it deletes `observatory` and every resource in it. Before you
upgrade, make the namespace independent of the base. Declare it in
your own manifests, or annotate it so that Flux keeps it:

```sh
kubectl annotate namespace observatory kustomize.toolkit.fluxcd.io/prune=disabled
```

Flux then deletes the old `Deployment`, `ServiceAccount`, `Role`,
and `RoleBinding` in `observatory`, and creates the operator in
`liken-system`. With `kubectl apply -k`, delete those four yourself
before you apply the new base. The old operator takes no part in leader
election, so nothing else stops it from acting on the same reservations
as the new one. The new operator finds the pods of a running
reservation in `observatory`, where they already run.

## Run a development build

A push to `main` that changes the operator publishes a development
build of it. Its version is the most recent release tag plus a suffix:
`2026.10.13-003-dev-012-93f85ef4` is 12 commits after release
`2026.10.13-003`, at commit `93f85ef4`. The summary of the CI run for
that commit gives the version. The tag `:latest` still points to the
most recent release.

A development build has no git tag, so the manifests pin to the
commit's full sha, and the image pins to the version:

```yaml
resources:
  - https://github.com/liken-sh/liken//observatory-operator/deploy?ref=<full 40-character sha>
images:
  - name: ghcr.io/liken-sh/observatory-operator
    newTag: <version>
```

A git fetch by commit needs all 40 characters of the sha. The eight
characters in the version are not enough.

The same build publishes the manifests as the OCI artifact
`oci://ghcr.io/liken-sh/observatory-operator-deploy:<version>`, with
the image set to that version. A Flux `OCIRepository` can pull that
artifact by the version, with no sha.

## Remove the operator

Remove your resources first, while the operator still runs:

```sh
kubectl delete -n observatory -f https://liken.sh/observatory/examples/simulators.yaml
```

A device with a running pod, and a telescope or an observatory that a
reservation uses, has the finalizer `observatory.liken.sh/deactivate`,
and its delete waits for the operator. If the operator is removed first, those
deletes never finish. [Deleting a running resource](https://liken.sh/observatory/docs/concepts/how-a-reservation-runs/#deleting-a-running-resource)
describes the finalizer and how to remove it by hand.

Then delete the base:

```sh
kubectl delete -k .
```

This deletes the CRDs, and with them every resource of the
`observatory.liken.sh` group that is left.
