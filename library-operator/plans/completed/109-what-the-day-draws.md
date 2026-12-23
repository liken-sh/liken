# 109, What the day draws

Proposed and built on 2026-12-22. The drill on a physical screen has
not run: the captures and the timings are from a workstation, over a
copy of a home library's catalog.

## The problem

Plan 26 gave the home page four strips that the date picks from a pool
of genres, people, and sets. Every one of them is a filter on a single
column, and the catalog knows more than that. It has the day each film
came out, the birthday of most of the people, and three ratings for
most films, and no screen puts any of them together.

Two strips also left out what a person most wants to know from them:

- The person of the day was picked by a plain count of works, so it was
  often someone with one line in each of forty films, on a day that was
  a well-known director's birthday.
- "More like this" on a film's page lists films that share a director or
  a lead actor, and no card said who that was.

## The lists

The pool gains a fourth kind of candidate, a list: a query over the whole
catalog that needs no name to fill in. There are three.

**Anniversaries.** The films whose release turns 10, 20, 25, 30, 40, 50,
and so on, and 75, within 10 days of today on either side. The nearest
day comes first, and the older film breaks a tie. The card reads
`30 years` over `December 28, 1996`, and `30 years today` on the day. A
release that is a year or a month alone has no day, so it is in no
list. A film released on February 29 marks it on March 1 in other years.

**Better than the critics said.** The films where IMDb's score, out of
100, is at least 25 points over the mean of Metacritic and the
Tomatometer, and at least 65.

**The critics liked these more.** The films where that mean is at least
20 points over IMDb's score, and at least 75.

The widest gap leads in both. Without the floors, the lists fill with
films that both sides disliked by different amounts. The two gaps differ
because viewers' scores bunch together near the middle and critics'
scores do not. The card's second line gives both scores, as in
`IMDb 7.6 · Critics 30`, and the second number is Metacritic's, because
a mean of two sites is a number nobody can look up. "Metacritic" beside
the other score is wider than a poster.

## The draw

- The home page is no longer than before: four drawn strips, one of each
  kind.
- A day draws one list at most, so the two sides of the dispute never
  share a page. The other kinds may repeat where a small catalog has no
  fourth kind, as before.
- A list weighs what the code gives it, 2 for the anniversaries and 1
  for each side of the dispute, and not its count of films. The
  anniversaries change from day to day and the disputes hardly do.
- A list is in the pool only when it answers at least 4 films, the
  floor of a strip.
- "See all" opens the wall of the same query, with the same heading,
  order, and captions. The query for the anniversaries carries its date,
  so a wall left open past midnight keeps its films.

## The person of the day

On the birthday of a person who leads at least 8 works in a library, as
a director or as one of the first six billed, the pool holds the people
with a birthday that day and no others. The heading gives the age between
the name and the roles: `64 today`, or `born 96 years ago today` for a
person who has died. A person of 100 or more with no date of death takes
the second form, because it is true either way. January 1 is not
treated as a birthday, because providers write it for a person whose
year alone is known.

## The names on "More like this"

The first line of each card names the people the two films share,
directors first and then by billing. A name that does not fit beside the
others is left out whole. The card gives up its title for this, because
the poster carries the title, and a card with no poster draws the title
in the poster's place. The strip is the one place on the page that can
say why the film is there.

## Alternatives set aside

- **A strip of its own for the anniversaries, above the draw.** The page
  gets longer every day, for a list that on some days is weak.
- **Weighing a list by its films, as a genre is.** The longest list
  would win most days.
- **The scores as columns.** They are in each film's body as JSON, so
  the read parses every body. A column needs a schema change and a
  rescan, and the read runs once for each page on the reader thread.
  Do it if the read grows, or when another reader wants to order by a
  score.
- **The day in the anniversary's caption**, as in `30 years on December
  28`. It is wider than a poster.
- **"Happy birthday" in the heading.** It is wrong for the dead and
  loud for the living.

## How it is proved

Unit tests cover each rule at its edges with fixed dates, the turn of
the year, the leap day, the order of each list, the floor, the draw's
limit of one list, and the search plan of the anniversaries' read. One
test proves that a page reads the scores once. A test with the real
font proves that the longest score line fits a poster.

## Measurements

The catalog was a copy of a home library's: 1,633 films and 217 series.
The home page was read by the release build with its display headless,
24 times for each build, in turns, over three dates, on a workstation
that other builds kept busy.

| What | Before | After |
|---|---|---|
| The home page's read, median | 124.6 ms | 137.8 ms |
| The home page's read, fastest | 104.2 ms | 119.3 ms |

The read runs on the reader thread, so no frame waits for it. Most of
the difference is the pass over every film's body for its scores, about
10 ms. The anniversaries take 0.2 ms, from the index on the release
date. "See all" on one side of the dispute makes the same 10 ms pass on
the press, on the frame thread, as every wall reads.

Over 300 days of draws, each day had exactly one list: 158 days the
anniversaries, 73 the viewers' side, and 69 the critics' side. A
person with a birthday had the day on 106 of them.
