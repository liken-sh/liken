# 107, Progress on every series poster

Proposed and built on 2026-12-14. The drill on a physical screen has
not run: the measurements below are from a workstation over an
invented catalog.

## The problem

Plan 86 put on every film poster how far the people at the screen got,
and a face for each of them who has a play of the film. A series poster
drew neither, on any listing. So a room choosing a show to watch could
not tell which shows one of them had started, and which they had all
finished.

Three screens read the progress of a series on their own terms. The
franchise page and the person page asked the store once for each series
they drew, through `Source::episode_progress`, and each used a rule of
its own:

- The franchise page's bar under a series member summed the room's
  latest play of each episode, so the bar showed whoever played last,
  as film bars did before plan 86.
- The person page counted a person as finished with a series when their
  latest play of each of as many episodes as the library holds was
  finished. A rewatch of the first episode un-finished the series,
  and a special counted the same as any episode.

## The rule

The series rule sits beside the film rule of plan 86, in
`catalog/progress/seen.rs`, and runs over the same kept plays.

- **Each person's share of each episode** is their furthest play of
  that episode after their latest clear of it, with the clamped share
  the film rule uses. A finished episode is 1. A file of several
  episodes needs nothing new, because the read already answers one row
  for each episode the file covers (plan 95).
- **A play counts** only when the catalog holds that season and episode
  of that series in that library. A play of an episode the catalog no
  longer holds stops counting.
- **The poster's share** is, for each person, the sum of their shares
  of the held episodes with a season and an episode above 0, divided by
  the count of those episodes. The room's share is the least across its
  people, and nothing where a person of the room has no counted play,
  as for a film. A series with no such episode held, or a share of 0,
  draws no bar.
- **A person has finished a series** when every held episode with a
  season and an episode above 0 is finished for them.
- **A face** on a series poster means that person has a counted play of
  the series, which is what a face means on a film poster.

Specials stay out of the poster's share and out of finishing, because a
show's specials are often extras that a person who watched every
episode never sees. A franchise member is different: a franchise can
name a special as its own member, so a member's bar sums over every
episode the member covers, specials included. A member's faces follow
the same run: a face means a counted play of an episode the member
covers, so a member of the second season draws no face for someone who
watched only the first.

## The contract

- **`Source::series_reach(people)`** answers a `SeriesReach` for each
  series any person of the audience has a counted play of, keyed by
  library and id. It carries each person's share of each episode and
  the episodes the catalog holds. Its methods give the poster's share,
  the share over any set of covered episodes, and whether a person has
  finished. `Reach` stays film-shaped, because its `finishes` are the
  finished rule of a film.
- **The held episodes** are read only for the series that appear in the
  kept plays, one SEARCH of `episodes_library_series_season_episode`
  for each. The answer lives in the same kept copy as the plays, so the
  `data_version` checks that drop the plays drop it too. It is read on
  the first series read after the plays, so a screen of films alone
  never pays for it.
- **Every listing** that draws a series poster draws its bar and faces:
  the rows of the home page except the continue-watching row, whose
  cards keep their one play's bar, every wall, the strips of the movie
  page and the series page, including More from, which drew nothing on
  the series page before, the person page's credits, and the franchise
  page's strips and grid. Slots of an episode, a folded show, a set, and
  a franchise draw nothing, as before.
- **Live updates** match series slots, and the movie page's More like
  this and More from strips and the series page's More from strip,
  which a change did not reach before.
- **The series answer is kept.** The series rule's answer for each
  audience asked of the kept plays is kept beside them and dropped with
  them, so a wall that re-reads walks the plays once per write.
  `series_reach` hands out the shared answer, not a copy of it.
- **A touch reads the plays off the frame thread.** media-operator
  writes a `Play`'s position about every 10 s, and each write makes the
  next progress read run the statement again. With series slots
  matched, a wall of series on an idle screen would pay that on the
  frame thread every 10 s while someone in its room watches an episode
  elsewhere. So a touch that matches the screen on top asks the home
  page's reader thread for the plays, through `Source::read_plays` on
  the reader's own source, and the screen keeps the bars it has. When
  the copy lands, the browser's source adopts it with
  `Source::adopt_plays`, at the versions of its own files it read when
  it asked, and the screen reads its progress from it in memory. A copy
  is refused when either file moved after the ask, because it may miss
  that write. The write can be any play of anyone, or a commit the agent
  synced with no event, so nothing else is sure to ask again: the browser
  asks again at the versions of now, for the same room and works. Each
  further refusal needs another write inside the next read, so the
  asking ends when the writes pause for one read. A read that fails
  answers no copy, so an earlier read's copy is never adopted as
  current. A copy is dropped when the room changed or the screen on top
  no longer draws any of the touched works. One read runs at a time,
  and every touch made while it runs folds into one read after it. This covers every screen a touch
  re-reads: walls, the movie, series, person, and franchise pages. The
  first read when a screen opens, and the read after a catalog change,
  stay on the frame thread as before. A source with no reader thread
  reads in place.
- **The readers move onto the rule.** The franchise page's bar under a
  series member and the person page's finished series read
  `series_reach`, once per page. No listing asks for one series at a
  time. The series page keeps `episode_progress`, because it needs each
  episode's whole play for Resume and Pick up here.

## Behavior that changes

- A franchise page's bar under a series member, with two or more people
  in the room, shows the least share across them, each from their
  furthest plays. It showed whoever played last.
- A rewatch no longer un-finishes a series on the person page.
- Specials no longer count toward finishing a series on the person
  page.
- Plays of episodes the catalog no longer holds stop counting.
- An episode's share is clamped to the whole episode.

The series page's stills still show the latest play in the room of each
episode, while posters show each person's furthest play and the least
across the room. The two differ on purpose: a still is where the room
resumes that episode, and a poster is how much of the show everyone has
seen.

## Alternatives set aside

- **A whole-catalog count of episodes per series.** A GROUP BY over
  `episodes` scans the table, 27,000 rows in the invented catalog, on
  every read after a write. The plays name a few dozen series.
- **Widening `Reach`.** A film's finishes, its credits and its time
  rule, mean nothing for a series, and a reach keyed by episode would
  give every film an empty map.
- **A second cache for the held episodes.** It would need its own
  invalidation, and the kept plays already carry the right one.

## How it is proved

Unit tests cover the rule, the SEARCH-only plan of the held read, every
listing's series slots, the live matches, the franchise bars, and the
person page's finished series. The timings below come from an ad hoc
run over an invented catalog.

## Measurements

The run built an invented catalog in a release build of the tests: 1,500
films, 300 series of 90 episodes each (27,000 episodes), a main file
for every film and episode, and 3,600 plays across 3 people, two in
three of them episode plays across 60 series. The same harness ran on
origin/main (69d34b835) for the "before" column and on this branch for
"after". Each figure is the median of 5 runs after one warm-up,
through `LocalCatalog`, on a 12-thread workstation. On origin/main the
franchise page read one `episode_progress` for each of 40 series
members, and the person page one for each of 60 series credits and
each of 3 people.

| What | Before | After |
|---|---|---|
| A wall's progress read, warm | 0.30 ms | 0.31 ms |
| A touch, on the frame thread | 34.6 ms | 0.02 ms to ask, 2.1 ms when the copy lands |
| The read a touch runs on the reader thread | none | 32.3 ms |
| A wall's progress read in place after a write | 34.6 ms | 32.9 ms |
| The franchise page, 40 series members, 3 people, warm | 1.27 ms | 0.34 ms |
| The person page, 60 series credits, 3 people, warm | 4.75 ms | 0.34 ms |

The touch's frame-thread cost after the move is the read of both files'
versions when it asks, and on landing the adoption and the screen's
read from the copy. The read in place after a write is what a screen
pays when it opens or after a catalog change, and it now includes the
held episodes and the series rule. The warm wall read on the branch
reads both answers, films and series, against films alone before.
