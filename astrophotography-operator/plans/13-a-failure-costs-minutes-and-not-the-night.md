# 13, A failure costs minutes and not the night

Proposed on 2026-12-22, and revised the same day after a second reader
checked it against the code and the sources of INDI and PHD2. Nothing is
built.

## The problem

A review of the operator on 2026-12-22, at `8cfe3a02e`, found that an
ordinary bad hour can cost the rest of a night. Unit tests reproduced
each of these:

- **A short cloud rules out every target.** A centering that fails
  writes `status.failed`, and the reservation skips that target until a
  person edits its spec. With three targets and ten minutes of cloud,
  the runner went through all three. Five hours later it had taken no
  frame.
- **One target can hold the telescope until dawn.** The runner retries a
  target whose camera refuses a setting, whose field has no guide star,
  or whose camera never comes up, and never tries another one.
- **`gain` fails on common cameras.** From INDI's source, the ZWO,
  Player One, and ToupTek drivers have no `CCD_GAIN`. They put the gain
  in `CCD_CONTROLS`. The runner waits for a property that never comes.
- **Frames count while the mount isn't tracking**, when the telescope
  has no `Guider` to notice.
- **Guiding that comes back after an hour resumes on whatever star it
  finds**, with no new centering, although the field has drifted.
- **Frames that were lost before promotion stay pending forever**, so
  the target neither finishes nor takes replacements. The same happens
  when a driver doesn't write a setting, such as `OFFSET`, to the
  frame's header.
- **A promotion `Job` that reaches its time limit leaves the rest** of
  the night in the outbox until a new frame arrives. The limit was one
  hour at the review and is two since `53c439c20`.
- **The mount tracks and PHD2 guides for as long as the reservation
  lasts**, although no target has work left.

[Plan 11](11-the-scheduler-chooses-by-the-sun-the-moon-and-the-work-left.md)
wants to choose again after every frame. It can't while a failure
sleeps inside one target's loop. So this plan comes first.

## The design

### Before the claim

Some failures are known before the telescope moves: a filter that the
wheel doesn't have, a train with no camera, a setting that the camera
lacks or whose range the value is outside. The runner checks these when
it chooses, and doesn't claim the target. The `Imaging` condition names
the reason, and nothing is recorded as a failure. The check runs again
at each choice, so an edit of the `FilterWheel` or the `Camera` cures it
as well as an edit of the target does.

The check covers each sequence. A sequence that can't run doesn't stop
the others.

### A failure of the target, or of something shared

| What failed | Whose failure |
|---|---|
| Centering or guiding | The target's. When two targets fail in a row, the sky's |
| A slew whose coordinates the mount refused | The target's |
| Any other failure of the mount: a timeout, an unpark, tracking | Shared |
| A setting that the camera refused | That sequence's |
| An exposure that ended in `Alert` or never ended | Every target's on that camera |
| The INDI server, the outbox pod, a full outbox | Shared |
| The solver | None: see below |

- **A target's failure** releases it with a time to retry, and the
  runner chooses again at once.
- **A shared failure** charges no target. The runner waits for the thing
  that failed, and tries again after 10 seconds, with a wait that
  doubles to 5 minutes. It releases its claim after 10 minutes, so a
  reservation on another telescope can take the target.
- **A solver that is down** isn't a reason to lose the night. The runner
  waits 10 minutes for it, then images the target where the slew left
  it, as it does today, and centers once the solver is back.

### The retry

`status.failures` replaces `status.failed`. It is a list with one entry
for each reservation, because two telescopes can work on one target and
one can fail where the other doesn't. An entry has the reason, the
sequence when the failure is a sequence's, the `count` of failures in a
row, and `retryAfter`.

- The wait is 5 minutes after the first failure, and doubles to a limit
  of 40.
- **When nothing but retries is left, the runner tries one every 5
  minutes**, the one that has waited longest. After a long cloud, every
  target is waiting, and the sky may be clear.
- **A counted frame clears every failure of centering and guiding** that
  the reservation has recorded, on every target, because the sky works
  again. An edit of the spec clears the target's own.
- Before a failure of guiding or of an exposure counts, the runner tries
  three times or for 5 minutes, whichever ends first, because a single
  failure often passes and a slew costs minutes.

The record is in the status, so an operator that restarts waits the same
time. An idle runner wakes at the earliest `retryAfter` or rise. The
`Imaging` condition keeps the reason, such as `CenteringFailed`, and its
message says when the operator tries again.

### Take the sequence that fits

A sequence of 20-minute frames that no longer fits before the target
sets must not block one of 10-second frames after it. The runner takes
the first sequence with work left whose next frame ends in time. One
check serves the horizon, the meridian limit, and the end of the
reservation.

### Gain and offset where the driver has them

The package `indi` of `observatory-operator` gets one function that
finds a camera's gain and one that finds its offset. The drivers of ZWO,
Player One, and SVBONY have both in `CCD_CONTROLS`, ToupTek's has the
gain there and a `CCD_OFFSET`, and Atik's has `CONTROL_GAIN` and
`CONTROL_OFFSET`. Both operators use the functions, because
`Camera.spec.gain` has the same fault.

### A frame that the mount didn't track

- Before an exposure, the runner checks that the mount is unparked and
  tracking. When it isn't, the runner aims again. When the mount stopped
  at its meridian limit, the runner doesn't fight
  `observatory-operator`: it flips ([plan
  14](14-flip-at-the-meridian.md)) or releases the target.
- During the exposure, the runner watches the mount's tracking and park
  state. A look at the end would miss a stop and a restart. A mount that
  reports no tracking state counts as tracking.
- A frame during which the mount stopped doesn't count toward its
  sequence. The operator promotes it like any other, and its catalog
  line says `tracked: false`, so a person can judge it. After an
  operator restart in the middle of a frame, nobody watched, and the
  line leaves `tracked` out.
- When guiding was lost for more than 5 minutes, or PHD2 chose a star
  again after losing one, the runner centers again before the next
  frame.

### An idle telescope stops

When no target can be imaged, and the next one is more than 10 minutes
away or unknown, the runner stops the guider and then turns tracking
off. It does this once, when it becomes idle, and never while the mount
is moving, so it doesn't fight a person who uses the mount from KStars.
The next slew turns tracking on again. The mount isn't parked, because
parking belongs to `observatory-operator`'s procedures.

### One count of pending frames

`status.outboxes` and `status.sequences` count the same frames by
different rules today.

- **The outbox's entry is the record.** It has its pending frames for
  each group of settings, and a sequence's `pending` is the sum over the
  outboxes. A promotion `Job` reads one outbox, so its report can replace
  that outbox's groups and touches no other's.
- **The report has totals for each group, and no list of frames.** A
  termination message holds 4,096 bytes.
- **The `Job` stops itself** some minutes before its deadline and
  reports. Today a `Job` that Kubernetes stops leaves no report. When it
  promoted something and left something, the operator starts another at
  once. Any other failure is retried after 10 minutes, and the wait
  doubles to a limit of 2 hours.
- **A frame says what was asked for.** The runner writes the requested
  settings as a FITS card beside `FRAMEID`, and the `Job` copies them
  into the catalog line. A frame counts by those first. A frame without
  them, which every older frame is, counts by its header as today. So a
  driver that writes no `OFFSET` no longer keeps a frame from counting.

The new fields on a catalog line are additions, so the rules in
`AGENTS.md` for the catalog hold: no field changes its meaning, and no
line is written again.

## Set aside

- **Retry forever on the same target, more slowly.** The target that
  fails is the one that is least likely to work, and the sky has others.
- **Park the mount when the telescope is idle.** A roof that depends on
  it is the owner's procedure, and `observatory-operator` runs those.
- **Throw away a frame that the mount didn't track.** The operator never
  deletes a frame of a person's target.
- **Record the sequence's index in the frame.** An edit of the list
  gives the index another meaning.

## Proof

Each item of "The problem" has a unit test that fails today, in a
`synctest` bubble, over a whole night of the fake clock. A drill on the
`lab` fleet takes the solver away for ten minutes in the middle of a
session on the simulators, and gives one of three targets a filter that
doesn't exist and another a field with no guide star.
