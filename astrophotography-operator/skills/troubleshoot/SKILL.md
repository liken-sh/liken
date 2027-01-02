---
name: troubleshoot
description: "Find why a Target does not start, stops, or does not reach the archive, from its conditions and Events and the reservation's Events, and fix it: a target with no reservation, Imaging False with OutboxFull, OutboxNotReady, ExposureFailed, GuidingFailed, NoFilter, NoTrain, SlewFailed, CenteringFailed, or Deleting, ArchiveAvailable False with ClaimMissing, Unschedulable, CopyFailed, VerifyFailed, or NameConflict, the Events AstrophotographyNoOutbox, AstrophotographyIdle, AstrophotographyOutboxPending, AstrophotographyOutboxFull, AstrophotographyNotCentered, PromotionReportLost, and PromotionRetry, the retry annotation for a frame that failed, a plate-solver that does not run, a Solver that is not Ready, a target that does not delete, and an outbox claim that does not delete. Use when a target does not image, when frames stay pending, or when a condition is False."
---

This skill is the guide at https://liken.sh/astrophotography/docs/guides/troubleshoot/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Troubleshoot

This guide starts from what the target and the reservation report, and
gives the cause and the fix for each reason. Problems with the
equipment itself, such as a reservation that is `Failed` or a device
that does not connect, are `observatory-operator`'s:
[its troubleshoot guide](https://liken.sh/observatory/docs/guides/troubleshoot/)
covers them.

These commands show most of what you need. The examples use the target
`m42` and the reservation `east-tonight` in the namespace
`observatory`:

```sh
kubectl get targets -n observatory -o wide
kubectl describe target m42 -n observatory
kubectl describe reservation east-tonight -n observatory
kubectl logs -n liken-system deployment/astrophotography-operator
```

The target's `Event`s record each change of its conditions, with the
reason and the message. The reservation's `Event`s with the prefix
`Astrophotography` record what the operator did with the telescope. The
API server deletes an `Event` an hour after its last write, and the
log keeps every attempt.

## A target does not start

The target's `RESERVATION` column is empty while a reservation is
`Ready`. Check each of these:

* The reservation's `spec.holder` is exactly
  `astrophotography-operator`, and it is in the target's namespace.
* The reservation is `Ready`:
  `kubectl get reservation east-tonight -n observatory`. Until then,
  `observatory-operator` is still starting the equipment.
* The reservation has an outbox. Without one, it gets the `Warning`
  `AstrophotographyNoOutbox` and images nothing. `spec.outbox` takes
  effect at the next session, so end the reservation and create it
  again with the outbox.
* The target's `opticalTrain` is one of the session's trains:
  `kubectl get reservation east-tonight -n observatory -o jsonpath='{.status.session.trains}'`.
  A target with no `opticalTrain` needs a telescope with exactly one
  imaging camera.
* The target is not suspended or being deleted, and `Complete` is not
  `True`.
* The target is above the telescope's horizon. A target below it has
  `Imaging` `False` with the reason `BelowHorizon`, and the message
  gives its altitude, the horizon's altitude there, and when it rises.
* No other `Ready` reservation has claimed the target. A target's
  `RESERVATION` column shows the reservation that claimed it.
* The target did not fail earlier on this reservation. See
  [Run a released target again](#run-a-released-target-again).

When no target is eligible, the reservation gets the `Event`
`AstrophotographyIdle`. When another target has a higher `priority`,
the operator images it first. [Declare a target](https://liken.sh/astrophotography/docs/guides/declare-a-target/#choose-which-target-goes-first)
explains the order.

## Imaging is False

The reason of the `Imaging` condition says why the target does not
image now, and its message gives the detail:

```sh
kubectl get target m42 -n observatory \
  -o jsonpath='{.status.conditions[?(@.type=="Imaging")]}'
```

| Reason | What it means | What to do |
|---|---|---|
| `Waiting` | The reservation that imaged the target ended, or a reservation images another target first. The message says which. | When the reservation ended, reserve the telescope again. The target keeps its progress. |
| `Suspended` | `spec.suspend` is `true`. | Set it to `false`. |
| `Deleting` | A person deleted the target while frames of it are pending in an outbox. The finalizer blocks the delete until promotion moves them. | Nothing, or see [A target does not delete](#a-target-does-not-delete). |
| `BelowHorizon` | The target is at or below the horizon of the reservation's telescope, or will be when its next frame ends: the `Horizon` that the `Telescope`'s `spec.horizon` refers to, or 0° when it refers to none or the `Horizon` does not exist. A target that sets during imaging is released before its next frame. The message gives the target's altitude and azimuth at the time it is below, the horizon's altitude there, and when the target rises. | Nothing. A reservation claims the target when it rises, if no other target has the telescope. If the horizon is wrong, edit the `Horizon`. If the message says `will be at` and the target is never above the horizon for a whole frame, use a shorter `exposure`. |
| `SkyNoAnswer` | `sky`, the sidecar that computes where a target is, doesn't answer, so the mount doesn't slew. The message gives the error. The operator asks again every 30 seconds, and a frame that is exposing goes on. | See [The sidecar sky does not answer](#the-sidecar-sky-does-not-answer). |
| `SequencesDone` | Every frame the sequences want is pending or archived. | Nothing. `Complete` turns `True` when the last frame reaches the archive. If it stays `False`, see [A frame does not reach the archive](#a-frame-does-not-reach-the-archive). |
| `OutboxFull` | The outbox has less than three frames' size free. The reservation gets the `Warning` `AstrophotographyOutboxFull`. The operator keeps the target and exposes again when space is free. | With `promotion: Continuous`, check that promotion moves frames out. With `AfterReservation`, nothing frees space before the reservation ends, so give the outbox more space. |
| `OutboxNotReady` | The outbox pod of the reservation, which each frame needs, doesn't answer yet. The operator keeps the target, and slews to it when the outbox pod answers. This is normal for some seconds at the start of a reservation. Between two targets, the mount keeps tracking the last one during the wait, and PHD2 keeps guiding. | Read the message, which has the reason when the outbox pod can't start. See [plate-solver does not run](#plate-solver-does-not-run). |
| `ExposureFailed` | The last exposure produced no frame. The driver reported `Alert`, did not finish within the exposure plus 2 minutes, or saved the frame under another name, or the outbox pod did not respond. The operator keeps the target and starts the next frame a minute later. | Read the message. A frame under another name means a client, such as Ekos, changed the camera's upload settings. An outbox pod that does not respond is often still starting. See `AstrophotographyOutboxPending` below. |
| `GuidingFailed` | PHD2 did not respond, found no star, refused a guide or a dither command, or did not settle. The message gives PHD2's reason. The operator keeps the target and guides again a minute later. | Clouds hide the star most often. Check PHD2 in KStars, as [Guide with PHD2](https://liken.sh/observatory/docs/guides/guide-with-phd2/) describes. When PHD2 did not stop for a slew, the operator released the target: edit the target to make it eligible again. |
| `NoFilter` | The target uses a filter that the train's `FilterWheel` does not have, or the train has no `FilterWheel`. Before the slew, the operator checks the filters of the centering and of each sequence that has frames left, so a wrong name releases the target before the mount moves. A train with no `FilterWheel` fails at the first frame that needs a filter, after the slew. The operator released the target. | Fix the filter's name in the target. The names are in the `FilterWheel`'s `spec.filters`. |
| `NoTrain` | The session has no imaging camera on the target's `opticalTrain`. The operator released the target. | Fix `opticalTrain` in the target, or reserve the telescope that has the train. |
| `SlewFailed` | The mount refused to unpark, to track, or to slew, did not finish slewing within 10 minutes, or the session has no `Mount`. The operator released the target. | Check the mount in KStars or in its resource's status, then edit the target or reserve again. |
| `CenteringFailed` | No centering frame solved, the rounds ran out outside the tolerance, or the outbox pod, the solver, the camera, or the mount failed. The message says which. The operator released the target. | Read the message and `status.centering`. For a frame that does not solve, [the solver guide](https://liken.sh/astrophotography/docs/guides/set-up-a-solver/#when-a-frame-does-not-solve) has the fix for each message. A tolerance smaller than the mount can reach needs a larger `centering.tolerance` or more `centering.attempts`. |

A target that the operator released keeps its counts, and the operator
moves on to the next eligible target of the namespace.

## The sidecar sky does not answer

While targets report `SkyNoAnswer`, read the state of the operator's pod
and the log of its container `sky`:

```sh
kubectl describe pod -n liken-system -l app=astrophotography-operator
kubectl logs -n liken-system deployment/astrophotography-operator -c sky
```

The kubelet restarts `sky` when it exits, and the reservation goes on by
itself once `sky` answers. When `sky` never started, the kubelet doesn't
start the container `operator` either: the pod stays in `Init`, the
targets keep the conditions that they had, and nothing is imaged or
promoted. If the pod waits with `ImagePullBackOff`, correct the tag of
`ghcr.io/liken-sh/sky` in your `kustomization.yaml`. [Install the
operator](https://liken.sh/astrophotography/docs/guides/install/#apply-the-manifests) says which one to
use.

## plate-solver does not run

`plate-solver` runs as a sidecar in each reservation's outbox pod
and in the pod of each `Solver`. It finds the stars of a centering
frame, and where they are on the sky.

When it fails, the kubelet restarts it, and the operator asks it again
for a minute. After that, the target gets `CenteringFailed` with
`plate-solver gave no answer` in the message. Read its log, and why it
last ended:

```sh
kubectl describe pod -n observatory -l astrophotography.liken.sh/outbox=east-tonight
kubectl logs -n observatory deployment/east-tonight-outbox -c plate-solver --previous
```

`OOMKilled` means that a frame needed more than the memory limit of the
container, 512 MiB. Please [report
it](https://github.com/liken-sh/liken/issues) with the size of your
frames.

When `plate-solver` never started, the outbox pod doesn't start either, and
the operator takes no frame at all. The reservation gets the `Warning`
`AstrophotographyOutboxPending` with the reason. The target gets
`Imaging` `False` with the reason `OutboxNotReady`, and the mount doesn't
slew to it. The night goes on by itself when the outbox pod answers. If
the pod waits with `ImagePullBackOff`, its `Event`s name the image. For
`ghcr.io/liken-sh/plate-solver`, correct the tag in your
`kustomization.yaml`. `ghcr.io/liken-sh/astrophotography-operator-frames`
has the tag of the operator. [Install the
operator](https://liken.sh/astrophotography/docs/guides/install/#apply-the-manifests) says more about both.

## Run a released target again

A target that failed with `NoFilter`, `NoTrain`, `SlewFailed`,
`CenteringFailed`, or a PHD2 that did not stop is not taken again by
the same reservation until its `spec` changes. The target's
`status.failed` records the reservation and the `metadata.generation`
of the spec that failed, so a restart of the operator does not clear it:

```sh
kubectl get target m42 -n observatory -o jsonpath='{.status.failed}'
```

The fix is often an edit of the target, which makes it eligible at
once. When the cause was elsewhere, such as a mount you fixed by hand,
a new reservation takes the target again. To run it on the same
reservation, suspend the target and resume it. Each patch changes the
spec, so the recorded failure no longer applies:

```sh
kubectl patch target m42 -n observatory --type merge -p '{"spec":{"suspend":true}}'
kubectl patch target m42 -n observatory --type merge -p '{"spec":{"suspend":false}}'
```

The operator clears `status.failed` when the reservation it names ends,
or when that reservation claims the target again after an edit.

## The reservation's Events

| `Event` | Type | What it means | What to do |
|---|---|---|---|
| `AstrophotographyNoOutbox` | `Warning` | The reservation has no outbox, so the operator images nothing. | Create the reservation again with `spec.outbox`. |
| `AstrophotographyIdle` | `Normal` | No target of the namespace is eligible. | See [A target does not start](#a-target-does-not-start). When every target is done, end the reservation. |
| `AstrophotographyUnparked` | `Normal` | The operator unparked the mount before a slew. | Nothing. |
| `AstrophotographyOutboxPending` | `Warning` | The outbox pod cannot start. The message gives the reason of the scheduler or the kubelet. | An outbox claim with the access mode `ReadWriteOncePod` cannot work, because the camera's pod already mounts it. Use `ReadWriteOnce`. For an image that can't be pulled, see [plate-solver does not run](#plate-solver-does-not-run). Otherwise follow the reason. |
| `AstrophotographyOutboxFull` | `Warning` | A target found the outbox full. | See `OutboxFull` above. |
| `AstrophotographyNotCentered` | `Warning` | The target refers to a `Solver` that is missing or not `Ready`, so the operator images it without centering. | See [A Solver is not Ready](#a-solver-is-not-ready). A `Solver` that turns `Ready` centers the next claim of the target. |

## A frame does not reach the archive

Frames stay in `pending`, or `ArchiveAvailable` is `False`. The
operator moves frames with promotion `Job`s named
`<Target>-promote-<number>` in the target's namespace:

```sh
kubectl get target m42 -n observatory \
  -o jsonpath='{.status.conditions[?(@.type=="ArchiveAvailable")]}'
kubectl get jobs -n observatory -l app.kubernetes.io/managed-by=astrophotography-operator
```

| Reason | What happened | What to do |
|---|---|---|
| `ClaimMissing` | The claim in `archive.claimName` does not exist. | Create the claim in the target's namespace. The next frame starts a `Job`. |
| `Unschedulable` | No node can mount both the outbox and the archive. | Use a `ReadWriteMany` archive, or a `local-path` archive on the outbox's node. [Where the `Job` runs](https://liken.sh/astrophotography/docs/concepts/archive/#where-the-job-runs) explains why. |
| `CopyFailed` | A read, a write, or a rename failed, or the `Job` failed. | Read the `Job`'s log: `kubectl logs -n observatory job/m42-promote-<number>`. |
| `VerifyFailed` | The copy read back with another hash, or the frame differs from its catalog line. | Check the archive's storage and the network between the nodes. |
| `NameConflict` | Another file has the frame's name in the archive. | Move the other file away. The operator never replaces a file. |

A frame that failed stays in the outbox, and the operator does not
start a `Job` for that frame alone, because most failures need a
person to fix the archive first. `left` in `status.outboxes` is the
number of frames that the last `Job` did not move. The next `Job` starts after the next
exposure of the target, or when you ask for a retry after the fix:

```sh
kubectl annotate target m42 -n observatory astrophotography.liken.sh/retry=1
```

When no `Job` of the target runs, the operator sets `left` to 0, removes
the annotation, and starts the next `Job`. When an outbox entry had
frames in `left`, it also posts the `Normal` `Event` `PromotionRetry`
on the target. An annotation that arrives while a
`Job` runs takes effect when that `Job` ends. The annotation requests
one retry, so a frame that fails again waits for the next exposure or the next
annotation. A restart of the operator does not retry the frames,
because the count of frames left is stored in the target's status. With `promotion: AfterReservation`,
no `Job` starts while the reservation that writes to the outbox is
activating, ready, or deactivating.

The `Normal` `Event` `PromotionReportLost` on the target means that the
pod of a `Job` that succeeded was deleted before the operator read its
report. The operator deletes the `Job` and starts it again. The new
`Job` finds the frames in the catalog, moves nothing, and reports the
counts again.

## A Solver is not Ready

`kubectl get solver -n observatory` shows the reason.
[Set up a solver](https://liken.sh/astrophotography/docs/guides/set-up-a-solver/#when-the-solver-is-not-ready)
gives the fix for each reason.

## A target does not delete

A target that you deleted stays, with `Imaging` `False` and the
reason `Deleting`. The finalizer `astrophotography.liken.sh/frames`
blocks the delete while frames of the target are pending in an outbox
claim, so promotion can still move them to the archive. The delete
completes when `status.outboxes` shows no `pending` frame:

```sh
kubectl get target m42 -n observatory -o jsonpath='{.status.outboxes}'
```

When the frames do not move, the reason is in `ArchiveAvailable`, and
[A frame does not reach the archive](#a-frame-does-not-reach-the-archive)
gives the fix. With `promotion: AfterReservation`, the frames move only
after the reservation that writes to the outbox ends. An outbox claim
that no longer exists does not block the delete, because its frames
were deleted with it.

To delete the target now and leave its frames in the outbox, remove
the finalizer. Nothing moves those frames after that. The patch below
removes the first entry of the list, so check the finalizer's position
first:

```sh
kubectl -n observatory get target m42 -o jsonpath='{.metadata.finalizers}'
kubectl -n observatory patch target m42 --type=json \
  -p='[{"op":"remove","path":"/metadata/finalizers/0"}]'
```

While the operator is not running, the delete waits until the operator
runs again or you remove the finalizer.

## An outbox claim does not delete

The operator puts the finalizer `astrophotography.liken.sh/frames` on
each outbox claim that holds frames of a target, so a delete of the
claim waits until those frames are in the archive. Kubernetes starts
no new pod on a claim that is being deleted, so no promotion `Job` can
move the frames after the delete starts. To keep the frames, let
promotion move them before you delete the claim: check that
`status.outboxes` of each target shows no `pending` frame on it. To
delete the claim and its frames, remove the finalizer. The patch below
removes the first entry of the list, so check the finalizer's position
first:

```sh
kubectl -n observatory get pvc frames -o jsonpath='{.metadata.finalizers}'
kubectl -n observatory patch pvc frames --type=json \
  -p='[{"op":"remove","path":"/metadata/finalizers/0"}]'
```

While the operator is not running, the delete waits until the operator
runs again or you remove the finalizer.
