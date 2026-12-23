# 108, Sort by rating

Proposed and built on 2026-12-22. It adds two orders to the rail's
button of [plan 40](40-wall-rails-and-sort-order.md), `Highest` and
`Lowest`, and it makes the home page's banner loop. No drill on a real
cluster has run.

## The problem

A person asks a long wall for its best films, or for its worst ones, and
the button offers only release dates and titles. The ratings are already
in the catalog, but inside each title's body, where no index reaches
them. A title can hold up to four ratings on two scales, so there is
also no one number to sort by.

The banner is a second, smaller problem. It holds a few titles, and
right on the last one did nothing, so a person who went one title past
the one they wanted had to walk back.

## The contract

### One number

A title's rating is its IMDb rating. A title that IMDb has not rated
uses its TMDb rating. Both are out of 10, so the two sort together.
Metacritic and Rotten Tomatoes score out of 100 and measure critics, so
they never stand in.

The number is kept to one decimal, which is what a screen shows. Two
titles that show the same number are a tie, and the sort key orders
them. A title with neither rating comes last in both directions, because
a person who asks for the lowest rated asks about ratings.

### The column

`movies` and `series` get a nullable `rating` column at the end of the
table, and an index on `(library, rating)`. The scan writes it from the
ratings it is about to write in the body, in the same row, so the column
and the body never disagree. The phase that rewrites a body after an
enricher fills a `.nfo` writes it too.

NULL has two meanings: no site rated the title, or no writer has written
the row since the column arrived. The browser does not have to tell them
apart. In a rating order it reads the number out of the body where the
column is NULL, and it sorts the answer by the numbers it is about to
show. So the order is right before the first walk, part way through it,
and after it. Every other order reads neither the column nor the body
for a rating.

A full walk upserts every row it reads and skips no unchanged title. The
first full walk after the upgrade therefore fills the column, with no
migration and no marker. A webhook fills only the folders it names.

### The orders

The button's ring is `Title`, `Newest`, `Oldest`, `Highest`, `Lowest`,
and a genre's wall adds `Genre` before `Newest`. The two release orders
stay next to each other, and the two rating orders follow them. The
words are superlatives, as `Newest` and `Oldest` are.

In a rating order, the facts line under a poster starts with the number:
`7.4 · 1987 · 1h 37m · PG-13`. It is first because the end of a long
line is cut. A title with no rating shows its facts alone, and no other
order shows the number.

### The rail's bars

A bar covers a whole point and is named by its lowest rating in both
directions, the way a decade is named by its first year. Most of a
library is rated from 5.5 to 8, so whole points alone would put two
thirds of a wall under two bars. While the rail has room, the point with
the most titles is cut in half, `7.5` and `7`, then the next, and a
point of four screens or less stays whole. A cut that leaves less than
one row in a half is not made.

The rules of plan 40 cover the rest. A band with less than one row joins
its neighbour, and a rail with no room for its points shows ranges of
them. The titles with no rating have the bar `None`.

### The banner

Right on the last title goes to the first, and left on the first goes to
the last. A banner of one title stays on it. The banner changes its title
in place with no travel, so a press past the end draws as the same change
as any other press. The strips under it keep their ends: a strip scrolls,
and a loop there would send the whole row back across the screen.

## Set aside

- **Sorting on the body.** `ORDER BY json_extract(...)` needs no column,
  and it parses every body on every read. An index on that expression
  would need the same expression in every reader.
- **`ORDER BY rating IS NULL, rating`.** It puts the unrated titles last
  and also hides the order from the index, so SQLite sorts the whole
  library. `NULLS LAST` says the same and reads off the index.
- **A sentinel for a title with no rating**, such as -1, to tell it from
  a row not yet written. Every reader would have to know the sentinel,
  and the one thing it saves is a body read for a handful of titles.
- **An average of the sites.** No site shows that number, so a person
  could not check it.
- **A weight for the number of votes.** The `.nfo` ratings that the scan
  reads reach the body without their vote counts. A title with a few
  votes can therefore stand first in `Highest`.
- **A separate control for the direction.** The button's one word names
  the whole order, and a second control would add a cell to every rail.

## The measurement

On 2026-12-22, a release build on a laptop, over a copy of a home
library's catalog of 1,633 films and 217 series with the column filled.
1,632 of the films and 215 of the series held an IMDb rating. The second
size repeats every row 20 times, for 32,660 films. Each number is the
median of 15 runs, and the machine was under load from other work. "Read"
is the catalog's answer, and "open" adds the cards and the rail.

| Wall | Titles | `Title`, read | `Highest`, read | `Title`, open | `Highest`, open |
|---|---|---|---|---|---|
| Library | 1,633 | 2.7 ms | 3.8 ms | 5.6 ms | 6.7 ms |
| Genre | 626 | 1.7 ms | 2.4 ms | 2.6 ms | 3.7 ms |
| Studio | 72 | 8.0 ms | 8.4 ms | 8.1 ms | 11.3 ms |
| Library, 20 times | 32,660 | 71 ms | 68 ms | 109 ms | 117 ms |
| Genre, 20 times | 12,520 | 39 ms | 38 ms | 51 ms | 53 ms |
| Studio, 20 times | 1,440 | 120 ms | 119 ms | 124 ms | 121 ms |

`Lowest` measured the same as `Highest`. With the column empty, the
library's `Highest` read took 10 ms, and 100 ms at 20 times the size.

SQLite's plan for a library's wall searches `movies_library_rating` and
`series_library_rating` in both directions, and sorts only the ties. A
wall reads every row it holds, so most of the time goes to the rows and
the cards and little to the order. A studio's wall costs more than its
size suggests in every order, because the read looks for the studio in
every body.
