---
name: seasons-and-subgenres
description: "Choose the strips of films and series that the home page offers: the seasons, such as Christmas or Halloween, and the subgenres, such as Heists or Time travel, in spec.seasons and spec.subgenres of the Catalog. Covers the example lists, finding the tags that a library has, and maintaining the lists over time. Use when someone wants a strip, row, shelf, or collection of some kind of film, such as heist comedies, black-and-white films, or short films, when a strip should be renamed, changed, or removed, when a season should start or end on another day or follow Easter or Thanksgiving, when a strip is missing, empty, or has the wrong titles, when one title should be in or out of a strip, or when the subgenres disappeared after an upgrade."
---

This skill is the guide at https://liken.sh/library/docs/guides/seasons-and-subgenres/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Seasons and subgenres

The home page has strips that depend on the day. A season's strip, such
as Christmas, shows on the days that you choose. A subgenre's strip, such
as Heists or Time travel, has its turn every few days, and a row near the end
of the page has every subgenre on every day. Both are lists in the
namespace's `Catalog`:

* `spec.seasons` says which seasons there are, and the first and last day
  of each. The operator knows which titles belong to a season. A `Catalog`
  that doesn't set the field gets four seasons.
* `spec.subgenres` says which subgenres there are, and the rule that puts
  a title in each. The operator has no subgenres of its own, so a `Catalog`
  that names none has no strip of one.

Two example files are ready to copy from:

* [`seasons.yaml`](https://liken.sh/library/examples/seasons.yaml) has a year for a household in
  the United States, with lines for other countries.
* [`subgenres.yaml`](https://liken.sh/library/examples/subgenres.yaml) has 34 subgenres.

Copy only `spec.seasons` or `spec.subgenres` from a file into the `Catalog`
that the namespace has. Each file is a whole `Catalog`, and you can apply it
as it is only in a namespace that has none. If you apply it over a `Catalog`
that you applied before, Kubernetes removes each setting that the file
doesn't have, such as the size of the storage and the Jellyfin server. If
you apply both files in turn, the second one removes the list of the first.
A second `Catalog` under another name stops every `Library` in the namespace,
with the reason `ManyCatalogs`.

Earlier versions of the operator had a list of subgenres built in. If you
upgraded from one and the strips are gone, copy the list from
`subgenres.yaml`, which has all of them.

The commands on this page use a `Catalog` named `media` and a `Library`
named `movies`, both in the namespace `media`. Find your own names with:

    kubectl get catalogs,libraries --all-namespaces

If your cluster's configuration is in git, change the `Catalog` there. A
change that you make with `kubectl` is lost when the tool that applies the
repository runs again.

## Seasons

A season has a strip of films and series at the top of the home page, and
a strip of episodes under it. Each strip needs at least 4 titles. If two
seasons include today, the shorter one has the strips. The other one has
them only if the shorter one has too few titles for either strip. It never
adds a single strip that the shorter one lacks.

Without a list, a `Catalog` has these four seasons:

    spec:
      seasons:
        - theme: christmas
          from: "12-01"
          to: "12-26"
        - theme: valentine
          from: "02-07"
          to: "02-14"
        - theme: summer
          from: "06-15"
          to: "08-31"
        - theme: halloween
          from: "10-01"
          to: "10-31"

Your list replaces this one, so repeat the seasons that you want to keep.
The themes are `christmas`, `halloween`, `thanksgiving`, `newyear`,
`valentine`, `easter`, and `summer`, and each can appear once. You can't
add a season of your own. `seasons: []` turns the seasons off.

### The days of a season

`from` is the first day and `to` is the last, and both are part of the
season. Thanksgiving and Easter are on another date each year, so a day can
be a number of days from one of them:

| Day | Meaning |
|---|---|
| `"12-26"` | December 26 of every year. The quotes keep it as text |
| `thanksgiving` | The fourth Thursday of November, as in the United States |
| `easter` | Easter Sunday of the Western churches |
| `thanksgiving+1`, `easter-46` | That many days after the holiday, or before it: up to 30 for `thanksgiving` and up to 60 for `easter` |

This Christmas starts the day after Thanksgiving, and this new year
crosses from one year to the next:

    spec:
      seasons:
        - theme: christmas
          from: thanksgiving+1
          to: "12-26"
        - theme: newyear
          from: "12-27"
          to: "01-06"

If your household keeps one of these holidays on another date, write dates
that hold it every year. For Thanksgiving in Canada, on the second Monday
of October, use `"10-05"` to `"10-14"`. The example file has more of these.
In a year when a holiday puts the last day before the first, the season has
no days.

The days start at midnight in the `spec.timeZone` of the default
`MediaPreferences`, or in UTC if it has none. A change of `spec.seasons`
replaces the pod of each screen, so the screens go away for a moment. It
needs no scan.

### Which titles belong to a season

The operator looks for signs of the season in what the volume holds, and a
title with 4 points belongs:

| Sign | Points |
|---|---|
| The title names the season | 4 |
| Wikidata has it as a `christmas film` or a `halloween film` | 4 |
| Its subtitles name the season through the running time | 2 to 4 |
| A tag about the season, such as `christmas` | 3 |
| A tag about an object of the season, such as `santa claus` | 1 |
| The plot names it | 2 |
| The tagline names it | 2 |
| Released in the season's weeks, for a title with another sign | 2 for an episode, 1 for a movie or a series |

Two seasons have a rule of their own:

* Halloween also takes every movie and series whose first or second genre
  is `Horror`.
* Summer is about summer blockbusters, so it takes only movies that are not
  documentaries. A release between May 15 and August 31 gives 2 points,
  whatever days you choose for the season. A first or second genre of
  `Action`, `Adventure`, or `Science Fiction` gives 1, and 250,000 votes on
  IMDb give 1. The title and the tagline give none.

## Subgenres

Each entry of `spec.subgenres` is one strip:

    spec:
      subgenres:
        - theme: heists
          name: Heists
          keywords: [heist film, heist]
        - theme: black-and-white
          name: In Black and White
          picture: BlackAndWhite
        - theme: short-films
          name: Short films
          maxMinutes: 40

* `theme` is the key of the strip, in lowercase letters, digits, and
  hyphens. Keep it when you change anything else. The theme of a season is
  not allowed.
* `name` is the heading on the screen.
* `keywords` are the tags that put a movie or a series in the strip. One of
  them is enough. Each is compared with a whole tag, and case doesn't
  matter: `spy` matches the tag `Spy`, and doesn't match `spy film`.
* `picture: BlackAndWhite` takes the movies whose pictures have no color, as
  the `color` fact measured them.
  [In Black and White](https://liken.sh/library/docs/guides/enrichment/#in-black-and-white)
  describes the measurement. A movie with no trickplay images hasn't been
  measured, so it isn't in the strip.
* `maxMinutes` takes the movies that run for at most that many minutes, from
  1 to 240. [How long a movie runs](#how-long-a-movie-runs) describes how the
  operator decides.

An entry needs `keywords`, `picture`, or `maxMinutes`. With more than one of
them, a title that fits any one is in the strip. So `maxMinutes: 40` beside
`keywords: [heist]` is not short heist films. It is every heist title and
every short movie. A list has at most 64 entries, and an entry at most 8
keywords.

### When a subgenre has its turn

The home page shows four subgenres each day, beside the day's genre, person,
set, and list. They take turns. Every subgenre has a strip once before one
comes back, whatever number of titles it has. So the example list of 34 takes
nine days, and then the turns start again in another order. With 8 or more
subgenres, none is on the page two days in a row, and one of 34 comes back
after four days at the earliest. With 4 or fewer, all of them
are there every day.

The turns depend only on the date and on the subgenres that have enough
titles, so every screen shows the same ones. When a subgenre joins or leaves,
all the turns change. A subgenre that was on the page yesterday
can then be there again today, and another can wait longer than usual. The
longest wait is a little less than two rounds of turns, or 17 days with 34
subgenres. A subgenre with fewer than 4 movies and series has no turn.

You don't have to wait for a turn to see a subgenre. The subgenres row,
between the genres and the franchises, has every subgenre with at least one
movie or series, and Enter on one opens all of its titles. To see why a title
is there, use [a query](#see-what-each-strip-holds).

A strip lists its titles by release date, newest first, as a genre's strip
does. A title with no release date is last. The wall that "See all" opens has
the same order, and its sort button has the others.

### How long a movie runs

Use `maxMinutes` for a strip of short films, or for one such as "Under 90
minutes". TMDb has a keyword for a short film, but many short films don't
have it, so `keywords` alone would miss them.

The length of a movie is the longer of two:

* The running time in its `movie.nfo` file, in minutes:
  `<runtime>95</runtime>`.
* The length of its longest video, as the `probe` fact measured it. Another
  version of the movie counts, and a trailer or an extra doesn't.

A video can be cut short, or a disc's bonus feature can be in the place of the
movie. With the longer of the two, such a file doesn't make a feature film a
short one.

A movie of exactly `maxMinutes` is in the strip. The seconds of the last
minute don't count, as on the screens, so `maxMinutes: 40` takes a movie of 40
minutes and 59 seconds, and not one of 41 minutes. A movie with only one of
the two lengths uses that one, and a movie with neither isn't in the strip.

A series and its episodes are never in a strip for their length. A TV special
that you keep in a library of movies is a movie here, so a short one is in the
strip.

### Where the tags come from

The tags are the `<tag>` elements of `movie.nfo` and `tvshow.nfo`, the
metadata files in each title's folder. They have three sources:

* TMDb's keywords, such as `heist` or `time travel`. The `keywords` fact
  writes them when the `Library` names a `tmdb` provider in `spec.sources`.
* Wikidata's classes. The same fact writes them when the `Library` names a
  `wikidata` provider. It asks for these 22 and no others: `christmas film`,
  `halloween film`, `heist film`, `neo-noir`, `cyberpunk`, `comedy horror`,
  `post-apocalyptic film`, `dystopian film`, `spy film`, `vampire film`,
  `zombie film`, `slasher film`, `kaiju`, `disaster film`, `road movie`,
  `martial arts film`, `space opera`, `sword and sorcery film`,
  `gangster film`, `buddy cop film`, `mockumentary`, and
  `swashbuckler film`.
* Tags that a person or another program wrote.

[Keywords and themes](https://liken.sh/library/docs/guides/enrichment/#keywords-and-themes)
describes how to declare the providers.

## Find the tags that a library has

Look at the tags before you write an entry, because a keyword that is
nearly right matches nothing. Ask the `Library` where its files are:

    kubectl -n media get library movies \
      -o jsonpath='{.spec.storage.claim}{" "}{.spec.storage.root}{"\n"}'

This prints the claim and the directory on it, such as
`movies-pvc /media/movies`. If you have the volume mounted on a machine, use
a shell there. If not, start a pod that mounts the claim read-only. Put your
claim in `claimName`:

    kubectl -n media apply -f - <<'POD'
    apiVersion: v1
    kind: Pod
    metadata:
      name: read-tags
    spec:
      restartPolicy: Never
      containers:
        - name: shell
          image: busybox:1.38.0
          command: [sleep, "3600"]
          volumeMounts:
            - name: library
              mountPath: /library
              readOnly: true
      volumes:
        - name: library
          persistentVolumeClaim:
            claimName: movies-pvc
    POD
    kubectl -n media wait --for=condition=Ready pod/read-tags --timeout=2m
    kubectl -n media exec -it read-tags -- sh

A program that has no terminal can send the commands to the pod instead, with
`kubectl -n media exec -i read-tags -- sh <<'SH'`, the commands, and a last
line of `SH`.

In the shell, set `dir` to your library's directory. In the pod it is
`/library` followed by the directory that the `Library` gave. The other
commands need no change:

    dir=/library/media/movies

List the 100 tags that the most titles have, each with its count:

    find "$dir" \( -name movie.nfo -o -name tvshow.nfo \) \
      -exec grep -hoiE '<tag>[^<]+</tag>' {} + \
      | sed 's/<[^>]*>//g' | tr 'A-Z' 'a-z' | sort | uniq -c | sort -rn | head -n 100

List every tag that holds a word, to see how the sources write it:

    find "$dir" \( -name movie.nfo -o -name tvshow.nfo \) \
      -exec grep -hoiE '<tag>[^<]*heist[^<]*</tag>' {} + \
      | sed 's/<[^>]*>//g' | tr 'A-Z' 'a-z' | sort | uniq -c | sort -rn

List the titles that a set of keywords would take. Put the keywords between
the parentheses, with `|` between them. Write a `\` before a period or a
parenthesis that is part of a keyword:

    find "$dir" \( -name movie.nfo -o -name tvshow.nfo \) \
      -exec grep -liE '<tag> *(heist film|heist) *</tag>' {} + | sort

Add `| wc -l` to count them. Run the commands for each `Library` of the
namespace, because a strip holds titles from all of them. An `.nfo` file
writes `&` as `&amp;`. In the `Catalog`, write `&`.

When you are done, delete the pod:

    kubectl -n media delete pod read-tags

If the lists are empty, the titles have no tags yet. Check that the
`Library` names a provider that serves the `keywords` fact, and wait for its
`Job`s to finish.

## See what each strip holds

The scan writes a row to the `themes` table of the catalog for each title of
each strip. [Query the catalog](https://liken.sh/library/docs/guides/catalog/#reading-the-catalog-by-hand)
to read them. The `Database` is named for the `Catalog`, as in
`<catalog>-catalog`. Count the titles of every subgenre:

    kubectl liken sqlite query media-catalog -n media \
      "SELECT theme, name, COUNT(*) FROM themes WHERE season = 0 GROUP BY theme, name ORDER BY COUNT(*)"

Count the titles of every season, with episodes apart:

    kubectl liken sqlite query media-catalog -n media \
      "SELECT theme, IIF(kind = 'episodes', 'episodes', 'movies and series'), COUNT(*) FROM themes WHERE season = 1 GROUP BY 1, 2"

An entry of your list that is missing from the answer has no title. List the
titles of one strip, and why each one is in it:

    kubectl liken sqlite query media-catalog -n media \
      "SELECT COALESCE(m.title, s.title), t.score, t.evidence FROM themes t LEFT JOIN movies m ON t.kind = 'movies' AND m.library = t.library AND m.id = t.item LEFT JOIN series s ON t.kind = 'series' AND s.library = t.library AND s.id = t.item WHERE t.theme = 'heists' AND t.kind <> 'episodes' ORDER BY t.score DESC"

The evidence is a list of signs, each with its points and what was found:
`[["keyword",4,"heist"]]` is a tag, `class` is a class of Wikidata's,
`picture` is the measured pictures, and `length` is how long the movie runs,
as in `[["length",4,"22 min"]]`.

### Read the two lengths of a movie

The catalog has the length of each video, in minutes:

    kubectl liken sqlite query media-catalog -n media \
      "SELECT f.path, f.duration_ms / 60000 FROM files f JOIN file_items i ON i.library = f.library AND i.path = f.path JOIN movies m ON m.library = i.library AND m.id = i.item WHERE m.title = 'The Lamplighter' AND f.type = 'video' AND f.role = 'primary'"

A length of 0 is a video that the `probe` fact hasn't read, or can't open. The
running time is in the `movie.nfo` file. In a shell that
[has the volume](#find-the-tags-that-a-library-has):

    grep -i '<runtime>' "$dir/The Lamplighter (1923)/movie.nfo"

The longer one decides. If the running time in the file is wrong, correct it,
and the next scan reads it.

## Apply a change

1. Edit the list in the `Catalog`, and apply it the way you apply the rest
   of the cluster. The API server refuses an entry that can't work, and its
   message says what to write.

2. Wait for the next scan of each `Library`, which is once an hour unless
   `spec.scan.schedule` says something else. To scan sooner, ask for one:

       kubectl liken library rescan movies -n media

   Without the `kubectl liken` plugin, write the time yourself:

       kubectl -n media patch library movies --type merge \
         --field-manager=library-refresh \
         -p "{\"spec\":{\"refresh\":{\"scan\":\"$(date -u +%Y-%m-%dT%H:%M:%SZ)\"}}}"

   Both are a request for one scan. Don't write the time in the `Library`
   that you keep in git.

3. Watch for the scan to finish:

       kubectl -n media get jobs -l library.liken.sh/library=movies,library.liken.sh/worker=walk

   A `Job` that was running when you changed the list uses the old one, so
   wait for the `Job` that starts after it.

4. Run the [query](#see-what-each-strip-holds) that counts the titles, and
   check each entry that you changed.

A scan reads every title again, opens no video, and asks no provider for the
sake of the list. A change of `spec.seasons` needs only step 1, because the
scan already knows the titles of every season.

## Maintain the lists

These are the steps for each request that a person makes. They are the same
for a person and for an agent.

### Start with no list

1. Check whether there is one:

       kubectl -n media get catalog media -o jsonpath='{.spec.subgenres[*].theme}{"\n"}'

2. Copy `spec.subgenres` from
   [`subgenres.yaml`](https://liken.sh/library/examples/subgenres.yaml) into the `Catalog`, and
   leave its other fields as they are. Don't apply the file over a `Catalog`
   that exists, because that removes the settings that the file doesn't
   have.
3. [Apply the change](#apply-a-change), and count the titles of each strip.
4. Take out the entries with fewer than 4 titles, or leave them for a library
   that grows. They do no harm. Ask the household which of the others it
   doesn't want.

### Add a strip that someone asked for

Someone asks for "a strip of submarine films".

1. [List the tags](#find-the-tags-that-a-library-has) that hold the word, and
   the words near it, such as `submarine` and `u-boat`.
2. Choose the tags that say what a film is about. Leave out a tag that is
   wider than the request, such as `ocean`.
3. List the titles that those tags would take, and read the list. With fewer
   than 4, tell the person that the strip wouldn't appear, and offer a wider
   set of tags or tags of their own.
4. Write the entry, with every tag you chose:

       - theme: submarines
         name: Submarines
         keywords: [submarine, u-boat]

5. [Apply the change](#apply-a-change), and check that the count is what
   step 3 gave.

### Add a strip that needs two things at once

A list of keywords means "any of these". It can't say "both of these", or
"this and not that", and it can't read a genre, a year, or a rating. So
`keywords: [heist, comedy]` is not heist comedies. It is every title with
either tag.

First look for one tag that means both, such as `comedy horror`. If there is
none, write a tag of your own:

1. List the titles with the first tag, and choose the ones that are also
   comedies. The `<genre>` elements of the same file help:

       find "$dir" \( -name movie.nfo -o -name tvshow.nfo \) \
         -exec grep -liE '<tag> *(heist film|heist) *</tag>' {} + \
         | tr '\n' '\0' | xargs -0 -r grep -liE '<genre> *comedy *</genre>'

2. Show the list to the person who asked. With fewer than 4 titles, the strip
   wouldn't appear.
3. Add the tag to the `.nfo` file of each title that they chose, beside its
   other tags:

       <tag>heist comedy</tag>

   This writes to the volume. The pod above can do it if you start it
   without `readOnly: true`, and if the volume accepts writes.
4. Add an entry with that tag, and [apply the change](#apply-a-change):

       - theme: heist-comedies
         name: Heist comedies
         keywords: [heist comedy]

A new film gets no such tag on its own. Repeat step 1 when the library has
grown.

### Rename, change, or remove a strip

* To rename it, change `name` and keep `theme`.
* To make it wider or narrower, change `keywords` or `maxMinutes`. For
  `keywords`, list the titles of the new set first.
* To remove it, delete the entry. The scan removes its rows, and the titles
  and their tags stay as they are.

### Change the seasons

1. Read the list that is in use:

       kubectl -n media get catalog media -o jsonpath='{.spec.seasons}{"\n"}'

2. Write the whole list in the `Catalog`, with the change in it. A list with
   only the new season turns the others off.
3. For a holiday that moves, count from it as
   [the days of a season](#the-days-of-a-season) describes, and don't write
   this year's date.
4. Count the titles of the season. One with fewer than 4 has no strip.

### Put one title in a strip, or keep it out

To put a title in a subgenre, add one of the entry's keywords to its `.nfo`
file as a `<tag>`. For a season, a tag such as `christmas` gives 3 of the 4
points, so the title needs another sign, such as a tagline or a plot that
names Christmas.

To keep a title out, read its evidence and remove what it names:

* For `keyword`, delete the tag from the `.nfo` file.
* For `length`, write the right running time in the `movie.nfo` file, as in
  `<runtime>95</runtime>`. If the movie is as short as that, there is no
  setting that keeps it out.
* For `tagline`, write another one in the `.nfo` file. The `tagline` fact
  fills an element that you leave empty.
* For `class` and `picture`, there is no setting for one title. You can take
  the name of the class out of the entry's `keywords`, or `picture` out of
  the entry, and that affects every title of the strip. The titles that also
  have one of the other keywords stay. A season has no keywords to
  change, so a title that Wikidata has as a `christmas film` stays in
  Christmas.

The evidence of a subgenre names only one sign, so a title can stay in the
strip for another tag. Read the evidence again after the next scan.

The `keywords` fact doesn't write a tag again after you delete it, with one
exception. If the tag was the only one that TMDb gave the title, the fact
takes the deletion for the work of another program. Set `removed: true` on
its entry in `.liken/keywords.yaml`, in the title's folder, to prevent that.

### Review the lists

Every few months, or after the library has grown:

1. Count the titles of each strip. Look at the entries with fewer than 4, and
   at the ones that are missing from the answer. Each needs a better keyword,
   or can go.
2. List the 100 most common tags, and offer the household the ones that would
   make a strip and have none. Leave out tags that say little about a film,
   such as `based on novel or book`.
3. Read the titles of the largest strips. A keyword that is too wide shows
   there.

## When a strip is wrong

| What you see | What to check |
|---|---|
| No subgenre ever appears | `spec.subgenres` of the `Catalog` is empty. The operator has no list of its own |
| A new entry has no rows | A full scan must start after the change. Then compare the keywords with the tags of the library, letter for letter |
| A subgenre is in the subgenres row but has no strip of its own | It needs 4 movies and series. After that it waits for [its turn](#when-a-subgenre-has-its-turn), which comes about every nine days with 34 subgenres |
| A subgenre has rows but isn't in the subgenres row | The row leaves out a subgenre until the catalog has one of its movies or series. Rows for episodes alone don't count |
| Every strip lost its new titles | The `keywords` fact may have no provider. Read the message of the `Library`'s `Sources` condition |
| A strip has the wrong titles | Read the evidence. Take out the keyword that is too wide, or [keep one title out](#put-one-title-in-a-strip-or-keep-it-out) |
| In Black and White is empty | The movies have no trickplay images, or `spec.color.enabled` of the `Library` is `false` and no other cluster measures them |
| A movie is missing from a strip with `maxMinutes` | [Read its two lengths](#read-the-two-lengths-of-a-movie). One of them is over the limit, or the movie has neither yet. A series is never in the strip |
| A feature film is in a strip with `maxMinutes` | Its video is cut short, or is not the movie, and its `movie.nfo` file has no `<runtime>` or a wrong one. Write the right one, and replace the video |
| A season isn't on the home page | Today must be in its days, in the household's time zone, and it needs 4 titles. A shorter season that includes today has the strips |
| The strips don't follow your list, or change from one scan to the next | `spec.movies.image` or `spec.series.image` of the `Library` names a scan image of its own, and its program ignores the list. Take it out, or use the project's image for [the scan](https://liken.sh/library/docs/guides/scanning/#when-a-scan-runs) with the operator's tag |
| The scan `Job` ran and nothing changed | Read the log: `kubectl -n media logs job/<job> -c scan` |

[Scanning](https://liken.sh/library/docs/guides/scanning/#a-job-that-does-not-start-or-that-fails)
describes a `Job` that doesn't start or that fails.
[Catalog](https://liken.sh/library/docs/reference/catalogs/#spec--subgenres) describes every field.
