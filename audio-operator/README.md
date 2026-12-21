# audio-operator

`audio-operator` lets a pod use a speaker or a microphone. The pod's
manifest claims a sound output or input the same way it claims any
other device. Use `kubectl` to set the volume or mute an output or
input, even when it's idle.

The operator runs the PipeWire sound server on each machine. It
publishes each of the machine's outputs and inputs as a device that a
pod can claim, and it applies the settings that you set on each
`Sink` and `Source`. A pod with a claim gets the PipeWire socket and
the name of the PipeWire node to use for playback or recording.
Applications play the audio, and their claims select the outputs.
Pair Bluetooth devices through `bluetooth-operator`. If RBAC grants
you access to the capture API, you can record what a `Sink` plays
or what a `Source` receives.

`audio-operator` is one of `liken`'s
[extension operators for claiming hardware](https://liken.sh/docs/concepts/claiming-hardware/).
It claims the sound card that `liken` publishes, through the same
public interfaces that any driver uses, and a cluster can run without
it. A claim that names a monitor can get the monitor's screen from
`display-operator` and its speakers from this operator. When
`bluetooth-operator` runs on the same machine, each speaker paired
through it shows up here as another output. `media-operator` builds
its `Player`s from these devices, and it sends volume changes from a
remote to the `Sink`. Any client with permission to patch
`sinks/status` can set the current volume through
`status.commands.volume` without changing the default.

## The kinds

- A `Sink` is one playback endpoint, such as a monitor's HDMI
  output. Its `spec` sets the volume, mute state, card controls,
  channel layout, and how many claims can share the endpoint. Its
  `status` reports what the card declares and what the operator last
  read from it.
- A `Source` is one capture endpoint, such as the capture side of a
  USB card, with the same kind of `spec` and `status` for recording.

The operator creates a `Sink` or a `Source` for each endpoint that it
publishes. You edit the `spec`, for example to set the level of one
monitor's speakers:

```yaml
apiVersion: audio.liken.sh/v1alpha1
kind: Sink
metadata:
  name: node-1-pci-0000-00-1f-3-hdmi-0
spec:
  volume:
    level: 60
  mute: false
```

The manual is at [liken.sh/audio](https://liken.sh/audio/). It has the
install guide, the guides, and a reference for each kind.
The design documents and the open problems are in [`plans/`](plans/).

MIT. See [LICENSE](LICENSE).
