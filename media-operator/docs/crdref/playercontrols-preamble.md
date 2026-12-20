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
