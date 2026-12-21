# theater-operator

Press Home to bring a player's picture back from a TV app, even if
the receiver already has the right input. A `Theater` connects the
player to the receiver input, optional television and display, and
says where the volume keys should act.

The operator watches [media](../media-operator/) and
[display](../display-operator/) resources and asks
[equipment](../equipment-operator/) to operate the devices. It uses
the Kubernetes API. Playback, remote handling, network connections
to receivers and HDMI-CEC stay with their respective operators.

Rooms start in `Observe`. Select a `PlayerControl` on the player and
check what the room would do before setting `Control`. This example
room sends sound through an amplifier without controlling a TV.

```yaml
apiVersion: theater.liken.sh/v1alpha1
kind: Theater
metadata:
  name: studio
  namespace: media
spec:
  playerRef: {name: studio}
  controlRef: {name: studio}
  receiverRef: {name: amplifier}
  input: MPLAY
```

The [manual](https://liken.sh/theater/) covers installation, wiring,
and how to give the operator control or take it back. The [plans](plans/)
explain when the operator should leave the room alone.

MIT. See [LICENSE](LICENSE).
