# 11, A wait ends beside an import

Proposed on 2026-12-25. The extra push was built on 2026-12-25. The limit of
the work under way, the second part of this proposal, moved to [plan
15](../15-a-peer-has-little-work-under-way.md). 50,000 random histories ran.
The measurement below, the 500 programs, the million histories, and the lab
have not run with it.

## The problem

A program commits one row and waits until it is durable. While a `Job` on
the same node writes 200,000 rows, that answer can take 37 seconds. The
[design](../00-design.md) promises less than a second, and a person who
presses a button does not know that an import is running.

The measurement ran in simulated time: three durable nodes, two copies
needed, 100 Mbit/s for everything that one node sends, and 1 ms each way.
The merge of a row costs 190 µs, measured with the real store. The program
asks one second after the import begins.

| Import | On the same node | On another node |
|---|---|---|
| None | 0.003 s | |
| 5,000 rows a second, 100 B or 1 KB each | 0.004 s | 0.004 s |
| 10,000 rows a second, 100 B each | 0.98 s | 0.98 s |
| 200,000 rows of 100 B in one transaction | 37.0 s | 1.65 s |
| 20,000 rows a second, 1 KB each | 37.0 s | 0.22 s |

The times leave out the sync of a disk, the link into a node, and the wait
of a program for the write lock of SQLite.

Three things delay the answer:

1. Each peer gets rows in the order of the change counter, so the new row
   is the last one.
2. A receipt counts only after a push that reached the end of the table.
   With 1 KB rows, a peer had the row after 2.8 seconds, and the answer
   came 34 seconds later. The rule itself is right. A row that somebody
   writes again moves to the end, so a push that passed number 500 does
   not prove edit 500.
3. A peer merges in the order of arrival, and up to 1 MiB can be under way
   to it. With small rows, that is almost two seconds of work.

## The design

The two parts are built one after the other, because they have different
risks. The extra push comes first. Each part has its own review and its
own long run of the simulator, and the first does not wait for the second.

### First: the waited rows go in an extra push

When a wait covers less than everything, and no push under way will prove
it, the node sends the rows of that wait at once in an extra push. It is
outside of the ordinary stream and of its limit. The stream goes on
unchanged, so a peer can get such a row twice.

A push under way proves the wait when it reached the end of the table, and
when the stream of that link counts already. After a peer restarts, its
stream does not count until a comparison ends. So the extra push also goes
to a peer that still compares, or that the node has stopped sending to for
a while.

The node asks after each event whether every open wait has a proof, or an
extra push under way, at each linked durable peer. So it does not matter
how an earlier push got lost.

Each peer has at most one extra push under way. Waits that begin meanwhile
gather for the next one, which has the rows of all of them, up to one
message. Otherwise the extra pushes of 500 programs would become a backlog
of their own, and each would cost the peer a sync. So the time to an
answer grows with the round trip, and not with the number of waits. Each
wait still has its own proof.

**An edit counts by the row in which it was when the program asked, and
never by its number alone.** The extra push proves the wait at that peer
when:

- every edit of the wait was in a row of its own when the program asked.
- the push has each of those rows. The version of that row is the edit
  itself, or one that saw it.
- the peer took each row, or answered that it lost. The answer to the
  program then names the row, as today.

The first rule is there because a version names only numbers of its own
row. A row with the edits 1 and 3 says "1 to 3", and edit 2 can be of
another row. A push of the first row alone would then seem to prove edit
2, and the program would hear "durable" for a row that no peer has.

The extra push proves nothing else. In particular it does not move
`HeldThrough` or the counters that a safe removal reads.

A proof belongs to one wait and one start of the peer's agent. When that
agent restarts, the proof ends, because the disk can be another one. A new
site of the peer alone does not end it. A new site here ends the wait
itself, as today.

These waits take the ordinary way, and can stay open until the end of the
import. The answer is right, and late:

- the program wrote one row two times in the edits that it waits for.
- somebody wrote one of the rows again before the program asked.
- the wait covers more than 256 edits.
- the rows do not fit together into one message of 124 KiB.

### Second: a peer has about 200 ms of work

This part is not built. [Plan 15](../15-a-peer-has-little-work-under-way.md)
has it.

## The contracts

- The messages, `Tx`, and the socket stay as they are. A node with this
  change works with one that does not have it.
- **A wait for a program's own edits** ends within a bounded time after
  enough durable peers are linked, also when the import goes on. The
  manual names the four exceptions above. With both parts, 99 % of these
  waits end in less than a second in the lab, beside an import of 200,000
  rows on the same node.
- **A wait for everything** can still take until the end of the import.
  The manual says so.
- **The order of rows** between nodes was never promised. After this
  change, a peer can often show a new row before older rows of the same
  node. The manual says so where it describes how to follow changes.

## Risks

- **A false "durable".** This is a second way to prove an edit. The
  property `early-ack` of the simulator checks every answer against the
  disks, whatever proved it.
- **Less throughput.** A limit that is too low leaves a peer idle, and
  smaller messages mean more transactions. The proof below bounds both.
- **A program that reads a peer** can find a row whose older neighbor is
  not there yet.

## Alternatives set aside

- **A fixed limit of 2,000 rows.** A machine that needs 2 ms for a merge
  would have four seconds of work.
- **Credit for each push, not only the last one.** It would answer when
  the row arrives, but the row still stands behind the backlog.
- **The peer merges waited rows first.** It would need a second queue in
  every agent. With 200 ms of work under way, the gain is small.

## How it will be proved

The two parts have different risks, so each is built with its own tests.

- **The extra push.** The measurement above, again for every row of the
  table.
- **Many waits.** 500 programs wait for one row each beside the import.
  The test gives the times to the answers and the number of extra pushes.
- **A new property of the simulator:** while the links are good and an
  import goes on, no wait for own edits stays open longer than a fixed
  time.
- **Planted faults:** a version proves the number of an edit of another
  row; the proof survives a new disk of the peer; a refused row counts; a
  receipt proves every open wait; a later row counts that never saw the
  edit; an extra push that lost is not told; no extra push goes out.
- **The usual runs for each part:** all saved histories, the whole planted
  list, and a million new histories.
- **The lab:** 200,000 rows from a `Job`, and a program on the same node
  that commits and waits all the time.
