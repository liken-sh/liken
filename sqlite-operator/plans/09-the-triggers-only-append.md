# 09, The triggers only append

Proposed on 2026-12-24. Nothing is built. A prototype of the triggers
was measured, and its numbers are below. The agent's part has no
prototype.

## The problem

The triggers of a table write the complete version of a row in the
program's transaction: they look up the old version, extend its history,
and change up to three trees. [Plan 02](completed/02-the-sqlite-store.md)
has the reasons.

A program that commits single rows with prepared statements and
`synchronous = FULL` hardly notices: 1.04 to 1.13 times a plain table. Two
kinds of programs do notice:

- One that changes many rows in one transaction. An insert takes 3.2 times
  as long as in a plain table, and an update 17 times. That is 10.0 and 7.0
  µs for each row.
- One that compiles its statement for each commit. SQLite compiles the
  triggers with it, which takes 71 µs for an insert.

## The design

Each replicated table will get a log table, `liken_log_<table>`, with the
change counter as its row ID, the time, and the columns of the key. A
trigger will raise the counter and append one line. It will not read or
write the shadow table.

The agent will fold the log into the shadow table. For each line, in the
order of the counter, it computes the version that `replica.Next` returns,
as the triggers do now. Whether the row is deleted comes from the table at
that moment. Then it deletes the line. The seal reads each of these rows
anyway, so it will do both in one step.

Three rules keep what plan 02 promises:

1. Every transaction of the store that reads or writes versions folds the
   whole log first. A merge would otherwise compare a row of a peer with a
   version that is older than the program's last edit, and overwrite that
   edit.
2. A read that cannot write, such as a stream's, sees the log and takes the
   counter only up to the last folded line.
3. The number of lines must equal the edits since the last fold. The counter
   is the row ID, so a missing line is a gap. This replaces `liken_edits`
   and `sealed_edits`.

The messages between nodes will not change, because the versions do not.

## What the prototype measured

The program's side only, as a multiple of a plain table with the same
schema. The prototype has the triggers and the log, and no agent folds it.

| What | Now | With the log |
| --- | --- | --- |
| Insert of many rows in one transaction | 3.2 | 1.5 (quartiles 1.2 to 1.9) |
| Update of many rows in one transaction | 17 | 3.8 to 4.3 |
| One commit with `FULL`, compiled each time: insert | 1.2 to 1.6 | 1.18 |
| The same: update | 2.0 to 2.4 | 1.23 |
| One commit with `NORMAL`, compiled each time: insert | 5.5 | 2.2 |
| The same: update | 16.7 | 3.1 |
| The same: delete | 6.3 | 2.1 |

After these measurements, the update trigger began to look up the version of
a row that does not change, because the same contents end a doubt. A trigger
that reads the shadow table and writes it needs a temporary table. In the
benchmark of [plan 06](completed/06-the-cost-of-a-write.md), that takes a bulk
update from 10 to 13 µs per row to 14 to 18, about 4 µs more. A trigger that
only appends would still look up the version of an unchanged row, but it does
not write the shadow table, so SQLite needs no temporary table for it.

The time to compile an insert falls from 71 to about 25 µs, an update from
71 to 27, and a delete from 53 to 13.

The conditions: a laptop with an Intel Core Ultra 7 165H on mains power, the
program alone on one CPU, SQLite 3.46.1 of the system, up to 21 rounds for
each cell, and medians. Other work ran on other CPUs, with a load between
0.1 and 10. The files of the `NORMAL` and bulk rows were on tmpfs. Those of
the `FULL` rows were on an NVMe disk.

## The price

- **The work moves, and does not go away.** The agent will look up and write
  each version, while it holds the write lock. A program that commits at
  that moment waits. This part was not measured, and it decides whether the
  design is worth it.
- **A line for each edit.** A program that changes one row 10,000 times
  between two folds makes 10,000 lines. Now it changes one version. While
  the agent is stopped, the log grows without a limit.
- **The version is not there at commit.** A program can read `liken_seq` and
  `liken_dead` of a row now, in its own transaction. It would have to read
  the log too.
- **A damaged file gives back less.** `Salvage` takes an unsealed edit when
  the table and the shadow table agree. With a log, an unsent edit has only
  a key and a time, and nothing that its contents must agree with.

## What it has to prove

Everything that plan 02 proved for the present triggers, on the same tests:

- The model test against `replica.Next`, with a fold after every step, after
  random steps, and only at the end. All three must give the same versions.
- The histories of the simulator, with merges between an edit and its fold.
- A power cut and a kill at each step of a fold.
- One flipped bit in each column and each page of the log. No edit may be
  called durable while a line is missing.
- `Salvage` of files with damaged pages in the log, next to the table of
  plan 02 for the present format.
- SQLite 3.24 to the newest, in C and in Go.
- The time that the agent holds the write lock for a fold of 512 rows, and
  how many commits of a program then take 1 ms or longer. Now it is 0.9 %
  with `FULL` and 1.3 % with `NORMAL`, and 0.5 % without an agent.

When the last number gets worse, stop there: programs with single commits are
the common ones, and they would pay for the bulk ones.

## Moving an existing file

This is the format 2. The move should not have to touch the rows: the
versions keep their form, and an unsealed one counts as folded. `Open` would
make the log tables, replace the triggers, and write the new format in one
transaction, which is the work of a schema change. Programs compile their
statements again and need nothing else. The nodes can move one by one. Nobody
has built or measured this.

Three things do get harder once other people have data:

- An earlier release refuses the format 2. A way back needs a step that folds
  the log, puts the old triggers back, and writes the format 1.
- `Salvage` has to read both formats, because a damaged file of the format 1
  can wait on a node for 30 days.
- A program that reads the shadow tables has to change.

So this is not urgent. The cost of waiting is code for two formats, and not
a copy of anybody's data.

## Set aside

- **An update of the shadow table instead of an upsert, one index less, or
  shorter expressions.** None of these came near the log in the same
  measurement.
- **A log that the program writes in a file of its own.** SQLite would then
  not commit the edit and its line together.
