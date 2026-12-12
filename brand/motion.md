# Motion

When someone is waiting for an installation to finish, movement in
the `liken` mark tells them the installer is still working. Use the
same animation on a website or an idle screen.

The focus outline answers a different question. If I press Select
on the remote, which item will I get?

## The loop

Each hexagon in `liken.svg` grows and shrinks around its center.
At full energy, its size changes by up to ten percent. Give each
tile its own rate and phase so the tiles pulse independently.

Derive the offsets from each tile's index. That way, at the same
point in the loop, the mark looks the same on every screen and
every time you run the animation.

## The energy

A single value between zero and one controls the speed and size of
the pulses. At zero, the mark is still. As the energy increases,
the pulses get larger and faster. Ease into each change.

## What motion means

Animate the mark only while someone is waiting for work to finish.
Increase the energy as the work starts, hold it steady while the
work is in view, and ease it back to zero as the work ends. Leave
the mark still at all other times.

## The focus outline

Someone looking across the room at a TV needs to see where focus
went after each press. On the same page, slide the outline from its
current position to the next item. Move all four edges together so
the outline changes size as it moves. On a new page, draw the
outline directly on the item that has focus.

If the same press scrolls a row or grid, aim for the position the
item will occupy when scrolling stops. Give both movements the same
short duration so the outline and the item come to rest together.
Avoid overshoot. When a person holds down a key, shorten the motion
to keep up with the remote.

A few seconds after focus stops moving, slowly brighten the outline
past the full accent color toward the text color, then let it fade
back. Repeat at long intervals. Keep the size and position fixed.
A press restores the resting color in a fraction of a second.
Stop animating the outline while the screen sleeps or a film plays.
