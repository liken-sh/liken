# The player is not a Home Assistant entity

The bus uses MQTT because of Home Assistant. Plan 03
puts a `Play`'s status on a topic Home Assistant could read, and does
no more. It publishes none of the discovery configs that would turn
the status into an entity, so Home Assistant shows nothing of what
plays.

Home Assistant adds a device when it reads a retained config message
under `homeassistant/<component>/<node>/<object>/config`. The message
names the entity's kind, its state topic, and its command topics.
zigbee2mqtt publishes one such config per device, and a person's
devices appear with no manual configuration.

Home Assistant's built-in MQTT integration has no `media_player`
component to discover, so the player is built from the components it
does have: a `sensor` for the phase and the position, `button`s for
pause and seek and the rest, and a `number` for the unit's volume. The other
option is a single custom component that reads these topics, the way
the `mqtt_media_player` component fills one entity from a set of
topics. With either option, the action words that a `Play`'s commands
topic accepts (`media-operator/input.go`) map onto the commands, and a
`Play`'s status maps onto the state.

One part is missing before that entity exists: the discovery config
itself, which the operator would publish retained when a resource is
created and clear when the resource is deleted. The entity also needs
an object to represent. A `Play` is short-lived: it is created to
start playback and deleted to stop it. So an entity bound to a `Play`
appears and disappears with each film. A `Player` is long-lived, the
equipment at one location, and it is the natural `media_player`. The
operator already publishes each `Player`'s retained status on
`<base>/players/<namespace>/<name>/status`: its display name, its
activity (`Idle`, `Starting`, or `Playing`), and the `Play` it runs.
The position and the paused flag stay on that `Play`'s own status
topic. Home Assistant would bind its entity to the `Player` status,
and the whole-house layer above reads the same topics to see what
plays in every room.

Nothing here is designed yet. Plan 03 leaves the option open: the base
topic is configurable, the data topics stay outside `homeassistant/`,
the reports are retained, and the sidecar's Last Will already
publishes the availability topic that Home Assistant needs.

Home Assistant needs the discovery and state messages on the broker
it reads. With separate brokers, a
[Bridge](../../../mqtt-operator/plans/completed/02-bridges.md)
can copy those topics out and bring commands back. The integration
still needs to choose which topics to expose in each direction.
