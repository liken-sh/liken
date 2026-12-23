# 118, Recommend a title to a person

Proposed and built on 2026-12-23.

A person who finished a film often knows who else would like it. The
browser has no way to say so. A rating isn't one: it scores the film, and
it names nobody. This plan lets the people at a screen recommend a film
or a series to other people of the same system, and shows each person
what was recommended to them.

## What a person does

The page of a film and the page of a series have a **Recommend** mark
beside the marks that they have today. It is there for a title that
nobody finished too, because a person can have seen it somewhere else.

The mark opens a picker, "Who would like *title*?", with "from" and the
people at the screen under it. It shows every `Person` who isn't at the
screen. Under a name it says how far that person got: `watched`, or a
share such as `68%`. All of them can be chosen, also the one who has
seen it, because they may watch it again with somebody who hasn't.
The link at the foot sends it, and Back leaves without a change.

After that the mark reads **Recommended to** and shows the faces. It
opens the same picker with those people chosen, and a person who is no
longer chosen loses the recommendation. A change touches only what the
people at the screen recommended.

There is no mark where nobody is watching, and none where everybody is.
When a film ends and its page returns, focus is on the mark if the film
was finished, and on Play as before if it wasn't or if there is no mark.
Nothing opens on its own.

## Where a recommendation shows

**The home page** has a strip, "Recommended to you", directly under
"Continue watching" and before the strips for people who died. The newest
recommendation is first. It has no floor, because one recommendation is
worth a strip.

- One person sees what was recommended to them and what they haven't
  finished.
- A room of two or more sees only what was recommended to every person in
  it, from any recommender and at any time. A recommender in the room
  counts as included, for a title that they recommended to somebody else
  in the room. A title stays until all of them have finished it.
- A film is over for a person by the rule that marks it watched. A series
  is over for a person who finished one of its episodes, because
  "Continue watching" has it from then on, and a new episode doesn't
  bring it back.

A card has two lines, as every card does. The first is "by" and the faces
of the people who recommended it to somebody in the room. The second is
the year, the length, and the rating. The poster has the title, and a
card with no poster draws the title in its place. Five faces fit. A card
with more shows four and a count. The faces on the poster keep the
meaning that they have everywhere: who in the room has a play of it.

**The page of a title** has a line under the ratings, "Recommended by Ada
and Bo", with their faces. It is there each time somebody in the room was
given the title, before and after they watch it. It names the people who
fit and then counts the rest. The first to recommend is first, so the
line doesn't change its order. On the page of a series the header grows
by the line, and only where there is one.

Nothing counts recommendations, and nobody is told that a person watched
one.

## What the store holds

The progress store gets three tables. It already names a person by their
`Person` name and a work by its aliases, every screen has a copy, and one
writer owns it.

```sql
CREATE TABLE recommendations (
    recommendation TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT '',
    player TEXT NOT NULL DEFAULT '',
    at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (recommendation)
);
CREATE TABLE recommendation_aliases (
    recommendation TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (recommendation, provider)
);
CREATE TABLE recommendation_people (
    recommendation TEXT NOT NULL DEFAULT '',
    recommender TEXT NOT NULL DEFAULT '',
    recipient TEXT NOT NULL DEFAULT '',
    withdrawn INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (recommendation, recommender, recipient)
);
CREATE INDEX recommendation_people_recipient ON recommendation_people (recipient);
CREATE INDEX recommendation_people_recommender ON recommendation_people (recommender);
```

One press is one `recommendations` row. `kind` is `movie` or `series`,
because TMDb numbers the two apart. `at` is the Unix second of the press.
`withdrawn` is 0, or the Unix second when it was taken back, and it is
never cleared: to recommend again is a new press. It is a column and not
a `DELETE`, because a delete on one copy loses a write that another copy
made at the same time. That a title was watched is never stored. The
reader works it out from the plays, so a cleared mark brings the
recommendation back.

## The path of a press

The path is the one of plan 72. The browser publishes a retained message
at `{base}/recommendations/{namespace}/{recommendation}`, and the
operator gives it the branch as `LIBRARY_RECOMMENDATIONS_TOPIC`. The
progress role writes the rows in one transaction and clears the message
once a peer of its store is alive to take them, as it does for a mark. The
name is `recommend-{player}-{version}` or `withdraw-{player}-{version}`.

```json
{"act":"recommend","kind":"movie","player":"den","from":["ada"],"to":["bo"],"aliases":{"tmdb":"2101"},"at":1766500000}
{"act":"withdraw","player":"den","rows":[{"recommendation":"recommend-den-1766500000","recommender":"ada","recipient":"bo"}],"at":1766500100}
```

A message can come twice, late, or before the one it changes:

- `recommend` writes the aliases and the pairs only where no
  `recommendations` row has the name, and writes that row last. It skips
  a pair that names one person twice.
- `withdraw` sets the column where it is 0. Where the press isn't
  recorded yet, it inserts the pair already withdrawn.

The browser publishes at QoS 0, and a full queue drops a message. So it
keeps each press until the row is in its own copy, draws the page from
it meanwhile, and publishes it again on a new session of the bus.

Deleting a `Person` deletes the pairs that name them on either side, by
the finalizer that already sweeps their plays. The `recommendations` row
stays, so a message that comes again doesn't write them back. The
browser skips a name that isn't in its list of people.

A screen on an older release doesn't have the tables. Its agent takes the
rows after its own upgrade. The browser checks that the tables exist, as
it does for `position_version`.

## Alternatives set aside

- **A store of its own**, the title's `.liken/` ledger, a field on
  `Person`, or a Kubernetes resource. The first needs a third agent on
  every screen. The second fails on a volume that is read only, and mixes
  the people of two clusters. The others put a record of what people
  watch where a screen has no way to read it.
- **The union of what the people in the room were given.** The strip is
  then never empty, but it says nothing about what they have in common.
- **A title under the poster, with the faces on a third line.** The
  poster has the title already, and the strip would be taller than the
  others.
- **A prompt when a film ends.** It interrupts, and the mark is one press
  away.
- **A note.** Typing with a remote is slow, and these people can talk to
  each other.
- **Dismissing a recommendation.** The first version doesn't have it. The
  store can take another column for it later.
- **Single episodes.** The row of an episode is full, and a person
  recommends the series.
