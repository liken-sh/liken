# 06, The image of one broker

Proposed and built on 2026-12-05. No drill has run on a cluster.

On 2026-12-05, [plan 07](07-retained-messages-on-a-volume.md) moved
each managed broker to a `StatefulSet`, which replaces the pod on a
change of the image as the `Deployment` did, and renamed the reason
`DeploymentUnavailable` to `StatefulSetUnavailable`.

Each managed `Broker` runs the image in the operator's
`MOSQUITTO_IMAGE` setting, in both containers of its pod: `mosquitto`
and `reloader`. A cluster sets one image for every broker, and a
change of the setting replaces every broker's pod. A person who wants
to try a new Mosquitto release on one broker, or keep one broker on a
release while the others move, has no way to do it.

## The design

A managed `Broker` gets an optional field `spec.image`. When it is
set, both containers of the broker's pod run that image. When it is
not set, they run `MOSQUITTO_IMAGE`, as before. So `MOSQUITTO_IMAGE`
is the default for the fleet, and a cluster moves every broker that
has no `spec.image` by changing it. `spec.image` is the override for
one `Broker`. `Redis.spec.image` of `redis-operator` works the same
way, with its default in the operator's `DEFAULT_REDIS_IMAGE`.

An external `Broker` has no pod, so the CRD refuses `spec.image`
together with `spec.external`. The rule that already refuses `port`,
`plaintextPort`, `tls`, and `resources` on an external `Broker` gets
`image` too. The CRD also refuses an empty `spec.image`, because an
empty string would read as "use the default" while it looks like a
setting.

The image must have what the pod runs from it: `/usr/sbin/mosquitto`,
a shell at `/bin/sh`, and the BusyBox applets that the reloader's
script calls, `inotifyd` and `pidof` among them. The `-alpine` tags
of `eclipse-mosquitto` have all of them. The field's description and
the guide say so.

The image is in the pod template. So a change of `spec.image`, or of
`MOSQUITTO_IMAGE` for a `Broker` with no `spec.image`, changes the
template, and the `Deployment`'s `Recreate` rollout replaces the pod.
The operator writes the `Deployment` when the digest of the object it
would write differs from the digest in the stored object's applied
annotation, and the image is part of that object, so no new logic is
needed for the rollout. The clients lose their connections and the
broker's retained messages, as they do for any change to a setting.

## No condition for an image that lacks the reloader's programs

When the image has no `inotifyd`, the reloader exits with an error
within 5 seconds of its start, and the kubelet starts it again with a
growing wait. A container that is not running is not ready, so the
pod is not ready, the `Deployment` has no available replica, and the
`Broker`'s `Available` condition is `False` with the reason
`DeploymentUnavailable`. The troubleshoot guide already sends the
reader from that reason to the pod, where the reloader's restarts and
its log show the cause. A condition of its own would need the
operator to read the container statuses of each broker's pod, and to
tell a missing program apart from the other reasons that a container
exits. The operator does not watch the broker's pods today, and the
existing condition already reports that the broker is not available.
So the operator adds no condition. The troubleshoot guide names an
image without BusyBox as one cause of `DeploymentUnavailable`.

An image that has `inotifyd` and no `pidof` does not stop the
reloader. The reloader then finds no Mosquitto process after each
change, and logs `found no mosquitto process within 5 seconds`, so
Mosquitto keeps its certificate until the pod starts again. BusyBox
builds both programs into one binary, so this image is unlikely, and
no condition reports it either.

## Alternatives set aside

- **A separate image for each container.** The reloader runs a script
  for the shell of the Mosquitto image so that the pod template does
  not change with the operator's release (plan 04 and the
  `mqtt-operator` `AGENTS.md`). Two fields would let the two images
  differ in their BusyBox, and nobody needs that.
- **A digest or tag field in place of a whole reference.** A person
  who runs a mirror or a build of their own needs the registry and the
  repository too.

## Proof

Tests against the fake API server show that a `Broker` with
`spec.image` gets a pod template with that image in both containers,
that a `Broker` with none gets `MOSQUITTO_IMAGE`, that a change of
either one changes the stored template, and that a change of
`MOSQUITTO_IMAGE` leaves the template of a `Broker` with `spec.image`
as it was. Tests of the CRD's schema show that it refuses `spec.image`
on an external `Broker` and an empty `spec.image`.
