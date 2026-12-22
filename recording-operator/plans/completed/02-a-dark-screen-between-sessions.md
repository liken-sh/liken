# 02, A dark screen between sessions

Proposed and built on 2026-12-21. The tests cover each case below. A drill
on a laptop ran on the same day, with the default `darkAfter`. The screen was
lit nine and a half minutes after its pod started, and every pixel was black
at ten minutes and a quarter. A press of the space bar on the black screen
started a session. The first picture after it, the full Ready page, was there
within 0.2 seconds, and Recording followed after about four seconds. The next
press ended the session, and it was archived.

## The problem

The Ready screen of [plan 01](01-a-screen-with-a-space-bar.md) is on for
days, in a room where people do other things. It lights that room, and it
says nothing new.

## The design

When the screen has shown Ready for a while with nothing else to say, every
pixel becomes black. There is no hint and no cursor. The time is
`spec.screen.darkAfter` of the `Recorder`, a duration with the syntax of
`maxDuration`. It defaults to `10m`, and `0s` means never.

```yaml
  screen:
    resourceClaimTemplateName: practice-screen
    darkAfter: 10m
```

The screen is never dark in these cases, and a dark screen lights up at once
when one of them begins, whoever caused it:

- a session is starting, recording, interrupted, or stopping;
- the last session is being saved, or its save failed;
- the state is Unknown;
- there is a message to show.

The first picture is the whole page, without a fade. When the last of these
is over, the time starts again from the beginning. It also does so when the
pod restarts, because `control` keeps it only in memory. A restart is rare,
and it costs some minutes of light.

### One key does one thing

The space bar does the same on a dark screen as on a lit one: one press
starts a recording. We considered a first press that only wakes the screen,
as on a phone. Somebody who presses once and starts to play, with their eyes
on the instrument, would then lose the take. A recording that nobody wanted
can be deleted, and a take that wasn't recorded is gone. Another key that
only wakes the screen would have to be explained to everyone in the room, so
there is none.

Plan 01 demands that a press without an effect is visible. So a press lights
the screen before the API server has answered, and the screen stays lit until
the result is there. If the `Recording` can't be created, the message about
it follows.

### `control` decides

`control` knows the state, the settings, and the press, so it decides. It
sends `"dark": true` in a `ready` line of `GET /screen`, and `studio-screen`
draws black. The rest of the line is still the full picture.

We considered a new state, `dark`. A screen of an older version would show it
as Unknown. It ignores a field that it doesn't know, and shows Ready. A newer
screen with an older `control` never gets the field and stays lit. So when the
versions differ during an update, the screen is lit in both cases.

`studio-screen` shows Unknown when the stream ends or is silent, also from
black. It ends itself when its window is out of date, as before, and a dark
window that is up to date counts as healthy.

The time is a deadline. `control` sets a timer for it and doesn't look at the
clock again and again. An edit of `darkAfter` arrives through the watch and
applies to the time that has already passed, without a restart of the pod.

## How we'll prove it

The tests of `control` take a dark screen through each way back to lit, and
check that each case above keeps it lit. The tests of the screen check that
every pixel is black, that the first picture afterward is the same as on a
screen that was never dark, and that a dark window outlives the grace period
of plan 01 while one that hangs doesn't.

## What stays open

Black pixels leave the backlight of a laptop's panel on, so a dark room still
has a faint glow. To switch the panel off is work for `display-operator`,
which owns the monitor.
