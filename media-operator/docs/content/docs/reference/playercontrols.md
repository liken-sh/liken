---
title: PlayerControls
weight: 15
toc: true
---

<!-- Generated from deploy/playercontrols-crd.yaml by crdref. Do not edit. -->

# `PlayerControl`

A `PlayerControl` lets an external provider handle the volume, input
and power requests of one [player](/docs/reference/players/). To use
`theater-operator`, follow
[Move a room to theater control](https://liken.sh/theater/docs/guides/move-a-room-to-theater-control/).
To write your own provider, follow the contract below.

    apiVersion: media.liken.sh/v1alpha1
    kind: PlayerControl
    metadata:
      name: studio
      namespace: media
    spec:
      playerRef:
        name: studio

Only administrators trusted to operate the equipment should create
these bindings. The provider needs to read the player and the control
and patch `playercontrols/status`. You can restrict the patch permission
to the control's name with `resourceNames`. Kubernetes grants access to
the whole status. The provider must apply only `status.provider`,
using its own field manager. It needs no access to the media bus.

Grant the `media-operator` service account in `liken-system` permission
to follow the provider's leader election lease. For example, add this
rule to a `Role` in the lease's namespace and bind the role to the
service account. Replace `studio-controller` with the actual lease name.

    - apiGroups: [coordination.k8s.io]
      resources: [leases]
      resourceNames: [studio-controller]
      verbs: [list, watch]

Check both references, the player's UID and generation, and the
player's `status.control` acknowledgment before acting. On startup,
watch recovery or a new session, record the initial flags and request
IDs. Act on subsequent changes only. When the holder changes or the
lease expires, media withdraws control and issues a new session. Wait
for it and read the current device state before echoing that session.

Include the latest screen request with every report. Keep each request
ID increasing within its kind and session. During a burst, a later
request can replace one the reader hasn't seen. Resending an old
request could undo a manual adjustment. On release, stop sending
requests and apply an empty status with the same field manager.

## spec

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="spec--playerref"></span>`playerRef` | [object](#specplayerref) | yes | The player whose controls the provider serves. |

### spec.playerRef

The player whose controls the provider serves.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="specplayerref--name"></span>`name` | string | yes | A `Player` in this namespace. To bind the two, set its `spec.control.mode` to `External` and `spec.control.name` to this object's name. |

## status

Each writer applies its own block with a distinct field manager. A request expires after five seconds. Act once per new ID in the session, skipping the initial snapshot.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="status--player"></span>`player` | [object](#statusplayer) | no | The media operator's report while both references agree. |
| <span id="status--provider"></span>`provider` | [object](#statusprovider) | no | The provider's report for this binding. |

### status.player

The media operator's report while both references agree.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayer--uid"></span>`uid` | string | yes | The player's UID. |
| <span id="statusplayer--generation"></span>`generation` | integer | yes | The generation of the player's spec. |
| <span id="statusplayer--session"></span>`session` | string | yes | The session that the provider must echo. Replacing either object, changing screens or losing the provider's lease starts another session. |
| <span id="statusplayer--power"></span>`power` | string | yes | The requested power, including the default of `On`. One of: `On`, `Off`. |
| <span id="statusplayer--awake"></span>`awake` | boolean | yes | Whether the panel should be lit. |
| <span id="statusplayer--active"></span>`active` | boolean | yes | Whether a play is unfinished, including startup and pause. |
| <span id="statusplayer--play"></span>`play` | [object](#statusplayerplay) | no | The newest unfinished play on this player. |
| <span id="statusplayer--screen"></span>`screen` | [object](#statusplayerscreen) | no | The current screen. Its identity stays for up to 90 seconds during an allocation gap. |
| <span id="statusplayer--sinks"></span>`sinks` | [\[\]object](#statusplayersinks) | no | The last allocation in request order, kept between plays. |
| <span id="statusplayer--powerask"></span>`powerAsk` | [object](#statusplayerpowerask) | no | A request to put the room in standby. |
| <span id="statusplayer--inputask"></span>`inputAsk` | [object](#statusplayerinputask) | no | A request to select the player without turning on equipment. |
| <span id="statusplayer--volumeask"></span>`volumeAsk` | [object](#statusplayervolumeask) | no | The absolute level and mute that the player requests together. |

#### status.player.play

The newest unfinished play on this player.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayerplay--name"></span>`name` | string | no | The name of the play. |
| <span id="statusplayerplay--uid"></span>`uid` | string | no | The UID of the play. |
| <span id="statusplayerplay--phase"></span>`phase` | string | no | The phase, empty until the first status write. |

#### status.player.screen

The current screen. Its identity stays for up to 90 seconds during an allocation gap.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayerscreen--node"></span>`node` | string | no | The machine that publishes the display device. |
| <span id="statusplayerscreen--monitor"></span>`monitor` | string | no | The device's `monitor.liken.sh/id` attribute. |
| <span id="statusplayerscreen--idleclaim"></span>`idleClaim` | string | no | The allocated idle display claim as `namespace/name`. |
| <span id="statusplayerscreen--playclaim"></span>`playClaim` | string | no | The allocated playback display claim as `namespace/name`. |

#### status.player.sinks[]

The last allocation in request order, kept between plays.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayersinks--request"></span>`request` | string | no | The name of the request in the claim. |
| <span id="statusplayersinks--name"></span>`name` | string | no | The allocated `Sink`. |
| <span id="statusplayersinks--monitor"></span>`monitor` | string | no | The audio device's `monitor.liken.sh/id`, when present. |

#### status.player.powerAsk

A request to put the room in standby.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayerpowerask--id"></span>`id` | integer | yes | The power request number in this session. |
| <span id="statusplayerpowerask--at"></span>`at` | string | yes | When the player made this request. |
| <span id="statusplayerpowerask--action"></span>`action` | string | yes | The player turned off. One of: `off`. |

#### status.player.inputAsk

A request to select the player without turning on equipment.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayerinputask--id"></span>`id` | integer | yes | The input request number in this session. |
| <span id="statusplayerinputask--at"></span>`at` | string | yes | When the player made this request. |
| <span id="statusplayerinputask--action"></span>`action` | string | yes | `ensure` selects the input. Home requests `show` to bring the picture back from a TV app. One of: `ensure`, `show`. |

#### status.player.volumeAsk

The absolute level and mute that the player requests together.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusplayervolumeask--id"></span>`id` | integer | yes | The volume request number in this session. |
| <span id="statusplayervolumeask--at"></span>`at` | string | yes | When the player made this request. |
| <span id="statusplayervolumeask--level"></span>`level` | number | yes | The target in the provider's units. |
| <span id="statusplayervolumeask--mute"></span>`mute` | boolean | yes | Whether to mute the sound. |

### status.provider

The provider's report for this binding.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusprovider--session"></span>`session` | string | yes | The value of `status.player.session` the provider observed. |
| <span id="statusprovider--leaseref"></span>`leaseRef` | [object](#statusproviderleaseref) | yes | The leader election `Lease`. Grant the media operator permission to list and watch it by name. |
| <span id="statusprovider--inputselected"></span>`inputSelected` | boolean | yes | Whether the provider already has the player's input selected. |
| <span id="statusprovider--screenask"></span>`screenAsk` | [object](#statusproviderscreenask) | no | A request to wake or sleep the screen. |
| <span id="statusprovider--volume"></span>`volume` | [object](#statusprovidervolume) | no | The current external volume. Omit this block to use the player's sinks for decoded audio. |

#### status.provider.leaseRef

The leader election `Lease`. Grant the media operator permission to list and watch it by name.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusproviderleaseref--name"></span>`name` | string | yes | The name of the lease. Pattern: `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`. |
| <span id="statusproviderleaseref--namespace"></span>`namespace` | string | yes | The namespace of the lease. Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`. |
| <span id="statusproviderleaseref--holderidentity"></span>`holderIdentity` | string | yes | The current leader's identity in the lease. |

#### status.provider.screenAsk

A request to wake or sleep the screen.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusproviderscreenask--id"></span>`id` | integer | yes | The screen request number in this session. |
| <span id="statusproviderscreenask--at"></span>`at` | string | yes | When the request originated. |
| <span id="statusproviderscreenask--action"></span>`action` | string | yes | The screen action. Playback ignores `Sleep`. One of: `Wake`, `Sleep`. |
| <span id="statusproviderscreenask--cause"></span>`cause` | string | no | What prompted the request. |

#### status.provider.volume

The current external volume. Omit this block to use the player's sinks for decoded audio.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| <span id="statusprovidervolume--reachable"></span>`reachable` | boolean | yes | Whether the provider can control the volume. |
| <span id="statusprovidervolume--level"></span>`level` | number | no | The reported level in device units. |
| <span id="statusprovidervolume--mute"></span>`mute` | boolean | no | Whether the sound is muted. |
| <span id="statusprovidervolume--min"></span>`min` | number | no | The lowest level that the player can request. |
| <span id="statusprovidervolume--max"></span>`max` | number | no | The highest level, which must exceed `min`. |
| <span id="statusprovidervolume--step"></span>`step` | number | no | The positive change in level for one press. |
| <span id="statusprovidervolume--indicator"></span>`indicator` | string | no | With `Player`, the screens draw the volume bar. Use `External` if the equipment draws one. One of: `Player`, `External`. |
