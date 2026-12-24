# 120, How much of the catalog a screen holds

Proposed and built on 2026-12-23. No drill has run on a cluster.

A screen reads its own copy of the catalog. A copy that starts empty, on
a new machine or a new volume, fills from its peers for minutes, and the
browser draws whatever the copy has so far. A person then sees a small
library and nothing that says it is still arriving. This plan draws a
small mark in the bar at the top while the copy fills, and exports the
numbers behind it.

## What a person sees

The `liken` mark, inside a thin ring that fills clockwise from the top.
It has no number and no text. It is in the bar of every page, one gap to
the left of the faces, or of the search icon where the bar shows no
faces, or of the text field on a search page. When nobody is watching, the
bar shows the "?" in the place of the faces, and the mark is to the left of
that. The mark pulses slowly. Focus never lands on it.

| The copy holds | The mark |
|---|---|
| no known total, or no count yet | is not drawn |
| 97 percent of the rows or more, and the mark is not shown | is not drawn |
| less than 97 percent | fades in, with the ring at the share held |
| any share under 99.9 percent, once shown | stays |
| 97 percent or more, and no more rows for 90 seconds | the ring closes, and the mark fades out |
| 99.9 percent or more | the ring closes, and the mark fades out |

The two lines keep the mark from flickering at one of them. The upper
line is 99.9 percent and not every row, because a walk adds rows for as
long as it runs and each reaches the screen a moment later. A copy
that stalls under 97 percent keeps the ring where it is.

A copy that stalls between the two lines does not keep the mark. It lacks
so little that nobody would miss it, and the rows it lacks can be ones that
never arrive. The mark leaves after 90 seconds with no rise, and comes back
only when the share falls under 97 percent. The metrics still show the
shortfall. The frames of the pulse measure the 90 seconds, so this needs no
timer, and it holds for a copy that gets no write and so no count.

The ring eases to each new share. A total that grows during a walk
lowers the share for a moment, so the ring holds its place while the
share is less than 3 points under it, and eases back only for more.

## The totals

Two retained topics have one shape:

- `{base}/catalogs/{namespace}/totals`, from the reporter beside the first
  durable copy of the catalog;
- `{base}/progress/{namespace}/totals`, from the progress role beside the
  first durable copy of the progress store.

      {"tables": {"movies": 1200, "episodes": 5400, "credits": 61000}}

The first copy is the main copy. The message has one count for each
replicated table of the store's schema. It is a topic of its own and not a
part of the library report, because it covers every `Library` of the
namespace, and its reader is the screens and not the operator.

The writer counts after any table changes, at most once in 10 seconds,
and publishes only counts that differ from the last ones it published. It
publishes them again on each connect to the broker. While the broker is
away it counts only when a table changes, and the connect sends the last
count. When the client's write queue is full, the writer offers the same
count again every 10 seconds.

Only the first copy runs a reporter or a progress role, so several copies
never disagree on a topic. The first copy can itself be filling, and a low
total would make every screen look complete. So totals are published only
while all of these hold, and the broker's retained totals stand otherwise:

- the `catchup` container reads the copy as `CaughtUp` or
  `GapsNoPeerHolds`. `NotQuiet` is ready too, but it only means that a
  wait ended, so it publishes no totals. A store of one copy has no
  `catchup` container and passes this test;
- the only copy of a store has a row, or had one since the writer started.
  A copy that lost its volume starts empty, and that is not a store where
  every row was deleted;
- for the catalog, the reporter has published the report of every `Library`
  its copy has, so the copy holds the newest confirmed run the broker knew
  of (plan 103).

The verdict changes with no change of a table, so while it holds the
totals back the writer reads it again every 10 seconds.

## The count on a screen

The operator names the topics in `LIBRARY_CATALOG_TOTALS_TOPIC` and
`LIBRARY_PROGRESS_TOTALS_TOPIC`. The mark follows the catalog alone, and
the progress store has only the metrics, because it is small and a person
cannot see that a part of it is missing. The browser
counts the tables that the message names and its own file has, and
compares those alone. So a table that only one side knows changes
nothing. A table counts for at most its total, so rows that are not
deleted yet in one table do not hide rows missing from another.

The count is of rows, and not of Corrosion's gaps. A copy that never
heard of a writer has no gaps, and copies with no gaps have still lacked
rows.

The count runs on a thread of its own at the lowest priority, with one
short read for each table. It runs when the totals arrive, and again:

- while rows are missing, after the agent writes to the database, which
  inotify reports on the write-ahead log. The first wait is 2 seconds
  under 99.9 percent and a minute above it. The wait doubles, up to 10
  minutes, each time a count finds nothing new;
- while no row is missing, only when new totals arrive, and at most once
  a minute;
- from a film's start to its end, at most once in 10 minutes. The player
  covers the browser then, and on a machine of two cores it needs both.

Where inotify refuses the watch, the end of each of these waits starts the
next count while rows are missing.

So a complete copy at rest has no watch and no timer, and counts nothing.
The update streams that the browser follows cover four tables, and
following all of them would send the browser one event for each row of a
fill, on the machine that is busiest at that time.

## Metrics

Both are gauges with the labels `store`, which is `catalog` or
`progress`, and `table`. The browser sets them after each count:

- `library_browser_store_rows`, the rows this screen's copy holds;
- `library_browser_store_expected_rows`, the rows the main copy holds.

A difference that stands is a copy that stalled or that lacks rows.

## How the mark is drawn

The browser's renderer draws paths with no antialiasing, and a ring this
thin shows every step. Antialiasing for the whole window costs a small GPU
too much. So the browser makes a picture of the mark at the panel's own
pixels, about 46 on a side at 1080 rows, from the hexagons and the pulse of
the `brand/iced` crate.

The frame thread makes the picture, so each pixel is measured only from the
shapes that can reach it, and a clear pixel is not measured at all. The
share moves in steps of one panel pixel of the ring. A frame that changes
neither the step nor the pulse draws the last picture again.

A frame draws the whole page, so the pulse asks for 12 frames a second, and
the ring and the fades ask for every frame of their one second. A complete
copy, a hidden browser, and a sleeping one ask for none.

## When something fails

| What fails | What happens |
|---|---|
| The operator is older and names no topic | No mark and no series |
| The browser is older | It ignores the variable |
| The broker is away at the start | No mark until totals arrive |
| The broker goes away later | The last totals stand |
| The main copy is down or filling | The retained totals stand |
| The totals do not parse, or name no table the copy has | The message is ignored and logged, or no mark is drawn |
| The screen's file is not there yet or does not read | The last count stands, and the next write counts again |
| The browser restarts on a full copy | The first count is complete, so no mark is drawn |

## Alternatives set aside

- **The count of titles.** The titles arrive long before their credits,
  streams, and marks, so the ring would close early.
- **`PRAGMA data_version` on a timer.** It polls.
- **The totals in each library's report.** The operator folds that
  message on every change, and the browser would read one per `Library`.

## How the work is proved

Tests cover the guard on the totals, the thresholds, the ring, and the
frames that the browser asks for. The browser is captured over a copy of
a real catalog with rows removed, and the cost of a count is measured on
the same copy.

## What the laptop measured

On a development laptop, with a catalog of about a million rows:

- One count took about 15 ms with the file in the page cache. With a cold
  cache it read about 60 MB and took one second.
- One picture of the mark took 0.08 ms on a panel of 768 lines, 0.11 ms on
  one of 1080, and 0.39 ms on one of 2160. With every pixel measured from
  every shape, the last one took 10 ms.
- A browser at rest on the home page drew about 19 frames a second for the
  outline and the banner, and about 29 with the mark.
- Rows added to a copy at 90 percent moved the ring within 2 seconds, and
  the mark was gone 2 seconds after the last count.
- Two real Corrosion agents ran with a real reporter and the browser. The
  screen's agent started with no rows and took at most about ten minutes
  to reach every row. The ring followed it, and closed and went away at the end. The
  counting thread used about 0.5 percent of one core during the fill. The
  browser then started again over the full copy and drew no mark, and its
  metrics had the same number of rows held and expected.

No count has been timed on a two-core machine. The `catchup` verdict and the
progress store's topic were proved in tests and not with real agents.
