# 01, Synthesizers

Proposed and built on 2026-12-25.

[Root plan 105](../../../plans/105-midi-instruments.md) has the reasons for the kind.

`kubectl get synthesizers` will show which instrument is on a MIDI cable,
which patch it plays, and in a multitimbral mode, which patch each MIDI
channel plays. A screen or a recording can then say "Warm Piano" where it
now has "channel 1". The first driver is `roland`, for the JV-2080.

## The kind

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: Synthesizer
metadata:
  name: jv-2080
spec:
  midiIn:
    selector: device.attributes["midi.liken.sh"].vendor == "1397"
  midiOut:
    selector: device.attributes["midi.liken.sh"].vendor == "1397"
  roland: {}
status:
  node: machine-1
  ports: { in: <MidiPort>, out: <MidiPort> }
  manufacturer: Roland
  model: JV-2080
  mode: Performance
  selection: { group: USER, number: 1, name: Harbor Set }
  parts:
    - number: 1
      channel: 1
      patch: { group: PR-A, number: 3, name: Warm Piano }
      level: 100
      pan: -15
      output: Mix
    - number: 10
      channel: 10
      rhythmSet: { group: USER, number: 1, name: Room Kit }
      level: 110
      pan: 0
      output: Mix
```

`midiIn` and `midiOut` are the instrument's jacks, as its rear panel names
them, with the selectors of a `MidiConnection`. A DIN jack has no
identity, so nothing can discover the instrument. The operator never sends
a request to a port that no `Synthesizer` names. The kind is
cluster-scoped, and one driver block says how to talk to the instrument.
`roland.deviceID` is optional, because the Identity reply has it.

- **`parts`** has only the parts that receive, and only in a mode that has
  parts. In Patch mode, `selection` has the patch and its `channel`, and
  `parts` is absent. The Performance's parts could still be read, but they
  don't sound. In GM mode the JV-2080 answers no data request, so both are
  absent.
- **A part's name** is read from the part itself. So it's right for a user
  patch, for an expansion board, and for a patch that was edited and not
  saved.
- **`roland`** in the status has the settings that explain a surprise: the
  effects, chorus, and reverb switches, the control channel that changes
  the Performance, the clock source, and the tempo.

The parameters of a sound aren't in the status. There are thousands, and a
sweep of one is a performance. A backup will hold them.

| Condition | What it says |
|---|---|
| `PortsFound` | The selectors match one `Destination` and one `Source` on one machine, with the reasons of a `MidiConnection` |
| `Reachable` | The instrument answers. `NoAnswer`, `DataRefused` (it answers Identity and no data, as in GM mode), `UnsupportedModel`, or `NoReturnPort` when there's no `midiOut` |

## Who does what

The matcher finds the ports and the machine, as it does for a connection.
The pod on that machine owns the router, so it talks to the instrument and
writes what it reports, under a field manager of its own. It uses a private port on
the pod's router client, so a `Synthesizer` takes no virtual cable.
When the assignment changes the matcher clears stale readings in the
same patch. The old node may be down. Both writers check the version
and leave commands to clients.

## Learning of a change

The pod subscribes to the instrument's port before its first read. With
Tx Edit Data on, the JV-2080 announces a new selection and each edit. An
announcement that touches the status starts a read of what it lacks, such
as the name. A sweep of any other parameter writes nothing. A part's level
is written once it has rested for a second, and at least every 10 seconds
while it moves.

Three things have no announcement: the instrument is switched off, Tx Edit
Data is off, and maybe a program change from the keyboard. For these the
pod sends one request of 15 bytes after 60 seconds with nothing heard. It
is the only timer that reads, and it takes 5 ms of the cable.

One request is on the cable at a time, with 20 ms after each reply. On
2026-12-25 we measured about 35 ms for each, and one request returned all
16 parts. The kernel writes 15 bytes in one piece, so a note can't split a
request, and no player has to stop.

## Selecting a sound

```yaml
status:
  commands:
    select: { id: <uuid>, at: <time>, performance: { group: USER, number: 1 } }
```

A command works as it does on a `Receiver`: it expires after 5 seconds, a
restart never repeats it, and `status.results` has the outcome after the
instrument has confirmed it. `patch` in place of `performance` selects a
patch, and with `part` it changes one part. A selection is a choice of the
moment, so it isn't in `spec`, where it would fight the front panel.

It discards an edit that wasn't saved, as the front panel does. The
instrument can't say that it has one, and the manual says so first.

## A cable that is as new

A program can switch its end of a virtual cable to frames with the time of
each message. On 2026-12-25 the switch was still on after that program
ended, and the next program on the cable read frames in place of MIDI. So
the operator will set a cable back to plain bytes when it hands it out.

## What we set aside

- **Finding the instrument by asking every port.** It would send bytes to
  equipment that nobody mentioned.
- **The mode, the level of a part, or a panic as commands.** A selection
  implies the mode, and a pod with a claim can send the rest in time with
  the music.
- **Which jack each part leaves through.** It takes hundreds of reads for
  a drum kit. `output` has the part's setting.
- **Backup and restore.** They are the next plan. A backup needs no hold
  on the cable, because its requests are as short as these. A restore
  does.

## What we proved

A fake JV-2080 answers with the unit's own replies, changed to invented
names. It covers all three modes, an instrument that's off, an answer that
never comes, a sweep, and a selection that expires. The captured replies showed the block sizes,
a read of a name alone, and all sixteen parts in one request. Identity
alone cannot tell GM from another refusal to send data. We report GM
only if the instrument says so.

Linux keeps framing on the [raw MIDI substream](https://github.com/torvalds/linux/blob/master/sound/core/rawmidi.c)
across closes. An open takes a free input. Each
[virtual cable](https://github.com/torvalds/linux/blob/master/sound/core/seq/seq_virmidi.c)
has sixteen. Before connecting a new cable we open all sixteen together,
set input mode zero on each and close them. We leave an existing claim
alone. The node pod claims the virtual MIDI cards along with the router
so it can do this without access to physical raw ports. Adding a card
later takes a new pod.

On 2026-12-25 the driver ran alone in a pod, against a real JV-2080. It read
a patch in 3 requests and 142 ms, and a Performance with its 16 parts in 5
requests and 801 ms. It selected a Performance and then the first patch
again, and confirmed both. The unit's edit buffer was the same before and
after.

No real machine has yet run this operator against the JV-2080. Check
the subscription and pacing while playing, turn the dial, switch off
the instrument, try GM and confirm selections of a patch, Performance
and part. On a cluster, check the new allocation and roll the pod.
Leave a cable in timestamp mode, end the claim, then verify that the
next claim reads plain MIDI bytes.
