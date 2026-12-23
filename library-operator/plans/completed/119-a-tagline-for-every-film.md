# 119, A tagline for every film

Proposed and built on 2026-12-23. No drill has run on a cluster.

## The problem

The media browser leads a film's card with its tagline, because the poster
beside it already has the title. A film with no tagline leads with its title,
so the card says it twice. In one library, 1,622 of 1,634 `movie.nfo` files had
no tagline.

Radarr writes an empty `<tagline />` beside the plot and the genres. The
`overview` fact owned the plot, the tagline, and five more elements as one
group, and a file with a plot is no gap for it. So nothing asked TMDb for the
tagline, although the details call that the fact makes has it.

Radarr also writes its files again. In that library, the overview fact had
written 1,370 of the films once, and 1,357 of those files had another group by
now. So one fill is not enough: Radarr empties the element again.

## A fact of its own

The `tagline` fact owns the one `<tagline>` element, as each rating owns its
own. It runs in the `nfo` container after `overview`. Only TMDb serves it,
because OMDb and TVmaze have no taglines.

- **It fills and never takes over.** The other `.nfo` facts write their group
  over whatever another program left when they have no record of a write. This
  one asks only where the element is empty or missing. It reads the file again
  under its lock after TMDb answers, so a tagline that arrived in between
  stays. Every other byte of the file stays too.
- **An element with no text is a missing one**, both in the gap and in the
  fight check. With the check of the other facts, the hash of `<tagline />`
  would differ from the one in the ledger, and each film that Radarr wrote
  again would be a fight.
- **A tagline of another writer is a fight only in one case**: a refresh finds
  it in the place of one that this fact wrote. A title that the fact never
  asked about gets no ledger.
- **The text is one line**, with no control character, because one of those
  makes the whole file unreadable.
- **It covers series as well.** The browser leads a series' card with its name,
  but its page and the banner show the tagline, and the plot only where there
  is none. The overview fact wrote the tagline of a new series before, so a
  fact for films alone would have taken it away.

## When another program empties it

The ledger keeps the tagline and the ids of its title, as a rating's ledger
keeps the score. The walk uses it where the file has none, so the screens and
the themes never lose it, and no request is made.

    items:
      - path: .
        provider: tmdb
        id: {tmdb: 4242}
        tagline: The ice remembers.

The file gets it back when the attempt is 30 days old. That costs one request
and one write for each film in 30 days, however often Radarr writes. If a
person corrects the title's ids, the walk doesn't use the kept tagline, and the
fact asks at once. A file that lost everything, because Radarr deleted it, is
asked about at once too.

## What an upgrade does

- **A file that another program wrote** has no overview ledger, or one whose
  hash doesn't match. The fill changes neither. In the library above, the same
  13 overviews match their ledgers before and after.
- **A file that the operator wrote** has an overview ledger whose hash covers
  the tagline. The fight check accepts the hash of the old group as well as the
  new one, so the overview is still the fact's own. Without that, a refresh of
  the overview would find a fight in each such file. The next write records the
  new hash.
- **A tagline that an earlier version wrote** stays. The new fact has no record
  of it, so it is another writer's, and a refresh doesn't change it.
- **The first full walk after the upgrade fills the library.** Its `Job` runs
  every phase. Open gaps alone start no `Job`, so a library that walks once a
  day waits for that walk, or for `kubectl liken library rescan`.
- **A `tmdb` provider with `spec.facts`** serves no tagline until a person adds
  the fact to the list, as with every new fact. Its overview no longer writes
  one either.

A new film gets its tagline in its first walk, in the pass that follows
`identity`.

## What it costs

One request for each title with no tagline, through the client and the pace
that the other TMDb facts of the container share. The pace of 50 ms puts 1,600
films at 80 seconds or more, but the volume is slower than that. The `keywords`
fact does the same work for a film, one request, an edit of the `.nfo` file,
and a ledger, and its attempts in that library are 1.1 seconds apart at the
median. So 1,600 films take about half an hour. A library with many
thousands can reach the `Job`'s limit of two hours. Each film's attempt is
on the volume by then, so the next `Job` goes on from there.

- **No tagline at TMDb** is a miss, and it stands for 30 days. So is a `404`,
  which TMDb gives for a title that it deleted. Any other failure is an error,
  and the fact asks again after a day.
- **A folder that refuses the ledger** costs no request. The attempt goes into
  the catalog alone, and the next walk removes it. A volume that is mounted
  read-only would otherwise cost one request for each film on every walk.
- **A `Library` with no `tmdb` source** doesn't run the fact.

## The themes

A tagline that names a season gives 2 of the 4 points that put a title in it
([plan 110](110-seasons-and-themes.md)), except in Summer. So a film whose plot
also names Christmas can join Christmas. A film with neither sign can't join
by its tagline alone. Subgenres don't read the tagline. The fact writes the
title's themes with its tagline, and each walk scores them again.

## What was set aside

- **The overview fact fills what is missing.** Its hash would then cover the
  plot and the genres that Radarr wrote. Each later write of Radarr's would
  read as a fight, for 1,600 films. A film with no tagline at TMDb would also
  need a second kind of attempt in one ledger.
- **A write as soon as the element is empty.** The fact has the tagline in its
  ledger and could write it on every walk. Radarr and the fact would then change
  the file for each other for ever, and Jellyfin reads each change.
- **The tagline from TMDb into the catalog alone.** Kodi and Jellyfin read the
  file, and the volume is the source of truth.
- **A record in the overview's ledger for the old group.** The walk doesn't
  write to the volume, and a pass over every ledger would be a migration for a
  check that two hashes answer.

## Proof

The tests run the fact against TMDb's client and a volume. They cover each form
of an empty element, a tagline that is there, one that arrives during the ask,
a year in which Radarr writes the file every day, a corrected id, a deleted
file, an upgrade with each kind of overview ledger, a refresh, a miss, a `404`,
an error, a folder that refuses the ledger, a file that takes no edit, a series,
and the theme of a season. The group check and the edit also ran in memory
over the 1,634 files of the library above. Where the file had an empty element,
no other byte changed.
