# 13, A failure costs minutes and not the night

Proposed on 2026-12-22. Nothing is built.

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
- **A promotion `Job` that reaches its limit of one hour leaves the
  rest** of the night in the outbox until a new frame arrives.
- **The mount tracks and PHD2 guides for as long as the reservation
  lasts**, although no target has work left.

[Plan 11](11-the-scheduler-chooses-by-the-sun-the-moon-and-the-work-left.md)
wants to choose again after every frame. It can't while a failure
sleeps inside one target's loop. So this plan comes first.

## The design

### Three kinds of failure

- **Only an edit can fix it**: no such filter, no such train, a setting
  that the camera doesn't have or whose range the value is outside. The
  reservation skips the target until the spec changes, as today.
- **The target failed, and may work later**: centering, guiding, an
  exposure, or a slew. The runner releases the target with a time to
  retry, and chooses again at once.
- **Something every target needs is down**: the INDI server, the worker,
  the solver, the outbox's space. The runner waits for that thing and
  charges no target.

`status.failed` gets two fields. `count` is how many times in a row this
reservation failed on the target, and `retryAfter` is when it may try
again. The wait is 5 minutes after the first failure and doubles to a
limit of 40. A counted frame clears the record, and so does an edit of
the spec. With no `retryAfter`, only an edit makes the target eligible.
Both fields are in the status, so an operator that restarts waits the
same time.

The runner tries an exposure or a guide start three times in a row on
one target before it counts that as a failure, because a single failure
often passes and a slew costs minutes. An idle runner wakes at the
earliest `retryAfter` or rise.

The `Imaging` condition keeps the reason of the failure, such as
`CenteringFailed`, and its message says when the operator tries again.

### Gain and offset where the driver has them

The package `indi` of `observatory-operator` gets one function that
finds a camera's gain and one that finds its offset, in `CCD_GAIN` and
`CCD_OFFSET` or in `CCD_CONTROLS`. Both operators use them:
`Camera.spec.gain` has the same fault. A sequence that asks for a gain
that the camera has nowhere fails before the claim, with the reason
`NoSetting`.

### Before and after each frame

- Before an exposure, the runner checks that the mount is unparked and
  tracking. When it isn't, the runner aims again, because something
  moved the mount.
- When the exposure ends, it checks again. A frame during which the
  mount stopped tracking or parked doesn't count. It stays in the
  outbox, the operator promotes it like any other, and the catalog says
  `tracked: false`, so it is there for a person to judge.
- When guiding was lost for more than 5 minutes, or PHD2 chose a star
  again after losing one, the runner centers again before the next
  frame.

### An idle telescope stops

When no target can be imaged, and the next one is more than 10 minutes
away or unknown, the runner stops the guider and turns tracking off. The
next slew turns it on again. The mount isn't parked, because parking
belongs to `observatory-operator`'s procedures.

### One count of pending frames

`status.outboxes` and `status.sequences` count the same frames by
different rules today. The outbox becomes the only record:

- The promotion report lists the frames that it left, with the settings
  of each, and the operator sets each sequence's `pending` from that
  list, plus the frames that the runner counted after the `Job`
  started. A frame that no longer exists isn't pending.
- A frame belongs to a sequence by its frame ID. The operator writes
  the sequence's settings beside the frame's ID in the catalog line,
  as what was asked for, next to what the header says. A header that
  lacks `OFFSET` then still counts.
- A `Job` that ended at its limit after it promoted something is
  followed by another at once. Any other failure is retried after 10
  minutes, and the wait doubles to a limit of 2 hours.

A new field on a catalog line is an addition, so the rules in
`AGENTS.md` for the catalog hold: no field changes its meaning, and no
line is written again.

## Set aside

- **Retry forever on the same target, more slowly.** The target that
  fails is the one that is least likely to work, and the sky has others.
- **Park the mount when the telescope is idle.** A roof that depends on
  it is the owner's procedure, and `observatory-operator` runs those.
- **Throw away a frame that the mount didn't track.** The operator never
  deletes a frame of a person's target.

## Proof

Each item of "The problem" has a unit test that fails today, in a
`synctest` bubble, over a whole night of the fake clock. A drill on the
`lab` fleet takes the solver away for ten minutes in the middle of a
session on the simulators, and gives one of three targets a filter that
doesn't exist and another a field with no guide star.
