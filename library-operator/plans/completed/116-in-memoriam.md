# 116, In memoriam

Proposed and built on 2026-12-23. No drill has run on a cluster.

## The problem

When an actor or a director dies, people want to watch their work again.
The media browser can't help, because the catalog rarely knows. The
`contributor.ids` fact reads a person's death date from TMDb once, and
nothing opens that gap again for a person who was alive that day. Reading
every person again each day would be two calls for each of tens of
thousands of people.

In a copy of a home library's catalog, with 54,000 people, 13 of the 187
people that Wikidata lists for the last 31 days had credits. The catalog
knew of 2 of those 13 deaths.

## Finding a death

Wikidata gets a second fact, `contributor.deaths`, beside `keywords`. It
runs in the `contributors` container, before `contributor.ids`. Once a day
it asks for everyone who died in the last 30 days and has an IMDb id or a
TMDb person id, and it finds the library's people in the answer. The
request holds two dates and nothing about the library.

- **The ledger is the clock and the copy.** The fact writes
  `.contributors/.liken/contributor.deaths.yaml`: the time of the ask, and
  each person of the library who was in the answer, with the date Wikidata
  gave. It writes the time before it sends the request, so a volume that
  takes no write costs no requests. Clusters that share a volume share the
  ask.
- **The rows are attempts.** The walk lifts the ledger into the `attempts`
  table: one row for the store, `.contributors`, and one for each person
  named. The store's row closes the gap for 24 hours, whatever the result.
- **A failure keeps the list.** A refused request, or an answer with
  nobody in it, is an `error`. The people from the last answer stay until
  their date is more than 30 days old. The next ask is a day later.
- **An edited entry is not listed.** The operator can't write to a
  `contributor.yaml` that a person changed, so listing it would record the
  same fight every day.

The fact runs where a Ready source serves it and TMDb serves the contributor
facts. A `Library` has no sources by default, so a person turns this on by
naming a `wikidata` provider. Without one, only a person who is new to the
library can appear, because their first read already has the date. An existing
provider with no `spec.facts` starts to serve the new fact.

### What starts the work

A walk's `Job` runs every phase, and the default schedule walks each hour,
so the first walk after the 24 hours does the ask. For a slower schedule,
the end of the 24 hours becomes a cause for a `Job` that fills gaps, as the
age of an IMDb rating is today. The operator's existing clock finds it, and
there is no new timer. A gap that waits for its 24 hours is closed, so it
never keeps a `Library` in the `Enriching` phase.

A webhook's `Job` works on a few folders, but it does this ask and the reads
that follow for the whole library. Otherwise it would count as the day's `Job`
and do none of the day's work.

`status.gaps` and the gap metric leave the fact out for a `Library` whose
sources don't serve it, so nobody sees a gap that nothing will fill.

Wikimedia does publish a stream of changes, but it carries every edit to
Wikidata. Following it all day to find about six people is more traffic and
one more connection to keep open than one request a day.

### Dates that are not a day

Wikidata's date only decides whether to ask TMDb. A date that is a month or
a year reads as its first day, so such a person can be missed, or asked
about for nothing. In the measured answer 5 of 310 rows had only a month.
Asking for the precision took 4.5 seconds and not 1, and named the same
people. An unknown date never matches the range. A person with two dates is
in the list if either is in the range.

## Believing it

A match writes no date. It opens `contributor.ids` for that person, whose
last read is older than the ask. TMDb's answer goes through the write that
exists today. If TMDb has no date, the next day's ask opens the person
again, until the death is more than 30 days old.

The fact also lists each person whose known death is in the last 30 days, so
TMDb is asked about them daily as well. If TMDb takes the date back, the
fact removes it, and the strip with it. Today a date that TMDb withdraws
stays in `contributor.yaml` for good, which a strip on the home page would
make a much worse mistake. Only a date with a `diedFound` is removed, and only
when TMDb's answer has the person's own id and an empty death date. An error, a
404, or a body that can't be read changes nothing.

A daily read of a listed person changes only the death, and adds an id the
entry lacks. It never changes a birth date that is there.

## The day of discovery

`contributor.yaml` gets `diedFound`, the day that `contributor.ids` first
wrote `died` into an entry that had none:

    name: Ada Example
    born: "1930-04-02"
    died: "2026-12-09"
    diedFound: "2026-12-14"

A merge of two entries takes it with `died`. The walk writes it to a new
last column, `contributors.died_found`, which is empty by default, so a
catalog built again from the volume has it. The fact writes the day whatever
the age of the death, and the browser applies the rule below. A death date
that TMDb corrects later is then judged by its corrected value.

An entry whose death was known before this plan has no `diedFound`, and it
is shown by its death date alone.

An older program ignores the field, and drops it if it rewrites the file. The
person then leaves the strip early.

### While a release rolls out

A `Job`, a catalog copy, and a screen each run the Corrosion agent of their
own release, and an agent adds the column when it starts. Two real agents,
one on each schema, showed what happens in between:

- **An agent with the old schema refuses each change that adds a person**,
  because the insert names every column. It refuses a change of `died_found`
  too. It takes every other change. It records what it refused as missing,
  and it fetched all of it from its peer after a restart with the new schema.
- **The operator first, the catalog copies later.** A `Job` that adds a
  person can't be confirmed until one copy has restarted, so it waits, and can
  fail and run again. The rows are on the volume. The daily ask works, because
  its rows are in `attempts`, which has no new column.
- **The catalog copies first.** They take the changes of older agents, which
  leave the column empty.
- **A screen last.** It shows the people its own copy of the catalog has. A
  person who was added in the meantime appears after its restart.
- **The browser before the column.** It counts from the death date alone.

## The strips

A person is shown until 7 days after the later of `died` and `diedFound`.
`diedFound` counts only when it is at most 30 days after `died`. A date that
is not a whole day shows nobody.

- **One person, once.** Entries that share an id in two libraries are one
  person. A title in two libraries is counted once.
- **A good role** is directing, or being one of the first six billed, as for
  a birthday.
- **The shared strip**, `In memoriam`, has the most recent death first. Each
  person has at most 3 titles: their good roles, newest first, or small parts
  if they have no good role. A card has the person's name over the years,
  `1930–2026`, or `died 2026` with no birth year. The poster has the title,
  as it does for an anniversary. The first build had the title over
  `Ada Example · 1930–2026`. A poster is about 24 characters wide there, so
  after the years there was room for 8 letters of the name.
- **A strip of their own** is for a person with 4 or more titles in good
  roles, headed `Ada Example · in memoriam · 1930–2026`. It holds those
  titles and ends in the slot about them. A day has at most two of these, for
  the most recent deaths, and anyone else is in the shared strip.
- **A title that two people share** is one card, for the more recent death.
  The other person's next title takes its place. If they have no other, the
  title is there twice, because nobody is left out.
- **The place** of the first one is under Continue watching. The shared strip
  is first where there is one. Each further strip is behind the next strip of
  another kind: the season's strips, which stay together, then Recently
  released, then Recently added. A strip that is empty separates nothing, and
  the ones left over go among the strips of the day, by the rule of
  [plan 117](117-the-subgenres-take-turns.md). The first build had them all in
  one block, which put two people one above the other.
- **The rest of the page.** The day's draw leaves out a person who has a strip
  of their own. None of these strips gives a title to the banner, which
  can't say why the title is there.

The browser already reads the home page again when the date changes, so a
strip leaves at midnight with no scan. The browser follows changes to titles
and not to people. A death therefore appears at the next change to a title,
or at midnight. Following people too would read the page again for each of
the tens of thousands of people in a first enrichment.

## What it costs

- One request a day for each library, about 110 KB, which took 1 second.
  Finding the people in the catalog took 7 ms.
- Two TMDb calls a day for each person in the list, 13 people in the
  measured library.
- The browser's read took 3 ms on a workstation, with a full scan of 54,000
  people and no new index. The day's draw already takes 25 ms there for the
  people alone. It has not been timed on a small machine.

## What was set aside

- **Writing Wikidata's date.** Anyone can edit it, and a false death on a
  television is worse than a late one.
- **A copy on the provider's claim**, as the classes have. It exists only
  with a per-node class, and without it each hourly walk would ask again.
- **A table of its own for the matches.** The `attempts` table already has
  the columns, the sweep, and the report of the oldest attempt.
- **A strip for writers.** The strip is for people that viewers know by
  their work on the screen.

## Proof

Tests of the operator use a fake Wikidata and a fake TMDb under a fake clock:
one ask in a day of hourly walks, a weekly schedule that still asks daily, a
refusal, an empty answer, a match that TMDb confirms on the third day, one it
never confirms, a date taken back, a hand-edited entry, a merge, and a
catalog built again from the volume. The log test covers the new lines, which
name no person.

Tests of the browser cover both ends of the 7 days and the 30, midnight, two
libraries, the cap, a shared title, a third person with a strip of their own,
and a catalog without the column. A drill on a small machine times the home
page before and after.
