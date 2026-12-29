---
name: connect-a-mixer
description: "Declare a Behringer X18 or XR18 as a Mixer, with a CEL selector for its USB audio interface and its network address, then read its input names, preamp gain, phantom power, mutes, USB routing, and tap points, and find out why it is not Reachable or not Ready. Use when a mixer is the audio interface of a studio, when a Mixer shows Unreachable, ModelUnsupported, or SettingsUnread, when a recording changes level with a fader, or when a microphone is silent because of a mute or missing phantom power."
---

This skill is the guide at https://liken.sh/studio/docs/guides/connect-a-mixer/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Connect a mixer

A `Mixer` joins the two connections of one mixer: the USB cable that
carries its audio to a machine, and the network connection that the
operator reads its settings over. When you finish this guide, the
status of your `Mixer` shows the name and the settings of each input, and
which signal is on each USB channel.

You need the operator [installed](https://liken.sh/studio/docs/guides/install/), a Behringer
X18 or XR18 that is plugged into a machine of your cluster over USB,
and a network connection from your cluster to the mixer. The operator
changes a setting only when somebody asks it to [mute an
input](https://liken.sh/studio/docs/guides/mute-an-input/), so nothing you do here changes the
mixer.

## 1. Find the USB interface

List the devices that `audio-operator` publishes:

```sh
kubectl get resourceslices -o yaml
```

Find the device that has a `source` attribute and the
`connectionType` `usb`. Its `vendor` and `product` attributes are the
USB IDs of your mixer. For an XR18, look for `1397`, which is
Behringer's vendor ID.

## 2. Give the mixer a fixed address

Give the mixer a reserved address in your DHCP server, or a host name
that follows it. If the address changes, the `Mixer` becomes
`Unreachable`.

## 3. Declare the `Mixer`

Put your own IDs and address into this manifest, and apply it:

```yaml
apiVersion: studio.liken.sh/v1alpha1
kind: Mixer
metadata:
  name: rack
spec:
  source:
    class: audio-source
    selector: |
      device.attributes["audio.liken.sh"].?source.hasValue() &&
      device.attributes["audio.liken.sh"].?vendor.orValue("") == "1397" &&
      device.attributes["audio.liken.sh"].?product.orValue("") == "00d4"
  behringer:
    address: mixer.example.com
```

`spec.source` works like a request in a `ResourceClaim`. The selector
describes the hardware, so it still matches after you move the mixer
to another machine. It must match exactly one device. The `?` and
`orValue` keep the expression from failing on a device that has no
such attribute. The scheduler fails a whole allocation on such a
failure, so the operator reports one as `SelectorError`.

If you have two mixers of one model, select each by an attribute that
differs between them, such as `serial`, or select the `Source` by its
name with `source`. A `Source`'s name starts with the name of its
machine, so that selector stops matching when you move the mixer.

## 4. Check the result

```sh
kubectl get mixers
```

`Reachable` says whether the mixer answers over the network now.
`Ready` says whether the operator found its audio and could read its
settings. The two are separate, because the audio keeps arriving over
USB when the network connection is down. A mixer that is off is
`Unreachable`, keeps the last values in its status, and stays `Ready`
for as long as its `Source` is ready. After you turn the mixer on, the
operator finds it within about a minute.

Read the settings of the inputs, and what is on each USB channel:

```sh
kubectl get mixer rack -o yaml
```

```yaml
status:
  model: XR18
  inputs:
    - number: 1
      name: Kick In
      muted: false
      preamp:
        number: 1
        gainDecibels: "32.5"
        phantomPower: true
  behringer:
    usb:
      - channel: 1
        signal: Ch01
        input: 1
        tap: PREEQ
```

`preamp` is the jack that the input takes its signal from, and its
`number` differs from the input's when someone patched it to another
jack. An input that takes a line input or nothing has no `preamp`.

An input that takes its sound from a USB channel, and not from its
jack, also has `fromUSB` with the number of that channel. `behringer.aux`
has the name and the mute of the aux input. A `Studio` uses `fromUSB` to
[check the channels that a computer plays
on](https://liken.sh/studio/docs/guides/describe-the-wiring/#name-the-channels-that-a-computer-plays-on).

A new name, a mute, or a new routing on the mixer appears here within
seconds. A gain appears when it has rested for a second, so that turning
it doesn't write the status many times.
If the network loses the message about a change, it appears within
about 10 minutes, when the operator reads every setting again.

## 5. Check the tap points before you record

`tap` is the point in the signal path where the mixer takes the signal
for USB. It changes what you record. With `POST`, the mixer takes the
signal after the fader, so if someone moves a fader while you record,
the level of the recording changes with it. The status then also has
`faderDecibels` for that input.

The other values are `AIN`, `IN`, `PREEQ`, `POSTEQ`, and `PRE`, and each
of them can end in `+M`. The operator takes `+M` to mean that a mute
silences the signal too. A `Studio` that uses a channel with `POST` or
`+M` has a warning in the message of its `Ready` condition. The values
come from a [community wiki](https://web.archive.org/web/2024/https://behringer.world/wiki/doku.php?id=x-air_osc),
which lists them and doesn't say what each one means. Behringer's own
protocol document doesn't mention them. To find out what a tap point
does to your recording, make a short one while you move the fader and
change the EQ.

Change the tap points and the routing in Behringer's own app. The
operator can't change them.

## When the mixer isn't reachable or ready

The message of each condition says what is wrong:

```sh
kubectl describe mixer rack
```

| Condition | Reason | What to do |
| --- | --- | --- |
| `Reachable` | `Unreachable` | Check that the mixer is on, that `spec.behringer.address` is its address, and that your cluster can reach UDP port 10024 on it. The message has the cause of the last failed attempt. The mixer sends its changes to [at most eight clients](https://web.archive.org/web/2024/https://cdn.mediavalet.com/aunsw/musictribe/hmivS7F05kKSJlWDYPGLpA/agTKkSIWS0y1bJl97YZEjg/Original/X%20AIR%20Remote%20Control%20Protocol.pdf) at a time. |
| `Reachable` and `Ready` | `AddressInUse` | An older `Mixer` has the same address, and the message names it. The operator opens one connection to a mixer. Delete one of the two, or correct its address. |
| `Reachable` | `Connecting` | The operator has just started or has a new address. Wait a few seconds. |
| `Reachable` | `NoDriver` | The spec has a driver block that this version of the operator doesn't know. Upgrade the operator. |
| `Ready` | `ModelUnsupported` | The driver reads the X18 and the XR18. The `Mixer` still finds the audio, and a `Studio` can use it without the mixer's names. |
| `Ready` | `SettingsUnread` | The mixer left a query unanswered, or sent a value that the operator can't parse. The message lists the settings, and the status leaves them out. The operator keeps asking for an unanswered one. |
| `Ready` | `ModelUnknown` | The mixer hasn't answered since you declared it. Look at `Reachable`. |

Every other reason of `Ready` is about the search for the `Source`,
and [Describe the wiring](https://liken.sh/studio/docs/guides/describe-the-wiring/#when-the-studio-isnt-ready)
explains them.

Next, [describe the wiring](https://liken.sh/studio/docs/guides/describe-the-wiring/) of your
studio. To silence a microphone from the cluster, [mute its
input](https://liken.sh/studio/docs/guides/mute-an-input/).
