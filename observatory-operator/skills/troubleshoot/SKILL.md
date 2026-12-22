---
name: troubleshoot
description: "Find why a reservation failed or waits, from the step and the device its status names: a reservation in Wait or Requires with Waiting for ... SetUp=True or Safe=True, a Missing Telescope, ParentFound False, HorizonFound False, two devices on one driver in StartSite or PowerOn, a missing outbox PersistentVolumeClaim, a pod that stays Pending in StartDevices, a QHY camera whose Firmware object reports a failed upload, a device that does not connect, a device in Error because its driver does not serve the kind, a device that waits for the next session, an action that times out, a park that a lock refused with MountUnparkRefused or DomeParkRefused, a failed job, or a delete that does not finish. Then run the failed step again with the retry annotation. Use when a Reservation is Failed or stuck, when a device reports Error, or when a resource will not delete."
---

This skill is the guide at https://liken.sh/observatory/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot

Start from the reservation. Its status names the step that failed or
waits, and the step's summary names the device:

```sh
kubectl get rsv -n observatory
kubectl describe reservation east-tonight -n observatory
```

`kubectl describe` lists every step with its state and summary, and
the reservation's Events: one for each step that ends, with the time
it took, and a `Warning` for a step that failed. The `Ready`
condition's message gives the same step and device in one line.

Then read the device that the summary names, and the operator's log:

```sh
kubectl describe mount east -n observatory
kubectl logs -n liken-system deployment/observatory-operator
```

## The reservation stays in Wait

The `Wait` step waits for the reservation's `spec.start`, for the
telescope to exist, for the `spec.requires` of the `Observatory` and
its devices, and for the telescope to be free. The summary says which:

* `Waiting until <time>`: `spec.start` has not come yet.
* `Missing Telescope east`: no `Telescope` of that name exists in
  `observatory`. Check the name and the namespace.
* `Waiting for Observatory lab SetUp=True`: a requirement of the
  observatory or of a device on its server does not hold, as [The
  reservation stays in Requires](#the-reservation-stays-in-requires)
  describes.
* `Waiting for Reservation <name>`: the other reservation holds the
  telescope, or it waits for the telescope too and comes first.
  Waiting reservations take a telescope in order of `spec.start`, then
  of creation time. This one takes the telescope after the other one
  is `Released`. A `Failed` reservation keeps the telescope until you
  delete it or its `end` time passes.
* `Telescope east is being deleted`: a delete of the telescope or its
  observatory is in progress.

## The reservation stays in Requires

`Requires` is waiting for each condition that the `spec.requires` of
the `Telescope` and of its devices lists. Its summary lists the ones
that are not true yet, such as
`Waiting for Telescope east SetUp=True, WeatherStation lab Safe=True`:

* `SetUp=True`: nobody confirmed that the resource is set up tonight,
  or the confirmation expired at dawn. Read who wrote it last and
  when, then confirm it once the equipment is ready:

  ```sh
  kubectl get telescope east -n observatory \
    -o jsonpath='{.status.conditions[?(@.type=="SetUp")]}'
  kubectl liken observatory set-up telescope east -n observatory
  ```

* `Safe=True`: the weather station reports bad weather, and the
  reservation starts when it reports `Safe`.
* `spec.requires[0] of Telescope east: no WeatherStation roof`: the
  requirement names a resource that does not exist. Correct the name.

A requirement that names the `Safe` of a weather station on the
observatory's server belongs on the `Telescope`, not the
`Observatory`. The `Wait` step checks the observatory's requirements
before it starts the station, so the station never reports `Safe` and
the reservation waits until dawn.

A reservation that still waits at dawn ends. The step is `Skipped`
with `Dawn came at ...` and the conditions it waited for, and the
reservation is `Released` with the telescope's equipment never
powered on. Create a new reservation for the next night.

When the summary says that `sky` doesn't answer, continue with [an
Observatory reports NightKnown
False](#an-observatory-reports-nightknown-false).

## An Observatory reports NightKnown False

The operator asks `sky`, the second container of its pod, when each
night ends. `NightKnown` `False` with the reason `SkyNoAnswer` means
that `sky` doesn't answer and that the operator doesn't know when this
night ends. The message ends with the error. The operator waits up to 30
seconds after each try, and a try takes 10 seconds or more when `sky` is
slow. So the condition turns `True` within about a minute after `sky`
answers again.

The reason `SkyRefused` means that `sky` runs and can't compute this
night, and the message ends with its reason. `sky` refuses a time before
1973, for example, which a machine with no battery for its clock has
until NTP sets the time. Correct what the message names. The operator
asks again every 30 seconds.

Weather triggers, parking, and the end of a reservation still work. A
running session keeps running. A `SetUp` with no `--until` doesn't
expire. A reservation doesn't start when it has waited for a requirement,
or when it needs that `SetUp`, in `spec.requires` or in the `requires` of
an activation's action. A dome that rain closed stays closed
when the action that opens it again requires that `SetUp`, and a
trigger's `job` that requires it waits too when the trigger is on a
condition such as `Safe` `True`. A `job` on `Safe` `False` runs at once.
To observe
before `sky` is back, give the confirmation its own end, and create a
new reservation:

```sh
kubectl liken observatory set-up telescope east -n observatory --until 6h
```

Read the state of the container `sky`, then its log and the operator's:

```sh
kubectl describe pod -n liken-system -l app=observatory-operator
kubectl logs -n liken-system deployment/observatory-operator -c sky
kubectl logs -n liken-system deployment/observatory-operator -c operator
```

The pod shows `1/2` in the `READY` column while `sky` is down. If the
container waits with `ImagePullBackOff`, correct the tag of
`ghcr.io/liken-sh/sky` in your `kustomization.yaml`. [Install the
operator](https://liken.sh/observatory/docs/guides/install/#apply-the-manifests) says which one to
use.

## A new version of the operator doesn't roll out

An upgrade starts the new pod beside the old one, and stops the old one
only when both containers of the new pod are `Ready`. When the new pod's
`sky` can't start, the upgrade waits, and two pods stay:

```console
$ kubectl get pods -n liken-system -l app=observatory-operator
NAME                                    READY   STATUS             RESTARTS   AGE
observatory-operator-5c9f7d8b6d-x2k4q   2/2     Running            0          12d
observatory-operator-7b64c5f9c8-m8n7w   1/2     ImagePullBackOff   0          6m
```

Your observatory keeps working in this state. The old pod still runs your
reservations and closes up in bad weather, at the old version. Don't
delete it.

After 10 minutes, the default `progressDeadlineSeconds` of a
`Deployment`, `kubectl rollout status` ends with the error `exceeded its
progress deadline`. When Flux applies the operator with `wait` or
`healthChecks`, its health check fails too, and the `Kustomization` isn't
`Ready`. Neither stops the old pod, and the upgrade still completes once
`sky` starts.

To find the cause, describe the new pod by its name, because
`deployment/observatory-operator` can select the old one:

```sh
kubectl describe pod -n liken-system observatory-operator-7b64c5f9c8-m8n7w
```

The state of the container `sky` and the Events at the end name the
cause. For `ImagePullBackOff`, correct the tag of `ghcr.io/liken-sh/sky`
in your `kustomization.yaml`, as [Install the
operator](https://liken.sh/observatory/docs/guides/install/#apply-the-manifests) describes, and apply
it again. Kubernetes then replaces the pod that doesn't start. The upgrade
is done when one pod is left with `2/2`:

```sh
kubectl rollout status -n liken-system deployment/observatory-operator
```

A `sky` that starts and exits again can let the upgrade through, because
a container counts as `Ready` while it runs. The new version of the
operator then works without `sky`, and [the Observatory reports
NightKnown False](#an-observatory-reports-nightknown-false).

## A resource reports ParentFound False

A resource whose parent does not exist reports `ParentFound` `False`,
and the message names the missing parent. The operator does nothing
for the resource until the parent exists. Check the parent field for
a typo, and check that the parent is in the same namespace.

## A telescope reports HorizonFound False

A `Telescope` whose `spec.horizon` names a `Horizon` that does not
exist reports `HorizonFound` `False`, and the message names the
missing horizon, such as `Missing Horizon yard`. The telescope still
runs, and a reservation of it still activates. Create the `Horizon` in
the telescope's namespace, or correct the name in `spec.horizon`:

```sh
kubectl get horizons -n observatory
```

While the `Horizon` is missing, `astrophotography-operator` counts
the telescope's horizon as 0° at every azimuth. A slew that KStars
asks for is not checked against the horizon, whether or not the
`Horizon` exists, as [Save the horizon of each
place](https://liken.sh/observatory/docs/guides/describe-your-equipment/#save-the-horizon-of-each-place)
describes.

## StartSite or PowerOn fails: two devices name one driver

One INDI server runs each driver once. When two devices on one server
name the same driver, the step fails, and its message names both
devices and the driver. Give one of the devices another driver, move
it to another telescope, or remove its parent field to keep it in
inventory.

A device that you add to a running server during a session does not
start until the next session, so it cannot stop a device that is
already running. When it names the driver of a device on that server,
the next session's `StartSite` or `PowerOn` fails as above.

## PowerOn fails: the outbox does not exist

The summary of `PowerOn` reads `Failed: the PersistentVolumeClaim
east-frames that spec.outbox.claimName names is not in the namespace
observatory`. The step fails before it starts the telescope's server. Create the claim in the
reservation's namespace, or correct `spec.outbox.claimName`, and then
[run the failed step again](#run-a-failed-step-again). The retry
records the outbox again from the spec.

## A device does not start or move during a reservation

A running server keeps the devices that it started until the
reservation ends, as
[Editing devices during a session](https://liken.sh/observatory/docs/concepts/how-a-reservation-runs/#editing-devices-during-a-session)
describes. A device that you added during the session is `Idle`, and
its `Ready` message names the reservation it waits for, such as
`Starts at the next reservation, after Reservation east-tonight ends`.
A device that you moved keeps running where it was, and its
`ParentFound` condition has the reason `MovePending` and says where it
goes. An edit of an `OpticalTrain`, an `OpticalTube`, a `Guider`, or
the reservation's `spec.outbox` also waits for the next reservation.
An edit of the outbox or of a FITS keyword sets the reservation's
`EditsPending` condition to `True` with the reason `EditPending`, and
its message names each change.

The reservation's `status.session` records what the session started
with, and the operator uses that record until the reservation ends. To
apply your edits, end the reservation, or let it reach its `end`, and
reserve the telescope again. When the reservation is `Failed` in an
activation step, fix the spec and
[run the failed step again](#run-a-failed-step-again) instead, because
the retry records the session again from the specs as they are.

## StartDevices fails: a device never appears

This step starts each device's pod and waits until its driver appears
on the INDI server. It fails after 10 minutes. Look at the pod of the
device that the summary names:

```sh
kubectl get pod east-mount -n observatory
kubectl describe pod east-mount -n observatory
```

* **The pod is `Pending`.** Its `ResourceClaim` matches no free
  device. Check that the machine publishes the device and that the
  `DeviceClass` selects it, as
  [Connect USB equipment](https://liken.sh/observatory/docs/guides/connect-usb-equipment/) describes.
  A camera on a vendor SDK, such as a ZWO ASI, publishes whole under
  its port path, such as `usb-1-2`, so select it by its vendor and
  product. A camera's pod also stays `Pending` when its node cannot
  mount the outbox, such as a `ReadWriteOnce` volume bound on another
  node. The step's summary gives the scheduler's message, such as
  `volume node affinity conflict`. Bind the claim on the camera's
  node, or name another claim, and run the failed step again.
* **A QHY camera's pod is `Pending`.** The camera can still be a bare
  chip that waits for its firmware. Look for the bare chip in the
  node's `ResourceSlice`: its `vendor` and `product` match a rule of
  `deploy/firmware/`, such as `1618` and `0920` for a QHY5L-II. Then
  read the status of the `Firmware` object for that chip, which is
  named `qhy-<vendor>-<product>`:

  ```sh
  kubectl get firmware qhy-1618-0920 -o yaml
  ```

  The status reports each upload and why one failed, and the
  [`firmware-operator` manual](https://liken.sh/firmware/) explains
  it. When the cluster has no object for the chip, either the cluster
  does not run `firmware-operator` with `deploy/firmware/`, or the chip
  is an FX3 chip, which `deploy/firmware/` does not load yet.
  [QHY cameras that need firmware](https://liken.sh/observatory/docs/guides/connect-usb-equipment/#qhy-cameras-that-need-firmware)
  explains both. When the camera is loaded, check that its
  `DeviceClass` selects the product ID after the load. An SBIG camera
  works the same way, and its object is named `sbig-0d97-<product>`.
* **The image does not pull.** A vendor's driver image is large, so
  the first pull on a slow link can take most of the 10 minutes. Run
  the step again once the image is on the node.
* **The pod runs, but the driver never appears.** Check that
  `spec.driver.name` names a driver that the image has. Check the spelling
  against the [INDI device list](https://indilib.org/devices.html)
  and [Drivers and images](https://liken.sh/observatory/docs/reference/drivers-and-images/).

## Connect fails

The operator connects each device and waits for the driver to answer.
A driver that cannot reach its hardware returns an error, and the
step's summary names the device. For a USB device, check the port as
[Check the port](https://liken.sh/observatory/docs/guides/connect-usb-equipment/#6-check-the-port)
describes.
The INDI server's log shows the driver's own messages:

```sh
kubectl logs -n observatory east-telescope
```

## A device reports Error: its driver does not serve the kind

After `Connect`, the operator checks that each device defines the
properties of its resource's kind, such as `FILTER_SLOT` for a
`FilterWheel` or `CCD_EXPOSURE` for a `Camera`. When the device does
not define them, the resource reports `Error`, and its `Ready` message
names the property,
such as
`INDI device <device> defines no FILTER_SLOT after it connects, so it serves no FilterWheel`.
The step's summary names it too, and the rest of the telescope starts.

* **A camera with a built-in wheel and no wheel attached.** Attach the
  wheel, or delete the `FilterWheel`. When the driver defines the
  property later, the resource reports `Connected`, gets its settings,
  and runs its activation.
* **The wrong driver.** Some drivers list an interface in
  `DRIVER_INTERFACE` and define none of its properties. The operator
  reads the properties, not `DRIVER_INTERFACE`. Check the driver's properties in
  KStars, and choose the driver that defines them.
* **A driver that does not answer.** The operator requests the driver's
  properties and waits 30 seconds for a reply. When none comes,
  the `Ready` message is
  `INDI device <device> did not answer a request for its properties`,
  with the error. The operator requests them again only when the device's
  `CONNECTION` changes, such as when you connect the device again from
  KStars. The INDI server's log shows the driver's own
  messages.

A resource that names another in `spec.device` reports `Error` before
it connects when the operator cannot serve it from that resource: the
resource does not exist, is on another INDI server or on none, runs no
driver of its own, or serves another resource of the same kind
already. The `Ready` message names the case.
[Describe your equipment](https://liken.sh/observatory/docs/guides/describe-your-equipment/#a-device-that-another-device-serves)
gives the rules.

## An activation or trigger action fails

Each action has a timeout, and its summary says what it waited for.
Read the procedures of the resource:

```sh
kubectl get dome lab -n observatory -o jsonpath='{.status.procedures}' | jq
```

* **`Waiting for WeatherStation lab Safe=True`**, and then a timeout:
  the action's `requires` never became true. The procedure worked as
  written, and the night was not safe.
* **`Waiting for WeatherStation lab Safe=False to end, because it closes
  Dome lab`**, and then a timeout: a trigger that closes the dome holds,
  so nothing opens. Wait for safe weather, and then retry. The summary
  names a dome's `MoveStopped` in the same way.
* **A closing trigger is `Failed`, and `attempts` in its run grows.** The
  operator still tries to close the device, at least every 2 minutes. The
  summary says why the last try did not start the move. When the summary
  is about a move that started, or `attempts` no longer grows, look at
  the device's `MoveStopped` condition.
* **A park lock refused the move.** The device posts a `Warning`:
  `MountUnparkRefused` on a `Mount` that cannot unpark while the dome
  is parked, or `DomeParkRefused` on a `Dome` that cannot park while a
  mount is unparked. In a trigger, add `after: [{kind: Mount}]` to the
  dome's park, as
  [React to the weather](https://liken.sh/observatory/docs/guides/automate-the-equipment/#react-to-the-weather)
  shows.
* **A `job` failed.** The summary gives the exit code and the last
  lines of its output. Its logs stay for an hour:

  ```sh
  kubectl get jobs -n observatory -l observatory.liken.sh/role=job
  kubectl logs -n observatory job/<name>
  ```

## A device stopped in the middle of a move

The condition `MoveStopped` of a `Dome`, a `Mount`, or a `DustCap` is
`True` when the operator moved the device and it did not arrive. The
reservation has the condition too, and both show it in `kubectl get`:

```sh
kubectl get dome,mount,dustcap -n observatory
kubectl get dome lab -n observatory \
  -o jsonpath='{.status.conditions[?(@.type=="MoveStopped")].message}'
```

The operator does not move the device again by itself, not even when it
rains, because a person may have stopped it for a reason. **The roof
can be open.** Go and look, or use a camera that shows the equipment.
When nothing is in the way, do one of these:

* Let the operator move it again:

  ```sh
  kubectl annotate dome lab -n observatory observatory.liken.sh/retry=1
  ```

  This runs the device's failed trigger again if its condition still
  holds. When the reservation's `Deactivation` step failed, retry the
  reservation too, as [Run a failed step
  again](#run-a-failed-step-again) shows.
* Complete the move yourself, for example in KStars. The condition
  turns `False` when the device arrives.

## A mount is unparked when the reservation ends

`Disconnect` fails with `Mount east is unparked, so it stays connected`
when somebody unparked the mount after the `Deactivation` step parked
it. The telescope keeps its connection and its power, and the dome
refuses to park over the mount. Look at the equipment, and park the
mount in KStars or with this command, which names the example
observatory's simulator:

```sh
kubectl -n observatory exec east-telescope -- indi_setprop "Telescope Simulator.TELESCOPE_PARK.PARK=On"
```

When the `Mount`'s `Parked` condition is `True`, retry the reservation:

```sh
kubectl annotate reservation east-tonight -n observatory observatory.liken.sh/retry=1
```

When the message says that the mount is not connected, or that it
reports no park state, check its cable, its power, and its driver's log
first. The operator connects the mount again when its driver runs. If
the driver can't run again, park the mount by hand, delete the `Mount`,
remove its finalizer as in [A delete does not
finish](#a-delete-does-not-finish), and retry the reservation.

## The dome does not close after a reservation was removed

When somebody removes the finalizer of a reservation before its mount
parked, the operator stops the mount's driver, and the mount stays
where it was. The dome then refuses to park, because it
could close on the mount, and the reservation that ends last fails. The
`Mount`'s `status.lastPark` is `Unparked`, and the observatory's
condition `LocksRelayed` names the mount and the telescope:

```sh
kubectl get observatory lab -n observatory \
  -o jsonpath='{.status.conditions[?(@.type=="LocksRelayed")].message}'
```

Look at the equipment, and then reserve the telescope again. When its phase is `Ready`,
delete the new reservation. The mount parks in the `Deactivation` step,
and then the dome closes. If the mount can't move, or its driver can't
start because its pod is on a node that is lost, park it by hand and
delete the `Mount`. Do the same when the `Telescope` is gone, or when
the `Mount` or the `Telescope` now belongs to another observatory,
because the mount still stands under this dome. [A delete does not
finish](#a-delete-does-not-finish) says what to do when the `Mount`
stays.

## A park, a close, or a warm is not done

At the end of a session, `Deactivation` fails with a summary such as
`Mount east: state: Parked: not done: INDI device Telescope Simulator
defines no EQUATORIAL_EOD_COORD after it connects, so it serves no
Mount`. The driver served the device earlier in the session, and then
restarted without its hardware. `SafeToPowerOff` stays `False`, because the mount
can be unparked. Check the device's cable and power, and delete its pod
to start the driver again. When the device's `Ready` is `True`, retry
the reservation as described below.

A `warm` fails with a summary such as `Camera east-main: warm: 5 °C
within 0.5 °C: timed out after 10 min: no temperature from Camera
east-main: waiting for its driver to report one` when the camera went
away and didn't come back with a readable sensor. The sensor may still be
cold, so leave the camera's power on. Check its cable and its driver's
pod in the same way. When `kubectl describe camera east-main` shows a
temperature again, retry the reservation. A summary such as `timed out
after 30 min: Camera east-main went away during its warm-ups` means that
the camera came back each time but didn't stay. Its cooler was left on.
Find out why its driver restarts before you retry.

Two other summaries mean that the cooler can still be on. `but its cooler
did not switch off` means that the driver refused the change or didn't
answer. `its driver defines no CCD_COOLER` means that the operator has no
way to switch the cooler off, for example because the driver came back
without part of its properties. Leave the camera's power on, delete the
camera's pod to start the driver again, and retry the reservation.

When the device can't work again tonight, the message also says how to
end the session without it. Close a dome or a dust cap by hand, or let a
camera warm by itself, then remove `spec.deactivation` from the resource
and retry the reservation. Don't do that for a mount, because the dome
could then close on it. Park the mount by hand, delete the `Mount`, and
remove its finalizer, as in [A delete does not
finish](#a-delete-does-not-finish).

## Run a failed step again

After a failed activation step, the telescope stays as the steps left
it, so you can look at it, and even connect KStars to fix a setting.
After a failed deactivation step, the reservation keeps its finalizer,
because the equipment may not be safe to power off. In both cases, fix
the cause, and then run the failed step again:

```sh
kubectl annotate reservation east-tonight -n observatory observatory.liken.sh/retry=1
```

The operator removes the annotation when it starts the step. For a
failed activation step, it first records the session again in
`status.session` from the specs as they are, because the record holds
the spec that failed. So a driver, a power output, or a claim that you
fixed takes effect, and the step replaces each pod that the old spec
built. A device that you moved out of the session runs its
`deactivation` at the retry and leaves the session, and the operator
switches off a power output that no recorded device names any more.
The steps then run again from the first step that reads what you
changed, such as `PowerOn` for a device's power output. A retry of a
failed deactivation step keeps the record, because deactivation must
stop what the session started. To give up on a failed activation
instead, delete the reservation, and deactivation runs from its first
step.

A trigger's run that failed does not run again for the same change of
its condition. The same annotation on the resource runs it again, if
the condition still holds:

```sh
kubectl annotate dome lab -n observatory observatory.liken.sh/retry=1
```

## A delete does not finish

A resource that the operator has started something for has the
finalizer `observatory.liken.sh/deactivate`, and its delete waits for
the operator to stop it. A deleted device first runs its deactivation,
so a dust cap closes and a dome parks. A deleted telescope ends its
reservation first. This can take minutes.

If the operator is not running, the delete waits until it returns.
To let a resource go at once, remove the finalizer by hand:

```sh
kubectl patch dustcap east -n observatory --type=merge -p '{"metadata":{"finalizers":null}}'
```

A deleted `Mount` whose park failed waits for you. Its driver has
stopped, so the operator can't tell where the mount points, and it keeps
the observatory's dome from closing on it. The `LocksRelayed` condition
of the `Observatory` then says `Waiting for Mount east to report
TELESCOPE_PARK`. Park the mount by hand, or check that the dome clears
it, and then remove the finalizer:

```sh
kubectl patch mount east -n observatory --type=merge -p '{"metadata":{"finalizers":null}}'
```

Removing the finalizer skips the device's deactivation, so its equipment stays as it is.
[Deleting a running resource](https://liken.sh/observatory/docs/concepts/how-a-reservation-runs/#deleting-a-running-resource)
explains what happens to each kind.
