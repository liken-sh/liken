# 01, The replication logic

Proposed and built on 2026-12-24.

[The design](../00-design.md) says how the copies of a database agree.
This plan covers the package that decides it, `replica/`, and the
simulator that checks the decisions, `replica/simulate/`. The SQLite
store, the network, and the agent are other plans.

## The contracts

**`replica.Store`** is one copy on a disk. `View` reads one consistent
state, `Update` excludes every other writer, and `Sync` returns when
every commit is on the disk. `store/` implements it on SQLite, and the
simulator in memory.

**`replica.Copy`** is the logic. Each method is an event: a new site,
the list of peers, a commit of a program, a link that opens or closes,
a message, a dropped message, a request for a comparison, a timer, a
wait, or a scrub. An event takes the time as an argument and returns an
`Output`: messages, answers to programs, comparisons that finished,
alerts, and whether the change counter moved. `Deadline` says when the
next timer is due. A copy with nothing to do has none.

**What the caller owes.** It calls one method at a time. It sends the
messages only after the method returns, because the sync is at the end
of the event. It reports a message that it could not send with
`Overflowed`. It calls `NewSite` before a program can open a file that
might have gone back in time, and after the alert `WentBack`. After an
error it opens the store again.

**A message** is at most 1 MiB and 64 KiB, and about 128 KiB when no row
is larger than that. The first one on a link has the protocol version and
the reserved field for deletes that were forgotten. Each message is
marked for the ordinary lane or the bulk lane, and the two can overtake
each other. Every length has a limit, and a message that breaks one is
an error and changes nothing.

**A comparison that is complete** means that the peer has every row and
every lost record that this copy had when the comparison began, and the
reverse for the peer's rows. A comparison that had to leave a row out
says so, and gives no credit.

## The decisions

**What a peer has is a claim with two sources.** A comparison proves
everything up to the counter at its begin. After that, an unbroken
stream of pushes with receipts extends the claim. When a message could
be missing or the peer refuses a row, the stream ends, and only a new
comparison starts another. So there is no list of rows for a peer that
is away, and a slow peer costs no memory.

**A receipt names its link and the life of the peer that wrote it.** A
receipt that arrives after the peer lost its disk would otherwise count
for the empty copy.

**The side that starts a comparison drives it.** It has one question
open at a time, and the peer answers from its store and keeps no state.
A lost or repeated question then does no harm. The rows may change on
both sides meanwhile, because a version is only ever replaced by a
greater one. The lost records are compared last, so that the record of a
row that was replaced during the comparison is part of it.

**The tree reads a leaf again when one of its rows changes.** Taking the
old checksum out and putting the new one in is less work. But then one
flipped bit in a stored checksum makes the tree wrong until the agent
restarts. A leaf of a copy with a million rows has about 15 rows.

**A damaged row that no peer has gets a new version, and the version
does not claim to have seen the damaged one.** Nobody knows the true
contents. If a peer that was away has them, they become a lost record. A
program that waited for the edit is told, because its write did not
survive as written.

**`SafeToRemove` counts other nodes, and a row of a third node makes it
false.** Only a comparison shows that a peer has such a row. A peer that
is away does not count.

## The simulator

A history is a list of steps for four nodes, three of them durable, with
`copies: 2`. The oracle knows what each program saw when it wrote, and
never reads the history inside a version. It has its own checksum, so a
fault in the one of the logic does not hide from it. A failure is reduced
to the few steps that it needs. The histories that found a fault are in
`replica/simulate/testdata/`, and every push replays them.

The kinds of faults are off in some histories and frequent in others.
With all of them in each history, one hides what two others do together.

**Planted bugs** go in with `go build -overlay`. A bug is a text of the
real source and its replacement, so the code that ships has no branch for
a test. A text that no longer occurs exactly once fails the test, so a
bug cannot go out of date without notice. The alternatives were a field
with the names of the active bugs, which adds a branch at each place, and
an interface at each place, which adds more.

A bug that needs more than about a thousand random histories is found by
its saved history instead. One bug, a push before the sync, is
hidden by the new site that a copy gets after each boot. Its test takes
that defence away, and also checks that nothing fails without it when
the sync is there.

## What the simulator found

Each of these was in the code or in the design, and was fixed:

- An edit on top of a merged row could make a run that ends before it
  starts, after the file went back in time with no notice. The design
  now starts another run.
- A peer's edit on top of an unsent local edit could lose here. The
  local edit was then only in that record, and the other peers did not
  get it before the counter that says they have it.
- A record that moved to an earlier day during a comparison could leave
  the day that was being compared, and was never sent.
- A third node could bring a greater version between a question for a
  row and its answer. The peer did not get that version, and the
  comparison said that it was complete.
- A copy whose clock was set back noticed a lost message only when the
  old time returned.
- A copy that noticed that a peer had restarted kept counting the old disk
  until the first answer on the new link.
- An edit whose bits flipped before any peer had it was reported as
  durable, and its program was not told.
- A program was not told of the damage when the agent restarted before the
  answer, because only memory knew of it. The copy now takes a new site
  together with the doubtful version.
- When a peer showed that the file had gone back in time, a crash before
  the agent took the new site lost the notice. The merge now takes it in
  its own transaction.

One false record stays. When an old image of the file comes back and
nobody notices, the copy can record its own older version as lost, although
the later one was built on it. Do not fix this by comparing the numbers of
the two versions. A program can have written on the old image with a number
that was used before, and then the same two versions are a real loss. The
file cannot tell the two cases apart. A rule for all numbers and a rule for
confirmed numbers only were both tried, and both hid such a loss. The tests
in `replica/old_image_test.go` show it.

## What was measured

- An empty copy got a million rows in 42 MB, 41 bytes for each row, and no
  message was over 160 KiB. The two copies in memory took 1.5 GB and 37
  seconds together.
- In a pair of copies with 20,000 rows, a comparison that found one
  different row took less than 64 KiB.
- A comparison finished with a write before each of its messages.
- `go test ./replica/...` took 53 seconds on four cores with an empty build
  cache. It builds one simulator for each planted bug.
- The fuzz test of the decoder ran 818,000 inputs with no panic.
- The simulator ran 200,000 random histories of the finished code with no
  failure. They have 4.1 million edits, 103 million messages, 11 million
  complete comparisons, 356,000 power cuts, and 73,000 flipped bits. About
  1.1 million histories ran in all, most of them on earlier versions. The
  last fault of the logic took 64,000 histories to find, so 200,000 is not
  much. The design asks for 10 million before the first release.

## What stays open

These follow from the design, and the simulator does not count them as
faults:

- An old image that is copied over a file, and that no check notices,
  can lose an edit with no record. `TestAnOldImageOverTheFile` shows it.
- A clock that is far ahead makes edits that win until that time. The
  copy raises an alert, and accepts them.
- A database with exactly `copies` durable nodes never reports a durable
  node as safe to remove, because no other node can take its place.
