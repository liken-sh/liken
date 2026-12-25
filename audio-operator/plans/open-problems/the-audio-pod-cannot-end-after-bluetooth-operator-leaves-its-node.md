# The audio pod cannot end after `bluetooth-operator` leaves its node

Open bug, recorded on 2026-12-25. Two drills on a real machine
reproduced it on that day.

The claim of the `audio-operator` pod allocates the media bus that
`bluetooth-operator` publishes. When a pod ends, the kubelet asks the
driver of each device in its claim to unprepare the claim. If
`bluetooth-operator` no longer runs on the node, its driver isn't
registered there. The kubelet then retries for as long as the driver is
away, and the pod stays `Terminating`.

The machine's sound cards play nothing in that time, because the
`DaemonSet` makes no second pod on a node whose first pod still exists.

The driver leaves a node for good when the node's label becomes
`liken.sh/bluetooth: absent`. Two cases lead there:

- **A reboot removes `btusb` from the machine's modules.**
  `bluetooth-operator` doesn't start again. The audio pod of the earlier
  boot can neither start nor end.
- **A radio is unplugged, or a person keeps `bluetooth-operator` off the
  node.** The audio pod keeps running, and gets stuck when it is next
  replaced, such as by an upgrade.

## The reproduction

On a machine with a sound card and a radio, where the audio pod's claim
has the media bus:

1. Set `bluetooth.liken.sh/bluetooth: none` in the `Machine`'s
   `spec.nodeLabels`. The Bluetooth pod goes, and the audio pod keeps
   running.
2. Delete the audio pod. After 60 seconds it was still `Terminating`,
   and the kubelet logged this every few seconds:

        Error syncing pod, skipping: unprepare dynamic resources: DRA driver bluetooth.liken.sh is not registered

In the first drill, one reboot removed the sound and Bluetooth modules
together, and the pod was still `Terminating` seven minutes later. It
ended within ten seconds of `btusb` loading again.

When the audio pod's claim didn't have the media bus, the pod ended
normally.

## What to do until it is fixed

End the audio pod while `bluetooth-operator` still runs. The [install
guide](../../docs/content/docs/guides/install.md) has the steps. Deleting
the stuck pod with `--force --grace-period=0` also works, and the next
pod started within 25 seconds.

## What a fix has to decide

Should we wait for Kubernetes 1.38, or fix it on 1.37?

- **Tell the kubelet to skip the unprepare call.** [KEP
  5945](https://www.kubernetes.dev/resources/keps/5945/) adds
  `skipNodeOperations` to a `ResourceSlice`, and with
  `NodeUnprepareResources` in it the kubelet still prepares the claim but
  never waits for the driver at the end. The KEP has it as alpha in 1.37
  and on by default in 1.38. The field covers a whole slice, and the
  controllers need their unprepare call, so the media bus needs a slice
  of its own. The allocator copies the field into the claim, so an audio
  pod from before the change must be replaced once. This is the smallest
  fix. Nobody has tried it here.
- **Give the media bus to a pod of its own.** A stuck pod would then
  silence no sound card. PipeWire runs once per machine and reads
  bluetoothd's bus itself, so this divides the pod that the design keeps
  whole.
- **Replace the audio pod before the driver leaves.** `liken` would hold
  `liken.sh/bluetooth` at `present` while an allocated claim on the node
  has a device of `bluetooth.liken.sh`. After a reboot without `btusb`,
  the Bluetooth pod's own claim has no device, so its driver can't
  start, and this doesn't help.
- **Run the driver without a radio.** The part of `bluetooth-operator`
  that serves the kubelet would run on each node that has a claim on its
  devices. It needs a pod that claims no radio.
