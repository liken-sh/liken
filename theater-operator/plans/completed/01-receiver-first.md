# 01, Wake the receiver before the TV

Proposed and built on 2026-12-20. The automated sequence still needs a
drill with a receiver and TV.

## Why the order matters

When a receiver and TV wake together, the TV can stay on its own
home screen. During one wake the TV asked for the active source while
the computer's HDMI output was disconnected. During another the output
was already back when the adapter replied, yet the TV still showed its
home screen. In two manual trials with the receiver on first, the TV
settled on the player's picture. Another source briefly claimed the
input in both trials. The automated sequence needs the same test.

## The room chooses

A Theater with a television can set `spec.wake.strategy` to
`ReceiverFirst`. The default `Parallel` will keep waking both devices
together. In Observe the operator will continue comparing routes without
sending commands. Only Control will schedule a wake.

In ReceiverFirst the operator will request the receiver route once.
It will watch the main zone for power On and the intended input.
A sent command alone cannot confirm either. After confirmation it
will allow `spec.wake.settleSeconds` (0 through 5, default 3) for
the HDMI link to settle before requesting TV power and the display.
A receiver already on the intended input needs no settling delay.
A lost connection will interrupt settling until a fresh match.
A missing confirmation will hold the TV wake for at most eight seconds
from the wake decision, including any settling time. The TV may itself
be needed to establish a signal.

A second rise while waiting will share the wake. Turning the room off,
losing both activity flags, a new owner, a new binding, a watch gap or
a superseding command will retire the wait. A manual move away after
confirmation will win. The operator will check ownership again before
writing and never replay a delayed wake on startup.

## Alternatives and proof

Delaying the CEC handler would also delay replies the TV requests
during startup. The Display deliberately hides brief disconnects.
Reading receiver setup pages repeatedly would add traffic to a slow
service without proving what the screen shows. The existing equipment
reports let the room choose an order without changing the drivers.

Use a fake clock and the in-memory API to check timing, cancellation,
conflicts, adoption and the default path. During a drill, compare
cold starts with the same player, receiver and TV in both orders.
Record what the screen shows, the time to a usable picture and any
competing source. A CEC transmission alone cannot prove the result.
