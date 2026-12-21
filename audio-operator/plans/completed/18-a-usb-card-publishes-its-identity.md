# 18, A USB card publishes its identity

Proposed on 2026-12-21. Built on 2026-12-21. The cluster drill has not
run.

A claim can't select a USB interface by what it is. The device in the
`ResourceSlice` has `connectionType: usb`, the card number of this
boot, and its own name in `source` or `sink`. That name starts with
the machine's name, so a selector that uses it stops matching when you
move the interface to another machine.

`studio-operator` needs a selector that follows the hardware. Its
[design](../../../studio-operator/plans/00-design.md) selects a mixer's
audio with one.

## The attributes

Each playback and capture device of a USB card will gain these
attributes, under the names that the OS already uses for the same
card in the slice of the driver `liken.sh`:

- **`vendor`** and **`product`**: the USB IDs, as four lowercase
  hexadecimal digits, such as `1397` and `00d4`. An HDMI or
  DisplayPort output already uses `product` for its monitor's product
  code and will keep it, so a selector must check `vendor` too.
- **`serial`**: the serial that the card reports. Cards of one model
  can all report the same one, so the manual will say not to rely on
  it to tell two apart.
- **`cardName`**: the name ALSA gives the card, such as `XR18`. It
  won't be called `name`, which on a Bluetooth speaker is the speaker's
  own name.

An attribute will be absent when the card doesn't report the value. An
onboard card will get only `cardName`. A string attribute holds at most
64 characters, and a longer value will be handled the way the speaker
names already are.

Device names, the `Sink` and `Source` objects, and existing selectors
won't change.

## The manual

The attribute reference will list the new attributes. The claim guide
will show how to select a USB interface by vendor and product, with a
guard for cards that don't have them.

## How we'll prove it

Tests will build the slice from a USB card with a serial, one without,
and an onboard card, and evaluate the guide's selector against all
three. On a cluster with a USB interface, a claim with that selector
will allocate its capture device.
