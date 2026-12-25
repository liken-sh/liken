# 106, A machine's labels say which hardware it has

Proposed and built on 2026-12-25. On that day a real machine lost its
sound and Bluetooth modules in one reboot. Both labels became `absent` 40
seconds after the API server returned, and no device pod stayed
`Pending`. When the modules were added back, the labels became `present`
within 4 seconds, and the pods were ready within 17, without a reboot.
The drill found one bug: [the audio pod can't end after
`bluetooth-operator` leaves its
node](../../audio-operator/plans/open-problems/the-audio-pod-cannot-end-after-bluetooth-operator-leaves-its-node.md).
Unplugging a USB device while the machine runs was not drilled.
[Plan 107](../107-drop-the-hand-written-hardware-labels.md) has the
second release, which drops the hand-written labels.

A device operator will run only on machines that have its hardware.
Today its `DaemonSet` makes a pod for every machine. On a machine with
no such hardware the pod's claim matches nothing, and the pod stays
`Pending` until someone labels that machine `none` by hand. Kubernetes
can't avoid this itself: in 1.37 and 1.38 the `DaemonSet` controller
reads a node's name, labels, and taints, and never its devices.

[Plan 105, MIDI instruments](../105-midi-instruments.md), waits for this
plan, because few machines have instruments.

## The labels

`liken` will label every `Node` with `present` or `absent` for each of
these. A label will be `present` only when the claim of the pods that
use it can match, so the conditions are the claims' own.

| Label | `present` when the machine publishes | Pods |
| --- | --- | --- |
| `liken.sh/sound` | any device with `supportsSound` | `audio-operator`, `audio-capture` |
| `liken.sh/bluetooth` | a device whose driver is `btusb` | `bluetooth-operator` |
| `liken.sh/cec` | a device whose subsystem is `cec` | `equipment-operator-cec` |
| `liken.sh/gpu` | a `renderNode` | `media-capabilities` |
| `liken.sh/display` | a `displayNode`, a `renderNode`, and the `i2c-dev` wire of a display on the same GPU | `display-operator`, `display-capture` |

Plan 105 will add `liken.sh/midi`. A `Machine` can't declare a label
that starts with `liken.sh/`, so nobody can contradict what `liken`
found.

- **`liken` will read the devices that every driver publishes** for the
  machine, not only its own. `bluetooth-operator` publishes the device
  that lets `audio-operator` play to speakers, so a machine with
  Bluetooth and no sound card has sound.
- **Each `DaemonSet` will skip a machine labeled `absent`**, with
  `NotIn`. A machine without the label gets a pod, as it does today. So
  a cluster without `liken`, or with an older release, works as before.
- **The labels will follow the hardware while the machine runs.** The
  `DaemonSet` controller watches nodes, so it adds or deletes the pod
  when a label changes.
- **`present` will apply at once, and `absent` after about 30
  seconds**, so a device that resets or moves to another port doesn't
  flip the label. A device that is unplugged while a pod holds it counts
  as gone.
- **If `liken` can't read the devices, it will leave the labels
  alone.** After a boot it will wait for the declared modules to load
  before it writes `absent`.

## The hand-written labels go away

`audio.liken.sh/sound-card: none` and the others like it will have no
use. To keep an operator off a machine, leave its driver out of
`spec.modules`. On a cluster without `liken`, set
`liken.sh/sound: absent` by hand.

This takes two releases. In the first, each `DaemonSet` honors both
labels. The second drops the old ones, after the release of `liken` that
writes the new labels. Dropping them sooner would bring the `Pending`
pods back.

## What else changes

`audio-operator` published no Bluetooth speaker on a machine that has no
sound card, because it took the missing card for a failed read. This
plan fixes that, because `liken.sh/sound` sends the pod to such a
machine.

## What we set aside

- **A label made from each `DeviceClass`.** `liken` would evaluate the
  operators' own expressions, so the labels could never disagree with
  the claims. That is a lot of machinery for five labels.
- **Labels from the module list.** A loaded driver doesn't mean that its
  hardware is there.
- **`absent` only after a reboot.** An unplugged device would leave a
  `Pending` pod until then.
- **A second label to refuse an operator.** A machine that needs a
  driver but not its operator, such as one whose GPU only transcodes,
  takes a patch to the `DaemonSet`'s node affinity.

A pod can still be `Pending` when another claim holds the device. That
is a conflict to see and fix.

## How we'll prove it

1. A test evaluates each operator's real `DeviceClass` expressions
   against sample machines, and fails when a label disagrees with its
   claim.
2. Unit tests cover hardware that appears, is unplugged, comes back
   within the delay, and can't be read.
3. On real machines, remove the sound and Bluetooth modules from one,
   and see the audio and Bluetooth pods go after its reboot. Add them
   back and see the pods return. Unplug and replug a USB device while
   the machine runs. No device pod may stay `Pending`.
