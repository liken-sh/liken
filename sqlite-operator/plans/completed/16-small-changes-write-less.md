# 16, Small changes write less

Proposed and built on 2026-12-26.

## The problem

A program that changes one small row every second, such as the recorder of a
film's position, writes about 36 KiB to the disk of every node with a copy, for
a few bytes of news. Measured on a home cluster during a film: 36.4 KiB for each
row on each of five followers. A test with two stores, the tables of
`library-operator`'s watch history, 4,700 rows, and a sync after each edit gave
36.5 KiB, so the test stands for the cluster.

SQLite writes whole pages to its log. One edit changes a page in each of these:
the table, each index with a changed column, the versions, their index by
counter, their index by leaf, and `liken_state`. Three things make it more than
it has to be:

- One second after the last edit, a copy commits once more. On the node that
  made the edit, this gives the row its checksum. On a follower, every row has
  one already, and the commit only writes `held_through`, what the other copies
  confirmed.
- A merge sets every column of a row, so SQLite writes the entry of each index
  again, also where no column of the index changed.
- A page is 4 KiB, the default of SQLite, whatever is in it.

The program must not write less often. How often a program commits is its own
decision, and every other copy shows the row within a second.

## The design

**A new `held_through` waits up to ten seconds** when every row has its
checksum. The next merge writes it too, so a follower that gets a row every
second makes no extra commit. A file with an older number is safe: the copy
reads some rows again.

**A merge leaves out the indexed columns that did not change.** The store
reads the row that it replaces and sets the other columns.

**A `Database` can state the size of its pages**, as `spec.pageSize`: 1024,
2048, or 4096, which stays the default. Small pages suit a small database with
frequent small edits. A large one that programs mostly read is better with
4096. A page never gets larger than a block of the disk, because the repair of a
damaged file depends on that.

A new file gets the stated size. SQLite cannot change the pages of a file that a
program has open, so a file that exists gets it at an open without a pod. That is
after its machine started, or when the last pod on the node is gone, for which the
agent opens the copy again. The agent has the lock on the copy meanwhile, and a
mount waits:

1. The agent opens the file as today, with its log, its check, and its schema.
2. When the size differs, it moves the whole log into the database. It makes a
   second file in a subdirectory, in the same way as a new copy, and copies every
   table into it, those of the agent too, in one transaction. The second file knows
   its own inode.
3. It checks the second file, syncs it, renames it over the first, and syncs the
   directory. A power cut leaves the old file or the new one, and each has every
   commit.
4. It opens the new file. The contents are the same, so the copy keeps what it
   knew about them, and does not fill again.

When the disk has no room for the second file, or another connection has the
file open, the copy goes on with the old size, and an `Event` says why. The agent
tries again after the next pod. The status of the `DatabaseCopy` has the size that
the file has.

An agent of an earlier release cannot repair a file with other pages. Without
`pageSize` in the `Database`, the agent writes the file again with 4096. So a person
who wants to go back does that first, and the manual says so.

`library-operator` states 1024 for the watch history, and nothing for the
catalog.

## What was set aside

- **Fewer commits.** Programs would show older values elsewhere.
- **A later checksum for a new edit.** Until it has one, damage to the row goes
  unnoticed. Ten seconds instead of one would save less than two pages for each
  edit, on one node.
- **No sync on a copy that does not have to last.** SQLite's log only grows
  between two checkpoints, so the kernel still writes every page of it.
- **`VACUUM INTO` for the second file.** It puts the tables at other pages than
  a new copy has them. The repair of a damaged first page finds the tables because each
  copy has them at the same pages.
- **`VACUUM` in place.** It needs a journal beside the file. After a power cut,
  the code that reads the file and the log without SQLite would have to know the
  journal too.
- **Pages of 512 bytes.** The entries of the indexes would need overflow pages.

## How it will be proved

- The test with two stores becomes a test that fails when one edit writes more
  pages to the log than now.
- Each test that damages a file, or cuts the power, runs with pages of 1024
  bytes too. So does each deep check of `store/`.
- A power cut at every step of the conversion leaves a file with every row.
- On a testbed and then on a home cluster: every row of the watch history is the
  same before and after, and the bytes for each saved position are measured
  during a film.

| Prototype, each with those above it | KiB for each edit and copy |
|---|---|
| Today | 36.5 |
| The commit after each edit waits ten seconds, on every copy | 32.8 |
| Unchanged indexed columns are left out | 30.8 |
| Pages of 1024 bytes | 11.1 |

A synthetic read that joins the whole history took 12% longer with the small
pages, 91 ms instead of 81. A read of one row took the same time.

## What was measured

The test with two stores ran again with the finished code and a real history of 4,700
rows. The first column is a follower. The second is the node that makes the edits,
where the program's own commit comes on top of the seal.

| | Follower, KiB for each edit | The node of the program |
|---|---|---|
| Pages of 4096 bytes | 29.6 | 40.7 |
| Pages of 1024 bytes | 11.4 | 16.7 |

The agent wrote a file of 14 MB again with 1024 bytes in 2.6 seconds.

The tests with small pages found two faults of the repair. A log that starts
with zeros gave salts of zero, so the repair ignored the commits after it. This one
was there before, and needed two lost blocks with 4096 bytes. The other was new: in a
file with neither header and mostly large values, the pages seemed to have 4096 bytes.

On a home cluster with seven copies, a film ran for five minutes on 2026-12-26. Each of
the six followers wrote 10.9 to 11.6 KiB a second, where 36.4 were measured before. On
the node of the recorder, the agent and the recorder wrote 12.0 together. A reader on
another node saw a new position in 143 of 149 reads, one second apart. Every row of the
history was the same before and after the change of the pages. Five copies changed when
the new release replaced their pods, and two when nobody had them mounted for a moment.
