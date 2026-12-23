# 110, Seasons and themes

Proposed and built on 2026-12-22, in the operator and in the media
browser. The operator's tests pass. No drill has run on a cluster. The
count of the dialogue in subtitle files is written and tested, and
nothing calls it yet, as "What stays open" says.

## The problem

The catalog knows a film's genres and nothing else about what it is
about. So the home page can offer Horror every day of the year, and it
can't offer the Christmas films in December. No provider gives one field
that answers it. A film with a Christmas tree on its poster can have
"Christmas" in no title and no plot, and a film that mentions it once in
its plot is not a Christmas film.

The same gap hides the subgenres. Heist films and neo-noir are what a
person asks for by name, and TMDb's genres are too wide to hold them.

## The rule

A pure function scores each title against each theme from separate
signals, and a title is a member at 4 points. No one weak signal is
enough. The walk runs it on what the volume holds, and it stores the
evidence with the score, so a person can read why a title is in a strip.

| Signal, for a theme of the calendar | Points |
|---|---|
| The title names it | 4 |
| Wikidata puts the title in the theme's class | 4 |
| 12 lines of dialogue in 7 tenths of the running time; 8 in 5; 5 in 3 | 4; 3; 2 |
| A keyword about it, or only about an object of it | 3, or 1 |
| The plot names it | 2 |
| The tagline names it | 2 |
| Released in its weeks, beside another signal | 2 for an episode, 1 for the rest |

Two themes add a rule. Halloween takes a film or a series whose first or
second genre is Horror. Summer has no holiday to name, so it is about the
big films of a summer: a release from 15 May to 31 August gives 2, a first
or second genre of Action, Adventure, or Science Fiction gives 1, and
250,000 votes on IMDb give 1. It holds films alone, and no documentary.

The themes of the calendar are Christmas, Halloween, Thanksgiving, New
Year, Valentine's Day, Easter, and summer. A subgenre has one signal: a tag
that names the genre itself. Twenty of them made a strip that read as one
subject in a test library. Ten others did not, such as coming of age and
psychological thriller, whose members on Wikidata are too mixed.

## The contract

- **The `themes` table** holds one row per title and theme, and only
  for a member. `name` is the strip's heading, so a theme that the
  operator adds needs no release of the browser. `season` is 1 for a
  theme of the calendar, which a browser draws only in its window.
  Themes that no Catalog names still have rows, because the walk doesn't
  read the Catalog.
- **The `keywords` fact** writes `<tag>` elements, and serves movies and
  series. It is a set fact, so the answer is the union of the sources.
  Tags have many writers, so the fact edits one tag at a time and never
  takes out a tag it didn't write. `.liken/keywords.yaml` names the
  source of each tag, which tags were there before, and which ones a
  person took out, and those stay out.
- **The `tmdb` block** serves it from the keywords endpoints.
- **The `wikidata` block** is new and needs no account. One request asks for
  every member of 22 classes, by IMDb id, and the fact finds its titles
  in the answer. No request names a title of the library.
- **`Catalog.spec.seasons`** is a list of `{theme, from, to}` with
  Christmas, Valentine's Day, summer, and Halloween as its default. An
  empty list turns the seasons off. A `from` later than its `to` crosses
  the new year. The operator passes the list to each screen as JSON in
  `LIBRARY_SEASONS`, as it passes the language preferences.

## Decisions

- **The fact has a run of its own** and is not one more nfo fact. An nfo
  fact owns a whole group of elements, and it stops with a `fight` when
  another program changed the group. Jellyfin and people write tags, so
  the keywords would stop on most titles, or erase what others wrote.
- **A title is asked about again every 30 days**, found or not, because
  both sources are written by their communities and keep growing. Where one
  source fails, the attempt is `partial`, and the title is asked about
  again the next day. Where Wikidata is the only source and doesn't
  answer, the titles keep their gap with no attempt, as the
  `alternate-titles` fact does with a file it can't read. A failure of
  Wikidata never fails the `Job`.
- **A tag from Wikidata is the class's own label in lower case**, such as
  `heist film`, in the way TMDb writes its keywords. Jellyfin shows it on
  the title's page and filters by it. Only the ledger says that a tag
  came from a class, so the same words from a person count as a keyword.
- **The score takes the classes from the ledger alone**, and never from
  the tags. A media server that saves its own metadata can write the file
  again with TMDb's keywords, which it knows, and without `heist film`,
  which it doesn't. That looks like a person who removed one tag. So a
  tag's removal is judged beside the tags of the same source: the fact
  believes a person where another tag it wrote from that source is still
  there, and otherwise it writes the tags back. Where a source gave a title
  one tag, a person who removes it looks the same as that server, and the
  tag comes back.
- **A fact marks the rows it writes, so the sweep of a walk keeps them.**
  The phases run beside the walk. A fact can give a title a theme after
  the walk read its folder, and the sweep deletes every row with no mark
  from the walk or later. The mark is written before the row. The first
  design read the time of the title's attempts, and it kept stale rows:
  an attempt can fail, or belong to a fact that writes another table, or
  come from a clock that was wrong.
- **A title's themes are updated in place**, and only a theme it left is
  deleted, because each row that is deleted and written again is a new
  version that every screen receives.
- **The copy of the classes goes by age.** The query service sends no
  `ETag` and no `Last-Modified`, so `If-None-Match`, which the IMDb files use,
  can't work. A copy answers for seven days, and an old copy answers when
  the service doesn't. An answer in which most classes have no member is
  refused, because it would take tags off every title.
- **The keywords don't come with the details call.** TMDb can append them
  to it, and that would save a request only for a title that needs both.
  Each fact has a gap of its own, and a library that is already enriched
  needs the keywords alone.
- **Only a source that answered takes a tag back.** A provider that is
  not Ready, a title with no id for the provider, and a request that failed
  all say nothing about the title's keywords, so the tags of that source
  stay. The same holds for a class that comes back empty: the copy keeps
  the members it had.
- **The ledger is written before the `.nfo` file.** It names the tags to
  add and to take out as `pending`, and the second write of the ledger
  takes the mark off. In the other order, a run that ended between the two
  writes would leave tags that look like another program's, or a missing
  tag that looks like one a person took out.
- **An edit is read back before it is written.** The parser accepts files
  that are not well formed, and it can put the end of the root in the
  wrong place. A tag written there is outside the root, no reader finds it,
  and each ask would add one more. The fact leaves such a file as it is.
- **Keywords are listed word for word** where a prefix would be wrong.
  TMDb's vocabulary has `eastern europe`, `easter island`, and
  `summerslam`, which are not about Easter or summer.
- **Mood strips are out.** The one open set of data that rates films by mood,
  MovieLens, has a licence that a public repository can't take it under.

## The strips

- **A season has one or two strips** under the continue-watching row: its
  films and series, and its episodes. Each needs 4 titles. Where two
  seasons hold the day, the shorter one shows, and it gives way to the
  other where it has too few titles for a strip.
- **The order is the day's own.** The browser draws the titles one by one,
  seeded by the date and the theme, each with a chance that grows with the
  cube of its score. By the score alone, the many titles at 4 points
  crowd out the few that are about the season. The wall behind the strip
  is strongest first, because a wall that changed overnight would lose a
  person's place.
- **The wall of a season's episodes draws stills**, four across, as a
  series' page does. Under the posters of their series, the episodes of
  one long series would all look the same.
- **The season leads the banner.** Its episodes don't feed the banner,
  which would show an episode as its series and not say why.
- **A subgenre takes the genre's place in the day's draw**, so the page is
  no longer. The subgenres weigh together what the genres do. By their
  counts alone they would almost never be drawn.
- **The browser follows the `themes` table**, because a scan can add a
  theme to titles that don't change. A catalog without the table has no
  themes, and the rest of the page is the same.
- **A film's page doesn't say why the film is in a season.** The line was
  tried at the foot of the page, too far from the strip to answer the
  question there. The evidence stays in the row.

## What stays open

- **The dialogue.** The function that counts a subtitle file and the
  points for the count are here and tested. Nothing calls them yet.
  The walk can't read the files itself: a library of a few thousand
  subtitle files would read all of them over the network on every walk.
  The phase that reads the text of the subtitles counts each file once and
  keeps the count in its ledger, with the version of the vocabulary beside
  it, so that a change of the words makes the count again. The walk hands
  the stored counts to the score.
- **TMDb's keywords against the live service.** The tests use the shapes
  of TMDb's reference.
