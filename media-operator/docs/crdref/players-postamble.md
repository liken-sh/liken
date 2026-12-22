## Equipment control

The default is `Local`. Volume presses go straight to the sinks and
the operator sends no input or power requests to a provider.
With `External`, a [`PlayerControl`](/docs/reference/playercontrols/) carries the requests
and reports between media and the provider. See
[Choose the volume control](/docs/guides/declare-a-player/#choose-the-volume-control)
before changing an existing room.

## Turning a Player off and on

`spec.power` is `On` or `Off`, and a `Player` with no value is `On`.
When it changes, `media-operator` turns the screen off or on.
An external provider decides what to do with the rest of the room.
The operator writes the field when a person presses a
power key on a remote and when a `Play` starts on a `Player` that is
off. You can write it with `kubectl`:

    kubectl patch player studio --type merge --field-manager=media-operator-power -p '{"spec":{"power":"Off"}}'
    kubectl patch player studio --type merge --field-manager=media-operator-power -p '{"spec":{"power":"On"}}'

Include `--field-manager` if Flux applies the `Player`. Flux removes
a field that `kubectl` wrote under its own name when the copy in Git
leaves that field out. A `Player` with no `spec.power` is on, so the
next time Flux applies a `Player` that you turned off, the screen
wakes. An external provider can then turn on the rest of the room.

The most recent write wins. The operator writes the field with
server-side apply under the field manager `media-operator-power`, which
owns `spec.power` and nothing else. So a GitOps copy of the `Player`
that leaves the field out does not reset it, and a copy that sets the
field overwrites it.

When `spec.power` changes to `Off`, the operator takes these steps.

* It reports `power: Off` and `awake: false` to an external provider,
  with the action `off` in `status.player.powerAsk` on the
  `PlayerControl` when the session continues.
* It applies the override `{power: Off}` to the screen's `Display`,
  whatever the idle screen's `offMode` is.
* It publishes `sleep` on the [`power`](#power) topic, and the idle
  screen fades to black.
* It publishes `stop` on the `commands` topic of each unfinished `Play`
  on the `Player`. Each `Play` ends as it does when someone presses the
  remote's stop key.

While `spec.power` is `Off`, the override stays on the `Display`
whatever the idle screen asks for on the [`panel`](#panel) topic.
With external control, `status.player.awake` stays false.

When `spec.power` changes to `On`, the operator removes the override
and publishes `wake` on the `power` topic. The idle screen wakes and
publishes `{"desire": "on"}` on the `panel` topic. The operator
reports `power: On` and `awake: true` to the provider.

When the `Player` goes on, the `off` desire from when it went off is
still retained on the `panel` topic until the screen publishes a new
one. So the operator records the time it turned the `Player` on in
`status.poweredOnAt`, and ignores an `off` desire that arrived at that
time or earlier. The old desire cannot turn the panel off again.

Power keys on a remote change `spec.power` of the `Player` that the
remote's [focus mark](/docs/reference/remotes/#focus-and-focuscycle)
names. The operator acts on a press and ignores a repeat:

| Key | What it does |
|---|---|
| `KEY_POWER`, `KEY_POWER2` | Turns the `Player` off when it is on, and on when it is off. |
| `KEY_SLEEP` | Turns the `Player` off. Does nothing when it is already off. |
| `KEY_WAKEUP` | Turns the `Player` on. Does nothing when it is already on. |
| any other key | Turns the `Player` on when it is off. Does nothing else. |

When a `Play` starts on a `Player` that is off, the operator writes
`spec.power: On` with the same apply that a key press uses, before it
creates the playback pod. The next pass turns the screen on. If
the API server rejects the apply, the `Play` still starts, but the
screen stays off until `spec.power` becomes `On`.

The kernel's `rc-cec` keymap gives the names `KEY_SLEEP` and
`KEY_WAKEUP` to the Power Off Function and the Power On Function of a
TV remote. HDMI-CEC 1.3a, section 13.13.3, defines each one as setting
the device to a fixed state, so pressing it twice does the same as
pressing it once. To make a controller's power button turn the
`Player` off and never on, map the button to `KEY_SLEEP` with a
`Keymap` row.

The idle timers turn less off than `spec.power: Off` does. After
`fadeAfterSeconds` without a press, the idle screen fades to black.
After `offAfterSeconds`, the operator applies the `offMode` override to
the panel and reports `awake: false` to an external provider.
`spec.power` stays `On`, and the next key press lights the screen
again.

`status.power` records the last power setting the operator applied.
When the operator restarts, it acts on a change to `spec.power`
that it missed. When `status.power` is empty, the operator records
`spec.power` and sends no power commands.

The `PowerApplied` condition reports the display write and the
commands the operator published. If the display write fails, the
condition is `False` with reason `DisplayWriteFailed`. The operator
retries on each pass. This condition cannot tell you whether the
provider turned the receiver or TV off.

## Events

The operator and `media-api` post Kubernetes `Event`s on the `Player`,
and `kubectl describe player` prints them. The API server deletes an
`Event` one hour after its last write. After that, read the conditions
and the logs.

| Reason | Type | When |
|---|---|---|
| `Present`, `PanelAway`, or another reason from the `Display` | Normal | The `Screen` condition changed. The message comes from the `Display`. |
| `NoDisplay`, `NotReported` | Warning | The `Screen` condition became `Unknown`, because the `Display` for the screen does not exist (`NoDisplay`) or has no `Connected` condition (`NotReported`). |
| `PodRecreated` | Warning | The kubelet ended the idle pod that `media-operator` runs, for example for an eviction, so the operator deleted the pod and created it again. The message gives the phase, the reason, and the message that the kubelet wrote on the pod. When the kubelet ends each new pod soon after it starts, the operator waits before each next pod, 10 seconds at first and twice as long each time, to a limit of 5 minutes, and posts no further `Event` until a pod has run for longer than 5 minutes before the kubelet ended it. An edit to the `Player` that changes the idle pod replaces an ended pod at once, with no wait. When `spec.idle.controller` hands the idle screen to another operator, that operator replaces its own pod and posts its own `Event`s, such as the [media browser](https://liken.sh/library/docs/guides/browser/) of `library-operator`. |
| `Superseded`, `Retired` | Normal | The operator deleted a `Play` of this `Player`. The message names the `Play`. The [Plays](/docs/reference/plays/) page explains each reason. |
| `Applied` | Normal | The operator applied a change of `spec.power`. The message lists the display write and the commands it published. |
| `DisplayWriteFailed` | Warning | A display write for a change of `spec.power` failed. The operator tries again on each pass. |
| `Captured` | Normal | `media-api` returned captured data from the `Player`. The message names the caller, what was captured, and the media type. When the same caller makes the same capture again within ten minutes, the count of the existing `Event` increases and no new `Event` appears. |

## On the bus

The `players` topics describe a `Player` whether or not a `Play` is
running on it. [The media bus](/docs/reference/bus/) gives the rules
that every topic follows and lists each topic's writers and readers.

| Topic | Writer | Retained | Carries |
|---|---|---|---|
| `players/{namespace}/{name}/status` | the operator | yes | the `Player`'s name, activity, and parts |
| `players/{namespace}/{name}/volume` | the operator | yes | the volume level |
| `players/{namespace}/{name}/volume/commands` | any program that is not a remote | no | a request to change the volume or the mute |
| `players/{namespace}/{name}/panel` | the idle screen | yes | whether the idle screen wants the panel on or off |
| `players/{namespace}/{name}/commands` | the playback pod | no | a command for the idle screen |
| `players/{namespace}/{name}/power` | the operator | no | a request to wake or sleep the idle screen |

### `status`

This topic carries what a screen shows about the `Player`: its name,
what it is doing, the `Play` that it runs, and its parts, with the link
state and battery level of each. The operator is the only writer. It
publishes only when the payload changes, and it clears the topic with
an empty payload when the `Player` is deleted. Because the message is
retained, a screen that has just started gets the current state from
the broker.

An `Idle` message can carry a top-level `clock` even though it has no
`play`. This is the latest [position version](/docs/reference/plays/#status-1)
the operator saw at the end of playback. Advance the client's clock
past this value before recording a mark or starting another `Play`.

    {
      "displayName": "Studio Lab",
      "activity": "Playing",
      "play": {"name": "evening-film", "title": "An Evening Film",
               "displayAlive": {"status": "False", "reason": "Restarting",
                                "message": "the display restarted 2 times: Error (exit code 1)"}},
      "components": [
        {"name": "Portable Screen", "kind": "display"},
        {"name": "Built-in Speakers", "kind": "sink"},
        {"name": "Studio Controller", "kind": "remote", "connected": true,
         "battery": 62, "focused": true}
      ]
    }

`activity` has the same values as `status.activity` of the `Player`.
`play` is present while a `Play` is starting or playing. Its `name` is
the name of the `Play` object in Kubernetes, and `title` is the line of
text that a screen draws. A component's `kind` is `display`, `sink`, or
`remote`. Only a remote has `connected`, because a wired screen has no
link that can drop. `battery` is the charge that the controller's
`Peripheral` reports, from 0 to 100, and the key is absent when the
device reports none. `focused` appears only on a remote whose
[focus mark](/docs/reference/remotes/#focus-and-focuscycle) names this
`Player`, and the idle screen draws a small hexagon beside that
controller in its list of parts.

`play.displayAlive` is the `Play`'s
[`DisplayAlive` condition](/docs/reference/plays/#statusconditions),
with its `status`, `reason`, and `message`, and it is absent while the
`Play` has no such condition. So a client learns that the display
crashed without a request to the API server, and can show the
`message` while `status` is `False`. The client needs to do nothing
else: when the display restarts more than twice in one `Play`, the
operator ends the `Play` and `activity` returns to `Idle`.

### `volume`

This topic carries the volume level, the mute state, and who draws the
volume indicator:

    {"level": 0.63, "muted": false}
    {"level": 0.63, "muted": false, "indicator": "receiver"}

    {"level": 0.63, "muted": false, "available": false}

`level` is a fraction of the device's range from 0.0 to 1.0. For a
provider the fraction is `(level - min) / (max - min)`. An unavailable
external volume control keeps the last level and adds
`"available": false`. Clients can gray out the control until that
field disappears.

When the provider reports `indicator: External`, the operator sends
`"indicator": "receiver"` on the bus. The screens record the level
and mute state and draw no bar. When the sinks set the level or the
provider reports `indicator: Player`, the field is absent.

The operator is the only writer. By default it sets the level on each
[`Sink`](https://liken.sh/audio/docs/reference/sinks/) in the
`Player`'s `status.sinks`. With external control, the provider can
report its own volume and scale. A live provider can omit volume or
report `reachable: false` to return decoded audio to the sinks. If the
playback pod started with passthrough enabled, the sinks cannot
control its volume. Without a current report or with invalid limits,
volume is unavailable.

On a remote focused on this `Player`, `KEY_VOLUMEUP` and
`KEY_VOLUMEDOWN` move the target one step per press or repeat, up
to each output's maximum. For a local output, the step is
`spec.sinks[].volumeStep` on the player and the maximum is
`spec.volume.max` on the `Sink`. A provider supplies its own scale.
`KEY_MUTE` toggles mute and `KEY_UNMUTE` clears it. The operator
sends the target at most once every 100 ms. It writes
`status.commands.volume` on each local `Sink` or
`status.player.volumeAsk` on the `PlayerControl`.

When the speaker reports the level and mute from another client's
command, the player drops its pending target. If you were holding
a volume key, release it and press again to start from that level.

The operator publishes on this topic in these cases:

* A key press moves the target. It publishes the target at once, so
  the indicator moves before the device reports the new level.
* The device reports a level while no target is pending, for example
  when someone turns the receiver's own knob.
* The device has not reported the target within one second, for example
  when the receiver's own limit is below the target. The operator
  publishes the level that the device reports.
* The operator has just connected to the broker, after the operator
  starts or the broker restarts. It waits two seconds for the broker's
  retained messages, then publishes the level of each `Player` that
  the broker did not send.
* Only `indicator` changed. The operator publishes the level again, so
  the retained message has the current `indicator`.

When the sinks set the level and a `Player` has several, each sink
steps in its own units, and the topic carries the level of the first
sink in `spec.sinks`. The operator never changes `mpv`'s own volume.

A client reads `status` for the name, the activity, and the parts, and
`volume` for the level. The retained message that the broker sends when
the client subscribes sets the level and draws no indicator. A live
message draws the indicator, with two exceptions: a message whose
`indicator` is `"receiver"`, and a message that differs from the
previous one only in `indicator`. Both set the level and draw nothing.
A client publishes no level on this topic and handles no volume keys.
The operator reads the volume keys from the remote's own `events` topic.

### `volume/commands`

A program that is not a remote changes the volume by publishing here.
The messages are not retained, because each one is an event. The
operator handles each message as it handles a key press:

| Message | What the operator does |
|---|---|
| `{"step": "up"}` | Raises the level one step, as `KEY_VOLUMEUP` does. |
| `{"step": "down"}` | Lowers the level one step, as `KEY_VOLUMEDOWN` does. |
| `{"mute": "toggle"}` | Toggles the mute, as `KEY_MUTE` does. |
| `{"mute": true}` | Mutes the `Player`. |
| `{"mute": false}` | Clears the mute, as `KEY_UNMUTE` does. |

A message with no `step` and no `mute` changes nothing, and the
operator logs that it ignored the message.

### `panel`

The idle screen publishes whether it wants the panel on or off:

    {"desire": "off"}

`desire` is `on` or `off`. The idle screen has no API credentials, so
the operator reads this topic and sets or removes `spec.override` on
the screen's `Display`.

When the idle screen starts, it reads the retained desire before it
publishes one, so a screen that restarts while the panel is off leaves
it off. After that, it publishes a desire only when a key press, a
starting `Play`, or the off timer changes what the panel should do.
When the screen reconnects to the broker, it publishes its current
desire again, so a broker that restarted has it again.

While the player is on, a restarted operator keeps the previous
`status.player.awake` value on the `PlayerControl` until it receives
a desire. A new player defaults to awake. The panel's
actual state comes from the `Display`, which the operator copies into
`status.panel`. When the `Player`'s `spec.idle.controller` becomes
`media.liken.sh/none`, the operator clears the topic with an empty
payload, so a restarted operator does not act on the last desire of a
client that no longer runs.

### `commands`

This topic carries commands for the `Player`'s idle screen. The
messages are not retained
([why](/docs/reference/bus/#retained-state-and-events)). A controller
never publishes here directly, and the idle screen only reads.

The playback pod's command sidecar publishes `play-next` when a person
accepts the up-next offer on the scrubber. Its `request` is the `Play`'s
`spec.next.request`, byte for byte. The client that created the `Play`
reads the message and creates the next `Play`. The `clock` field records
the acceptance of the offer. Pass it on as the next `Play`'s
`media.liken.sh/clock` annotation or advance the client's clock past it
before making the next request.

The sidecar also publishes `home` when a person presses the home key
during a film, just before the `Play` ends. That message names the
`Remote` whose press caused it. Any program can also publish `home`
here, or on the `Play`'s `commands` topic during a film, and that
message names no `Remote`. The client treats either message as a press
of the home key.

A power key during a film reaches the operator and not the sidecar. The
operator stops the `Play` when the `Player` goes off
([Turning a Player off and on](#turning-a-player-off-and-on)).

| Message | Writer | What it means |
|---|---|---|
| `{"action": "play-next", "clock": "...", "request": {...}}` | the playback pod | A person accepted the up-next offer. `request` is the `Play`'s `spec.next.request`. |
| `{"action": "home", "remote": "<namespace>/<name>"}` | the playback pod | A person pressed home on that `Remote` during a film. The `Play` ends after this message, and the client handles it as a press of the home key. The operator handles the press directly, so it sends no second request to the provider. |
| `{"action": "home"}` | the playback pod, or any program | A program asked to go home. The client handles it as a press of the home key. The operator asks an external provider to show the player, even if the provider reports that the input is selected. |

### `power`

The operator publishes requests here for the `Player`'s idle screen,
and none is retained. The operator writes the topic's name into
`status.idle.bus.powerTopic` of every `Player`. The idle screen is the
only reader, and it handles no power keys. The operator reads `KEY_POWER`, `KEY_POWER2`,
`KEY_SLEEP`, and `KEY_WAKEUP` from the remote's own `events` topic and
changes `spec.power`
([Turning a Player off and on](#turning-a-player-off-and-on)).

The operator publishes `sleep` when `spec.power` changes to `Off` and
`wake` when it changes to `On`. With external control, the operator
also relays new requests from `status.provider.screenAsk` for the
bound screen. It skips requests from the initial snapshot, requests
at least five seconds old and requests to sleep during playback.

| Message | When | What the client does |
|---|---|---|
| `{"action": "wake"}` | `spec.power` changed to `On`, or the provider asked to wake the screen. | Wakes the screen and publishes the `on` desire, as it does when a key is pressed on a sleeping screen. |
| `{"action": "sleep"}` | `spec.power` changed to `Off`, or the provider asked to put the idle screen to sleep. | Fades the screen to black and publishes the `off` desire at once, while the `Player` plays nothing. While a `Play` is running, it does nothing and the film continues. |

When `spec.power` changes to `Off`, the operator also stops playback
and turns the panel off, even if the client ignores `sleep`.
