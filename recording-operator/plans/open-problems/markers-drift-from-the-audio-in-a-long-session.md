# Markers drift from the audio in a long session

Open bug, recorded on 2026-12-22. A temporary test reproduced it on that
day. With a sound card that runs 100 ppm fast, a marker two hours into a
session was 34,560 frames away from the audio that it names, which is
0.72 seconds at 48 kHz.

`recorder archive` turns the time of each marker into an offset in the
audio. It multiplies the time since `startedAt` by the session's nominal
sample rate (`src/summary.rs`). The crystal of a sound card never runs at
exactly that rate, so the error grows with the length of the session.

## What a fix needs

The real rate follows from the number of frames and the time at which the
last one was played. `position.json` in the outbox has both, but the first
run of the archive deletes it. Markers can change after that, and a later
run has only `session.yaml`. If only the first run corrected the offsets,
the next one would move the existing markers back.

So `session.yaml` needs the time of the last frame, such as an optional
`endedAt`. A session that was archived without it keeps the nominal rate.
A rate that is more than 800 ppm from the nominal one means that a clock
was changed during the session, and the nominal rate is then the better
guess. `src/clock.rs` explains that limit.
