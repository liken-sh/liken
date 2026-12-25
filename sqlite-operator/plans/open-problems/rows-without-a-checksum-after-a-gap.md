# Rows without a checksum after a gap in the log

Open design question, recorded on 2026-12-25. A rule that answers it was
built and taken out again, because it gave wrong rows. Do not build it
again without an answer to each case below.

## The problem

One damaged frame in the log hides every later commit from SQLite. `Open`
and `Salvage` read the frames after it. A row that has a checksum comes
back as it was. The last edits have none yet, because the agent adds it
about a second after an edit, and often no peer has them. When a
number proves that synced edits are missing, they come back as doubtful:
any whole version of the row wins over them, also an older
one, and `liken_lost` then has their contents.

Such an edit can look proven. In a file from a drill, frame 67 of 132 was
damaged, and each later frame fitted its checksum. A row without a
checksum and an older deletion with one had the same key. The deletion
won, although the page of the row and the page of its version were both
in one later commit.

## The rule that did not hold

A frame has a whole page. So two pages that were both written after the
damage should be of one moment, and a row and its version on such pages
should belong together. With that rule, all 3026 rows of the file from
the drill came back whole. In 500 random damaged logs, 31,462 rows were
whole without a checksum, and none was wrong. Six cases still gave a wrong
row as a whole one, which then wins over the right row of a peer:

1. **A page that is free since the same commit.** A transaction deletes
   most rows and then edits one that stays. SQLite also writes the page
   that the transaction freed, and it sorts the pages of a commit by
   number. So the old page can be the last one with the key.
2. **The same with the damage inside that commit.** The page where the row
   is now is the damaged one, and the free page is the only one left.
3. **An index that looks like its table.** A table `WITHOUT ROWID` and its
   index can have equally many columns. A row whose two values are equal
   gives the page of the index a checksum that fits.
4. **Commits that SQLite never showed.** A process was killed during a
   large commit, and the next commit went over its first frames. The rest
   is behind it, with the same salts.
5. **Another table with the same rows.** A checksum has the contents of a
   row in it, and not the page. So a page of one table passes for a page
   of the other.
6. **Damage that hides where the newest commit ends.** A power cut left
   several commits behind a gap, a program wrote before `Open`, and a
   later commit was killed or damaged. The earlier commits then look like
   the next ones. Their numbers are possible, and their times do not
   decide it, because a row that is edited often has a time ahead of the
   clock.

The first five have a fix. For the sixth, everything that would tell the
two lines of commits apart was in the frames that are gone.

## What the store does

These rows come back only when a number proves that synced edits are
missing, and then as doubtful. Otherwise `Open` and `Salvage` only count
them. The tests for all six cases are in `store/earlier_commits_test.go`, and
`store/whole_rows_test.go` makes random damaged logs. Both fail when a row
without a checksum comes back as a whole one that is wrong.

## What could solve it

The proof has to be in the row before the damage happens. A checksum that
the trigger writes with each edit would do that. Plan 09 makes the
triggers append only, and could add one.
