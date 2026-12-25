# 15, A peer has little work under way

Proposed on 2026-12-25 as the second part of [plan
11](completed/11-a-wait-ends-beside-an-import.md). Nothing is built.

## The problem

A program that waits for one row does not wait for the end of an import any
more, because its row goes in an extra push. The peer still merges in the
order of arrival, so the extra push stands behind everything that is under
way to that peer. The goal is that 99 % of these waits end in less than a
second beside an import of 200,000 rows on the same node.

Build this only when a measurement on real disks shows that the extra push
alone misses that goal.

## The design

Today a node sends each peer up to 1 MiB, or 16 messages, before it needs
a receipt. With small rows, that is almost two seconds of work, and the
extra push stands behind it. The node will steer that limit by the time
that receipts take.

- **What it steers by.** A push has a fixed cost, the round trip and the
  sync, and a cost for its rows. Only the second one says how much work
  the peer can have. So the node measures the fixed cost with a small push
  that goes alone, and takes it off the time of the others. It measures
  again every few seconds during an import, because a disk can become
  slower and a link can take another way. A slow sync then does not look
  like slow rows.
- **What it counts.** Rows and bytes both, because the work of a peer
  follows the rows and the work of a link follows the bytes.
- **A floor.** The limit never falls below about 64 rows. So an import
  stays useful on a disk with a slow sync, and the limit cannot fall for
  good. It never rises over today's 1 MiB.
- **A slow peer, or one that collects.** The agent of a peer collects
  pushes that nobody waits for, up to a second, to save syncs. Such a
  receipt is late, and the peer had nothing to do. The sender knows which
  receipts these are, because it decides itself: it marks a push that did
  not reach the end of the table, and the peer merges a marked push at
  once. Only the receipts of marked pushes steer the limit. The last push
  of an import has no mark, so its receipt says nothing.
- **The clock.** A receipt says nothing when this node's clock was set
  back since its push.

## Risks

A limit that is too low leaves a peer idle, and smaller messages mean more
transactions, so an import can take longer.

## Alternatives set aside

Plan 11 has them: a fixed limit of 2,000 rows, and a peer that merges waited
rows first.

## How it will be proved

- **The limit.** In simulated time, the first fill, an import, and an
  import on a link of 50 ms take at most a few percent longer than today.
  With merges of 190 µs and of 2 ms, the work under way stays near 200 ms.
  On one link, the sync of the peer goes from 5 to 150 ms and back, and
  the test gives the rate of the import before, during, and after.
- **The usual runs:** all saved histories, the whole planted list, and a
  million new histories.
- **The lab:** 200,000 rows from a `Job`, and a program on the same node that
  commits and waits all the time.
