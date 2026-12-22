# A Job can move a frame that another Job is archiving

Open bug, recorded on 2026-12-22. A unit test reproduced it on
2026-12-22.

When a target's archive is on the outbox's own claim, its promotion
`Job` must tell new frames from archived ones. It looks for new frames
at `<Camera>/<Reservation>/<Target>/`, and an `archive.format` can put
an archived frame at a path of the same form. `ofArchive` in
`promote/sameclaim.go` skips the first directory of `archive.path`.
When `archive.path` is empty, which is the default, or starts with the
name of a `Camera`, that directory also holds new frames. The `Job`
then skips only a file that a catalog in the claim records.

A `Job` that copies a frame from another outbox claim gives the frame
its archived name first and appends the catalog line after that, in
`copy` in `promote/promote.go`. A `Job` that lists the claim between
the two steps finds an archived frame with no line, and takes it for a
new frame of its own target.

An example: `m42` and `m42-ha` share an archive claim with an empty
`archive.path`. The format of `m42-ha` is `{object}/{filter}/m42/{n}`.
The telescope of `m42` uses the archive claim as its outbox, and the
telescope of `m42-ha` has an outbox claim of its own. The `Job` of
`m42` moves the frame of `m42-ha` to a new name and records it in the
catalog of `m42`, where it can count toward a sequence of `m42`. The
catalog of `m42-ha` then records a path that has no file.

The bytes are not lost. When the file is gone before the second `Job`
deletes its outbox frame, `delete` keeps that frame, and the next `Job`
copies it again. When the move comes after the delete, the only copy is
the one under the new name.

## Evidence

- `promote/promote.go`, `copy`: calls `place`, and then `record`.
- `promote/sameclaim.go`, `ofArchive`: returns false when
  `archive.path` is empty or starts with the name of a `Camera`.
- `promote/sameclaim.go`, `holds`: can find only a frame that has a
  catalog line.
- The operator runs one `Job` at a time for each outbox claim, so two
  `Job`s with two outbox claims can write one archive claim at the same
  time.

## The reproduction

A test in `promote/` gives two runs one archive directory and an empty
`Path`. The run of `m42-ha` has an outbox of its own, with one frame at
`west-main/west-tonight/m42-ha/M42/Ha/m42/one.fits`. The run of `m42`
has `SameClaim`, so the archive is its outbox. The `after` hook of the
first run starts the second run at `stepPlaced`. The test then wants
the frame at the path that the catalog of `m42-ha` records. It failed
with:

```
the catalog of m42-ha records M42/Ha/m42/one.fits, and the claim holds ["catalog/m42-ha.jsonl" "catalog/m42.jsonl" "one.fits"]
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

May an archive share its first directory with the outbox's cameras?

- Refuse it. An archive on the outbox's own claim then needs an
  `archive.path` whose first directory is not the name of a `Camera`.
  The rule needs a condition on the target, because the CRD's
  validation cannot see which claim is the outbox. It also breaks a
  target that uses the default path on its outbox claim today.
- Keep it, and append the line before the rename in `copy` too, as
  `rename` does. A crash between the two steps then leaves a line for a
  frame that is not in the archive yet, and the counts include it until
  the next `Job`.
- Keep it, and run one `Job` at a time for each archive claim as well
  as for each outbox claim. Two telescopes then wait for each other's
  copies.
