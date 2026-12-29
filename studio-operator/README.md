# studio-operator

`studio-operator` lets you write down what is plugged into each
channel of your audio interfaces, once, in your cluster. An
18-channel mixer is one `Source` of
[`audio-operator`](../audio-operator/), and nothing about it says that
the kick drum is on channel 1. With a `Studio`, a program can ask for
`kick` or `drums`, and a person who moves a cable corrects one object.

The operator finds the audio interface behind each entry of a
`Studio`, and reports which machine it is on. If the interface is a
Behringer X18 or XR18, the operator also reads the names and the
settings of the inputs and the USB routing from the mixer over your
network. It mutes an input of the mixer when somebody asks for it. It
changes no other setting of a mixer, and it records nothing.

It depends on `audio-operator`, which publishes each audio interface as
a device that a pod can
[claim](https://liken.sh/docs/concepts/claiming-hardware/). It works
with any recorder. A Go program can import the package
[`studio/`](studio/) for the types, and for the function that turns
names into channels, and the package [`behringer/`](behringer/) for the
levels of a mixer's inputs.

If you play a synthesizer over MIDI, a `Studio` can join its notes to its
sound. That needs [`midi-operator`](../midi-operator/).

## The kinds

- A `Studio` is the wiring of one studio, namespaced. It lists the
  audio interfaces, names the channels that have something plugged in,
  and groups them. The condition `WiringValid` says whether the names
  resolve, and `Ready` says whether one pod can reach every interface.
  For a studio with MIDI instruments, `InstrumentsReady` says whether
  their ports are there. For a studio with `playback`, the USB channels
  that a computer plays on, `PlaybackReady` says whether each entry has
  its playback device. For a studio with backing tracks, which are songs
  that people play along to, `BackingTracksReady` says whether their
  channels are there.
- A `Mixer` is a mixing console, cluster-scoped. It selects the
  mixer's audio interface and gives its network address. The condition
  `Reachable` says whether the mixer answers.

## A studio

```yaml
apiVersion: studio.liken.sh/v1alpha1
kind: Studio
metadata:
  name: practice-room
  namespace: music
spec:
  sources:
    - mixer: rack
      channels:
        - { number: 1, name: kick }
        - { number: 2, name: snare }
        - { number: 11, name: vocal }
  groups:
    - { name: drums, members: [kick, snare] }
```

The manual is at [liken.sh/studio](https://liken.sh/studio/), and
[`plans/00-design.md`](plans/00-design.md) is the design.

MIT. See [LICENSE](LICENSE).
