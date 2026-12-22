---
name: declare-a-player
description: "Declare a Player for the screen and speakers a machine is connected to, take it from created to a Screen condition of Present, and prove it plays. Use when a machine is connected to a television or a monitor and should play media on it, when a Player's idle pod stays Pending, or when a film's Dolby or DTS track should reach an A/V receiver encoded."
---

This skill is the guide at https://liken.sh/media/docs/guides/declare-a-player/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Declare a Player

A `Player` describes one unit of equipment: a screen, the outputs that
play its sound, the GPU that draws the picture, and the controllers
that drive it. In this guide you declare a `Player` for a machine that
is connected to a television or a monitor, read its status until the
screen is present, and start a `Play` to check it. At the end, the
screen shows the idle screen and a remote controls the `Player`.

You need:

* The operator and its bus, from the [install](https://liken.sh/media/docs/guides/install/).
* The [`display-operator`](https://liken.sh/display/) and the
  [`audio-operator`](https://liken.sh/audio/) installed, with a
  `DeviceClass` for a screen, a render node, and an audio output. Each
  operator's install guide has the YAML for its class. The class names
  in this guide are examples.
* A `Remote` for each controller of the `Player`, from
  [Map a new controller](https://liken.sh/media/docs/guides/mapping-a-controller/). A
  `Player` can have no controllers, and you can add them later.
* `kubectl` access to the namespace.

## 1. Confirm the machine publishes the hardware

Every pod of a `Player` must run on the machine that has all of the
`Player`'s devices, so first check what that machine publishes.
`display-operator` publishes a device for each connector, and
`audio-operator` publishes one for each output:

    kubectl get resourceslice <node>-display.liken.sh -o yaml
    kubectl get displays
    kubectl get sinks

The monitor must appear as a `Display`, and the outputs as `Sinks`,
on that node. A connector with no monitor is published with a
`disconnected` taint, and a claim on it stays `Pending`.

A monitor that shows another input can send no hotplug event, and
`display-operator` does not poll for one. If the `Display` for a
connected monitor is missing, switch the monitor to this machine's
input, and the `Display` appears within seconds.

## 2. Write the Player

Create the `Player` in the namespace of its `Remotes`. Give each
device's class, and when the machine has more than one device of a
class, add a selector to choose one:

    kubectl apply -f - <<EOF
    apiVersion: media.liken.sh/v1alpha1
    kind: Player
    metadata:
      name: den
      namespace: media
    spec:
      zone: den
      displayName: Den Television
      display:
        class: display-output
        displayName: Television
        selector: |
          has(device.attributes["display.liken.sh"].model) &&
          device.attributes["display.liken.sh"].model == "LG TV"
      render:
        class: gpu-render
      sinks:
        - class: audio-output
          displayName: Television Speakers
          selector: |
            has(device.attributes["audio.liken.sh"].sink) &&
            device.attributes["audio.liken.sh"].connectionType == "hdmi"
      remotes:
        - name: den-remote
          displayName: Den Remote
    EOF

The selectors are CEL expressions over the attributes that each
hardware operator publishes, as in a hand-written `ResourceClaim`.
Guard an attribute that comes from the monitor with `has()`, because
an empty connector has no such attribute, and a selector that reads a
missing attribute fails the whole allocation. The claim guides of
[`display-operator`](https://liken.sh/display/docs/guides/claim/) and
[`audio-operator`](https://liken.sh/audio/docs/guides/claim/) list the
attributes, and selectors that still match after you change the
cabling.

A `Player` with a `display` needs a `render`, because `mpv` decodes
and draws through the GPU, and without one it plays nothing. For a
`Player` that plays sound only, omit both `display` and `render`.
[Players](https://liken.sh/media/docs/reference/players/) describes every field.

## 3. Read the status

The operator creates a claim for the screen, named
`<player>-idle-devices` and owned by the `Player`, and a pod named
`<player>-idle` that draws the idle screen:

    kubectl get player den
    NAME   ZONE   ACTIVITY   PLAY   IDLE                          SCREEN    AGE
    den    den    Idle              media.liken.sh/idle-screen    Present   40s

`SCREEN` shows the reason of the `Screen` condition. `Present` means
that the screen's `Display` reports a panel on its connector. The
condition does not exist until the claim has been allocated once, so
the column is empty right after you apply the `Player`. To see which
screen and outputs the claims were allocated, read the status:

    kubectl get player den -o jsonpath='{.status.screen}{"\n"}{.status.sinks}{"\n"}'

`status.sinks` is empty until the first `Play`, because the operator
reads the outputs from the allocated claim of a playback pod.

## 4. When the idle pod stays Pending

A `Pending` idle pod means that the claim for the screen was not
allocated. The reason of the `Screen` condition shows why:

* `PanelAway`: the `Display` reports no panel on the connector,
  because the monitor shows another input or its cable is
  disconnected. Switch the input or connect the cable, and the
  scheduler starts the pod. `display-operator` reports a panel as
  gone only after the connector has read no panel for 5 seconds, so
  an A/V receiver in standby that drops hot plug detect for a moment
  does not change the condition.
* `NoDisplay` or `NotReported`: no `Display` exists for the monitor
  that the claim was allocated to. Go back to step 1 and check that
  the machine publishes the screen.
* An empty column: the claim has not been allocated. Read the claim's
  events to find a selector that matched no device, or matched
  devices on two machines:

        kubectl describe resourceclaim den-idle-devices

A selector that reads an attribute without `has()` fails on every
device that lacks the attribute. When every candidate device lacks it,
the claim matches no device.

When a pod's events say `Insufficient memory` or `Insufficient cpu`,
the machine that has the screen lacks free memory or cpu for the
pod's requests, and the pod cannot run on another machine. The idle
pod keeps running during a film, so with the default values the
machine needs room for both pods at once: 688Mi of memory and 105m of
cpu, of which the idle pod requests 96Mi and 5m. Free memory on the
machine, lower the requests as the
[install guide](https://liken.sh/media/docs/guides/install/#container-resources) shows, or
connect the screen to a machine with more memory.

    kubectl describe pod den-idle

When the kubelet evicts the idle pod, for example because the machine
ran short of memory, the pod is `Failed` with the reason `Evicted`. The
operator deletes the pod, creates it again, and posts a `PodRecreated`
Warning `Event` on the `Player` with the kubelet's reason and message.
The claim binds the screen of that machine, so the new pod stays
`Pending` until the scheduler can place it on that machine. When the
kubelet rejects each new pod at once, for example with the reason
`OutOfcpu`, the operator waits before each next pod, 10 seconds at
first and twice as long each time, to a limit of 5 minutes. The
rejected pod stays during the wait, so `kubectl describe pod den-idle`
shows its reason. An edit to the `Player` or to the container
resources that changes the idle pod replaces the rejected pod at once.

    kubectl describe player den

When the `idle` container restarts, `kubectl describe pod den-idle`
shows the exit code under `Last State`:

- **Exit code 7.** The compositor gave the idle screen no window for 15
  seconds.
- **Exit code 8.** The idle screen couldn't draw for 15 seconds, or its
  GPU device was lost. A display keeps the last picture of a program that
  stops drawing, so the idle screen exits, and the kubelet starts it
  again. The idle screen waits for a compositor that is too busy to take a
  frame. On a machine where `wgpu` draws with OpenGL, the idle screen
  can't tell a hidden window from a driver that hangs, so only a lost
  device or a signal ends it with this code, and its log says so once. A
  signal that stops the program, such as `SIGSTOP`, ends the container
  with this code too.

## 5. Prove it plays

Create a `Play` for the `Player`, with one file that the machine can
read:

    kubectl apply -f - <<EOF
    apiVersion: media.liken.sh/v1alpha1
    kind: Play
    metadata:
      name: den-check
      namespace: media
    spec:
      players: [den]
      items:
        - uri: nfs://nas/media/movies/Example (2019)/Example.mkv
    EOF

The `ACTIVITY` of the `Player` changes to `Starting`, and then to
`Playing`. The film appears on the screen, and its sound plays on the
outputs that you selected. Press a button on the remote to check that
it controls the `Player`. To stop the film, delete the `Play`, and the
idle screen returns:

    kubectl delete play den-check

When a `Play` stays `Starting`, the scheduler could not place its pod,
and the pod's events name the device that was not allocated. A `uri`
with a scheme that the operator does not support fails the `Play`
before the operator creates a pod.
[Plays](https://liken.sh/media/docs/reference/plays/) describes the forms of an item.

## Choose what the screen does when idle

By default `media-operator` draws the idle screen. The fields of
`spec.idle` change that, and each field you set on a `Player`
overrides the same field of the default `MediaPreferences`:

* `controller` gives the screen to another operator, such as the
  browser of `library-operator`.
  [Hand the idle screen to another controller](https://liken.sh/media/docs/guides/handing-the-idle-screen-to-another-controller/)
  describes both sides.
* `fadeAfterSeconds` fades the idle screen to black after that many
  seconds with no activity. Zero turns the fade off.
* `offAfterSeconds` turns the panel off after that many seconds with
  no activity. The idle client treats a value below `fadeAfterSeconds`
  as `fadeAfterSeconds`, and the panel turns off only when a `Display`
  exists for the screen. Zero keeps the panel on. Set it to zero for a
  monitor that other machines also use, because the panel cannot tell
  which machine's input it is showing.

To set a default for every `Player` in the cluster, use
[`MediaPreferences`](https://liken.sh/media/docs/reference/mediapreferences/). Set a field
on a `Player` only when that `Player` needs a different value.

## Choose the volume control

By default, volume presses go to the player's allocated sinks.
You can omit `spec.control` or set `spec.control: {mode: Local}`.
A player with local control sends no input or power requests to
a receiver or TV.

Each press or repeat changes the level by five percentage points.
For a smaller change, set `volumeStep: 2` alongside `class` on the
entry in `spec.sinks`. You can choose a different step for each
output. The player stops at the
[`Sink`](https://liken.sh/audio/docs/reference/sinks/)'s
`spec.volume.max`. If you change a step while holding a volume
key, release the key and press it again.

For an external provider, declare a
[`PlayerControl`](https://liken.sh/media/docs/reference/playercontrols/) in the player's
namespace. Set `spec.control: {mode: External, name: studio}`, using
the name of your control in place of `studio`. To let
`theater-operator` control the room, follow
[Declare a theater](https://liken.sh/theater/docs/guides/declare-a-theater/)
before changing the player.

    kubectl -n media get player studio -o yaml
    kubectl -n media get playercontrol studio -o yaml

On the player, check that `status.control` matches your choice and
its `observedGeneration` equals `metadata.generation`. For external
control, check that `status.provider.session` on the control matches
`status.player.session`. If the sessions differ, check the provider's
leader election lease and the media operator's permission to watch it.

A live provider can omit `volume` or report `reachable: false` to
use the sinks for decoded audio. Without a current provider report,
or with an invalid volume scale, volume changes stop. The
[volume topic](https://liken.sh/media/docs/reference/players/#volume) shows the last level
with `available: false` until control returns.

## Send Dolby and DTS to the receiver

With `passthrough: On`, `mpv` sends a film's Dolby and DTS tracks to
an A/V receiver encoded, and the receiver decodes them. Only then do
the receiver's height speakers play Dolby Atmos and DTS:X, because
`mpv` decodes a track to its channel bed and drops the height
objects. `mpv` still decodes a track in a format that the receiver
does not accept.

You need:

* [External control](#choose-the-volume-control) with a live provider
  reporting reachable volume control and a valid scale. A player
  with local control always decodes.
* Exactly one entry in `spec.sinks`, because `mpv` sends one stream
  to one sink.
* A `Sink` that lists the formats that the receiver accepts.
  `audio-operator` writes the list from the receiver's own report, and
  an empty list means that the sink accepts none:

        kubectl get sink <name> -o jsonpath='{.status.passthrough}{"\n"}'
        ["AC3","EAC3","DTS","DTS-HD","TrueHD"]

Set the field on the `Player`:

    kubectl patch player den -n media --type merge -p '{"spec":{"passthrough":"On"}}'

If Flux applies the `Player`, set the field in Git instead. Flux
removes this patch the next time it applies the `Player`.

Passthrough is off by default, because it changes how volume works.
PipeWire cannot scale an encoded track, so while one plays, the sink's
level and mute have no effect. The remote's volume keys change the
level through the provider. If external volume disappears during a
play started with passthrough, volume stays unavailable until it
returns. Restart the play with passthrough off to use the sinks.

The operator reads the sink's formats when it creates the playback
pod, from the sink in the `Player`'s `status.sinks`. So `mpv` decodes
the tracks even with passthrough on in these cases:

* The first `Play` that is allocated the `Player`'s sink. The
  operator creates the pod before the scheduler allocates its sink,
  so `status.sinks` has no sink yet. Each later `Play` reads it.
* A `Play` that starts while the receiver is waking up. A receiver in
  standby can report fewer formats or none, and the sink lists only
  those until the receiver is on. Stop the `Play` and start it again
  when the receiver is on.

For each `Play` that starts on a `Player` with `passthrough: On`, the
operator logs a line with the codecs that `mpv` passes through and the
sink, or the reason that `mpv` decodes the tracks:

    kubectl logs -n liken-system deploy/media-operator | grep passthrough

To check that the receiver gets the encoded stream, read its front
panel or its sound mode during the film. It shows the format, such as
Dolby Atmos or DTS:X. A receiver that shows multichannel PCM is
receiving a decoded track.
