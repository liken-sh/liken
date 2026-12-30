---
name: connect-a-synthesizer
description: "Connect a Roland JV-2080 to midi-operator and read its current sound and parts. Use when you want to see which patch a channel plays, troubleshoot PortsFound or Reachable, or select a patch or Performance with kubectl."
---

This skill is the guide at https://liken.sh/midi/docs/guides/connect-a-synthesizer/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Connect a synthesizer

**Save your edits before selecting a sound.** A selection can discard
unsaved edits and cut off held notes. The JV-2080 can't tell you which
edits you would lose. Declaring a
[`Synthesizer`](https://liken.sh/midi/docs/reference/synthesizers/) only asks the instrument
what it's playing. You can still turn the dial.

## Plug in the JV-2080

[Install the operator](https://liken.sh/midi/docs/guides/install/) and plug the MIDI
interface into the machine. Connect the interface's OUT to the
JV-2080's **MIDI IN**. For replies, connect the JV-2080's **MIDI OUT**
to the interface's IN. THRU only repeats what came in.

On the JV-2080 check the system MIDI settings.

* Turn **Rx Sys.Excl** on so the instrument accepts System Exclusive
  (SysEx) requests.
* Turn **Tx Edit Data** on so the instrument reports changes as you
  make them.
* Check **Device ID** (17 to 32). The operator learns it from the
  Identity reply. If several instruments share the cable, give each a
  different ID and set `roland.deviceID` to the one you want.

Run `kubectl get midiports -o wide`. A DIN cable can't identify what's
at its far end. Pick the ports of the interface. The operator never
probes ports you haven't named.

## Name the jacks

Save this as `rack.yaml`. Replace the vendor and port with yours. The
names in the object follow the instrument's rear panel. `midiIn` takes
a `Destination` and `midiOut` takes a `Source` on the same machine.

```yaml
apiVersion: midi.liken.sh/v1alpha1
kind: Synthesizer
metadata:
  name: rack
spec:
  midiIn:
    selector: >-
      device.attributes["midi.liken.sh"].vendor == "1397" &&
      device.attributes["midi.liken.sh"].port == 1
  midiOut:
    selector: >-
      device.attributes["midi.liken.sh"].vendor == "1397" &&
      device.attributes["midi.liken.sh"].port == 1
  roland: {}
```

```sh
kubectl apply -f rack.yaml
kubectl get synthesizers
kubectl describe synthesizer rack
kubectl get synthesizer rack -o yaml
```

With only the cable to MIDI IN, omit `midiOut`. Set
`roland: {deviceID: 19}` if the ID is 19. Without a reply the default
is 17. The operator can send a selection but can't report the sound.

A `Synthesizer` needs no virtual cable. To play it from a keyboard,
[connect the instruments](https://liken.sh/midi/docs/guides/connect-instruments/) as well.
A recorder listening to MIDI OUT also hears the SysEx replies.

## Read the sound

In Patch mode, `status.selection` gives the group, number, name and
receive channel. In Performance mode it names the Performance.
`status.parts` lists only parts that receive. Check each part's
`channel`, `patch` (or `rhythmSet` on part 10), `level`, `pan` and
`output`. Several parts can play the same channel. Names come from
the instrument, including edits you haven't saved.

For an unexpected sound, check `status.roland` for the effects,
chorus and reverb switches, Performance control channel, clock source
and tempo. If the instrument announces GM mode, the operator clears
the selection, parts and settings.

Each condition transition posts an Event. A new sound posts a
`Selected` Event. Level and pan changes update status after a second
of rest or every ten seconds during a long sweep. They post no Events.

After a quiet minute the operator checks the mode and selection.
This catches power loss and changes the instrument didn't announce.
It won't find every unannounced edit. With Tx Edit Data off, a part
can still show an old level or patch.

The check takes the MIDI cable for about 5 ms, which could delay a note.
So it waits while a [`Sequencer`](https://liken.sh/midi/docs/guides/run-a-sequencer/) plays
the synthesizer on a running clock, and a power loss shows up only after
the clock stops. It doesn't wait for a keyboard or for a pod that
claimed the port. About once a minute, one of their notes can sound that
much late.

## Check the conditions

`PortsFound=True` means the operator found the declared ports. For
`NoMatch`, `SeveralMatches`, `DifferentMachines`, `InvalidSelector` or
`NodeNotReady`, follow the
[connection checks](https://liken.sh/midi/docs/guides/connect-instruments/#check-the-connection).
When the ports go away or move, the old readings disappear.

`Reachable` tells you what happened on the cable. If it's missing
after the ports match, check that the node pod is running.

| Value | Reason | What to check |
|---|---|---|
| True | `Answered` | The JV-2080 answered a data request. |
| Unknown | `NoReturnPort` | Add the return cable and `midiOut` for confirmation. |
| False | `NoAnswer` | Check power, both cables, Device ID and Rx Sys.Excl. |
| False | `DataRefused` | Identity worked but a data request went unanswered. Check Rx Sys.Excl and leave GM mode. Silence alone can't identify GM mode. |
| False | `UnsupportedModel` | Check which instrument answered Identity. This driver supports the JV-2080. |
| False | `ConnectFailed` | Check the router error in the message. Another program may hold the raw MIDI port. |

## Select a patch

**Save unsaved edits first and release the keys.** Check the current
sound, then send one command. You need permission to patch
`synthesizers/status`. This example selects patch 3 in PR-A. The
two nulls clear any part or Performance from the previous command.

```sh
rv=$(kubectl get synthesizer rack -o jsonpath='{.metadata.resourceVersion}')
id=$(uuidgen)
kubectl patch synthesizer rack --subresource=status --type=merge -p "
metadata:
  resourceVersion: '$rv'
status:
  commands:
    select:
      id: '$id'
      at: '$(date -u +%Y-%m-%dT%H:%M:%SZ)'
      patch: {group: PR-A, number: 3}
      performance: null
      part: null"
echo "$id"
kubectl get synthesizer rack -o jsonpath='{.status.results.select}{"\n"}'
```

For a single part set `part` to 1 through 16. Part 10 takes a rhythm
set. For a Performance set `patch` and `part` to `null` and use
`performance: {group: USER, number: 1}`. The operator changes mode
when needed. Use the numbers on the display.

* Performances use USER, CARD, PR-A or PR-B, numbers 1 through 32.
* Patches also have PR-C, GM and PR-E. Use 1 through 128 for patches
  or 1 and 2 for rhythm sets. For an expansion use its board number,
  such as `SR-JV80-11`, and a sound on that board, up to 255.

Allow a few seconds for a Performance to load. Compare the result's
`id` with the one printed above. A newer command replaces the old one.
The operator skips commands already present when it starts. If you
see a different ID or get a conflict, check the sound before deciding
whether to send a fresh command with a new ID. A command can expire
after the instrument has already changed mode.

| Result | Meaning |
|---|---|
| `Confirmed` | The operator read the requested sound back. |
| `Unchanged` | That sound was already selected. |
| `Sent` | No return port was declared. Check the display. |
| `Rejected` | Check the reason. A future command or one five seconds old has `Expired`. Check the clocks. For `InvalidCommand` or `InvalidSelection`, check the fields and bank. For `Unreachable`, check the conditions and mode. |
| `Failed` | The driver couldn't send the write (`DriverError`) or couldn't verify it (`NotConfirmed`). Check the instrument before trying again. |
