# The log grows beside a program that writes faster than the disk

Open bug, recorded on 2026-12-25. CI found it on the same day, and a test on a
simulated slow disk reproduced it. No edit is at risk, but the log can fill the
disk.

The agent empties a log of more than 64 MiB with `EmptyLog` in
`store/empty_log.go`. It syncs the database first, while the programs go on, and
then takes the write lock and syncs the rest. It gives up when the first sync
took longer than a commit may wait: 200 ms up to 512 MiB, and at most 2 s. Beside
a program that writes without a pause and faster than the disk, each sync leaves
more for the next one, so no try succeeds, and the log grows for as long as the
program writes.

## Evidence

The writer had transactions of 8 MB without a pause, beside three readers that
overlap, with 2 CPUs and the race detector:

| Simulated disk | The log |
|---|---|
| No slow sync | 7 to 15 MiB at each try |
| 200 ms for each sync | Emptied only over 512 MiB, at 526 to 590 MiB |
| 100 ms for each sync, and 100 MB/s | Never emptied, 3,271 MiB after 30 seconds |

In the last run, the syncs of one try took 0.28, 0.95, 2.8, and 8.1 s.

A program with a pace is not affected. 380,000 rows at 5,000 rows per 10 s, about
1.8 MB of log per second, had a log of at most 640 MiB on a disk with 500 ms for
each sync, and 110 MiB with 100 ms.

## The reproduction

`TestOverlappingReadsDoNotKeepTheLog`, with no pause between the large
transactions, failed on a CI runner:

```
storegate_test.go:150: the log was emptied 1 times, and has 1914 MiB
```

The test in the tree has a pause of 500 ms, because a failing test cannot land
on `main`.

## What a fix has to decide

How long a commit may wait when the disk is slower than the programs. Without a
longer wait, nothing slows the programs down, and the disk fills. The possible
remedies:

- Leave out the sync under the lock when no page was moved since the last sync
  began. That helps a program with pauses.
- Over 512 MiB, take the lock whatever the first sync took, and let a commit wait
  for up to 4 s, with turns for the programs between the waits. The manual
  recommends a busy timeout of 10 s, so a program gets its turn before that.
