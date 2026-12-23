# 111, Search in the dialogue

Proposed on 2026-12-22 and built on 2026-12-23. No drill on a cluster has
run yet.

## The problem

A person remembers a line of a film and not its title. The search of the
media browser matches titles, people, studios, and plots, so the line
finds nothing.

The words are on the volume. Some videos have a subtitle file beside
them, and most of the rest have a text subtitle track inside. Nothing
reads that track today, because the usual tool, ffmpeg, reads a video
from end to end to extract it. For one film of 5 GB that is minutes of
the network and the disk, and for a library it is days.

## The contract between the two halves

The catalog says which text exists and where it is. The volume holds the
text. Each screen makes its own index. This is how art works: the catalog
holds the path of an image, and the browser reads the image from the
library volume that it mounts read-only.

```sql
CREATE TABLE dialogue (
    library  TEXT NOT NULL DEFAULT '',
    path     TEXT NOT NULL DEFAULT '',
    language TEXT NOT NULL DEFAULT '',
    text     TEXT NOT NULL DEFAULT '',
    source   TEXT NOT NULL DEFAULT '',
    modified INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (library, path, language)
);
```

- `path` is the video, as in `files.path`.
- `language` is the shortest code of the language, such as `en`. A
  subtitle file named `eng` and a track tagged `en-US` are both `en`, so
  one language is one row. It is empty where nothing names the language.
- `text` is a SubRip file, relative to the library root. `source` is
  `sidecar` for a file beside the video, and `track` for one that the
  operator extracted.
- `modified` is the text file's modified time, so a reader reads a file
  again when the value changes.

A missing table, a missing volume, or a file that does not open means
that the video has no dialogue to search. Every other search answers as
before.

The table has rows for every language that a subtitle file has. The
browser decides which of them it indexes.

### Why the catalog does not hold the text

The first design put the compressed text in the row. It worked in a
prototype, and it cost each copy of the catalog about 160 MB for a
library of 1,600 films and 200 series, on every screen, every `Job`, and
every durable replica, and all of it went over the gossip network. A
path costs a few hundred bytes for each video. The text is also a file
that a person can read, correct, and delete, and a lost catalog gets its
rows back from a walk.

## The operator's half

### The fact

`dialogue` is a fact of the library `Job`, in a phase of its own that
waits for the probe. It is not a worker `Job`, because it decodes nothing.
It is not a part of the probe, because then a video whose text fails would
open the probe's gap again.

For one video and one language:

1. A `.srt` file beside the video is the text as it is. The full one comes
   before the one for the hearing impaired. A forced file holds only the
   lines in another language, and a commentary is not the film's dialogue,
   so neither one is a text.
2. Otherwise the fact chooses a track in the video: a full one, then one
   for the hearing impaired, then a forced one as the last resort, and
   never a commentary. A track with fewer than a fifth of the lines of the
   largest track in its language counts as forced. It writes
   `.liken/dialogue/<video file>.<language>.srt`. The name has the video's
   whole file name, because a folder can hold one film as an `.mkv` and an
   `.mp4`.

The languages are the household's subtitle languages. Where the household
states none, they are the library's. A video with text in none of them
gives a track that names no language, in a file with `und` in its name.

### The reader

The new package `subtitletracks` finds each line through the index that
the file already has: the cues of a Matroska file, and the sample table of
an mp4 file. A film costs one small read for each line. Measured on 58
films with 309 GB of video, the median was 1,442 reads and 1.0 MB.

The time is the seeks of the disk. Films took 3 to 17 seconds each on a
quiet disk, and a median of 41 seconds while other programs read the
same disk. So the fact reads one video at a time with four reads in
flight, and it tells the kernel not to read ahead.

A Matroska file whose cues leave out the subtitle track is a miss with
that reason. Of 180 files with English text, 5 were like that. The
only other way to read one is from end to end.

The files come from anywhere, so the package checks every size and offset
that a file states before it uses it. All the parts of one file spend one
budget: the bytes of its index, its count of text tracks, its count of
lines, and the bytes of its
blocks as they are stored and again after they are decompressed. A limit
for each element or each track is not enough, because a file has as many
as it likes. A file of 5 KB, whose index named one block 3,000 times, took
3 GB under such limits. With one budget it is a miss.

A track with too many lines, or with damaged tables, loses only itself, and
up to one damaged block in 20 loses only its line. What a damaged track of
an mp4 file has spent stays spent, because the time went into it. A file
with more than 256 text tracks is a miss.

A subtitle file beside the video has limits of its own: 8 MiB, and the
first 200,000 cues. The reader holds one line at a time and not a list of
them.

The container's limit is 128Mi, twice the default. Its process took 18 MB
for a film with 1,600 lines.

### A read that does not end

The newest arrival is first in the gap. So a file that ends the container
would end the container of each `Job` after it too, and no other video of
the library would get its text. The fact writes an `error` attempt to the
ledger and to the catalog before it opens a video or a subtitle file beside
it, and replaces it when the read ends. A crash then costs that one video a
day. A shutdown takes the attempt back.

The same write is the test of the folder. A folder that does not take it
does not take the text, so its video is not read. A read-only volume ends
the phase, and the rest of the gap has an error in the catalog until the
next walk. A video that has left gets no ledger, because the write would
bring back its folder.

One video has five minutes. The languages that are finished by then stay,
the rest is tried the next day with the whole five minutes, and a second
try that is too slow is a miss, so a slow volume does not cost the same
read each day.

A subtitle file that does not open, or a language that failed, makes the
attempt `partial`. The texts that were read stay, and the rest waits a day,
although the ledger has no entry for the file that the walk lists.

A download manager can put another file at the path during the read. The
fact compares the path with the file it opened, before it writes a text and
again before it writes the ledger. Where they differ, it removes the text it
wrote and leaves the video to the next walk. The time of an answer is when
its read began, so the walk also finds a file that landed after the last
comparison.

### Symbolic links

A library of links to videos that are elsewhere is an ordinary one, so the
fact reads through a video that is a link, and writes the text beside the
link. It goes through no link in `.liken/`, to write, to read, or to list,
because a link there can lead to a file outside the library. Where a link is
in the place of a text, the new text takes its place, even with the same
words, or the walk would never have a text to list.

### The ledger

`.liken/dialogue.yaml` has one entry for each text of each video, the
subtitle files beside a video included, with the text's modified time and
its count of lines. The attempt names the languages that it has an answer
for, found or not. The walk makes the rows from the ledger and from the
files it lists, and it opens no text.

The entry also holds the count of the lines that name a theme of the
calendar ([plan 110](110-seasons-and-themes.md)), for a subtitle
file and an extracted text alike. The walk gives the counts to the theme
score of the film or the episode, and the fact writes the themes as soon as
it has counted. A count made with an earlier vocabulary opens the gap, and
the fact then reads the text files again and not the videos. A count that a
later vocabulary made stands, so two clusters with different releases do
not each count again after the other.

A folder can arrive from anywhere with a ledger inside it, and a screen
opens the path in a row. So the walk takes only a path in the folder's own
`.liken/dialogue/` from a ledger, and any other path names nothing.

The walk opens the gap of a video again when the ledger and the volume
differ:

- Another video took the path. The rule is the one the other file facts
  have.
- A subtitle file arrived, changed, or left.
- An extracted file is gone or changed. A changed file is read again and
  not replaced, so a correction by hand stays.
- The cluster looks for a language that the attempt does not name. A text of
  a track that names no language answers for every language without one, so
  when that text leaves, its answers leave the attempt too.

The fact removes an extracted file that its ledger no longer names. The
extracted text of a video that left goes the way its other outputs do
([plan 101](101-outputs-of-a-file-that-left.md)): a full walk
names it, and the close container checks again and removes it.

### Two clusters on one volume

Two clusters can read one volume with different languages. The fact keeps
each current text in a language that its own cluster does not look for, and
the attempt keeps that language, so neither cluster deletes or repeats the
work of the other.

A cluster that must only read sets `spec.dialogue.enabled` to `false`. It
then has no dialogue phase and no gap, and its walk still makes the rows of
the texts that the other cluster wrote. The field is `true` when it is
absent, because the fact asks no provider and reads about 1 MB of a film.
The facts that are off by default read every video from end to end or
download files.

### The backlog

The first run on a library has hours of work. The phase has the time limit
of the probe, 15 minutes, and the operator starts the next `Job` while the
gap is open. The gap has the newest arrival first, and the phase reads its
gap again every 30 seconds, so a film that arrives during a `Job` is next
as soon as the probe has read it. A webhook's `Job` reads only its own
folders.

Set aside: a worker `Job` like the one of the trickplay fact. It exists so
that a decode never holds back a walk, and it costs a second pod, a list
on the bus, and a rescan for each video. A phase that ends after 15
minutes holds back a walk for no longer than the probe does.

### The size of a claim

The rows are about 7 MB. The default of `spec.storage.size` still changes
from `2Gi` to `4Gi`, because the browser keeps its index on the same claim
and the catalog itself has grown:

| On a screen's claim | MiB |
|---|---|
| The catalog at rest, 1,600 films and 200 series | 1,120 |
| The same during a first sync, one and a half times that | 1,690 |
| The index of the dialogue | 165 |
| The same while a new index is built beside the old one | 330 |
| The largest sum, a first sync and then a rebuild | 2,020 |

A `2Gi` claim is 2,048 MiB. The operator changes no claim that exists, so
the [catalog guide](../../docs/content/docs/guides/catalog.md) says what a
person does for one that is too small.

## The browser's half

### The index

Each screen builds its own index, in a file beside its copy of the
catalog, from the `dialogue` rows and the text files that they name. The
index is an SQLite FTS5 table of the lines. It is a cache: the browser
builds it again when it is missing, damaged, or from another version.

The build runs on a thread of its own at the lowest priority, films
first. A file that does not open, or that is older than its row, waits
for a later pass. Each library has a reader of its own, so a share that
hangs delays only its library.

The index shares its volume with the catalog, which must not run out of
room:

- It grows while the volume has 512 MiB free. Below that it stops growing,
  and searches and removals go on. It grows again when the volume has 528
  MiB.
- Below 128 MiB free, the browser deletes it.
- A copy of the catalog that is still filling names few videos. When it
  names less than half of the videos in the index, the browser removes
  none until the catalog names them all or 30 minutes have passed.

A reader opens the index only while nothing deletes it. SQLite's file
locks do nothing between two parts of one process, so a reader that opened
the old file and the new shared memory cut that memory short under the
writer, and the process ended.

### The search

Titles answer on each key press, as before. The dialogue answers from three
words on, or sooner when no title matches, on a thread that the next key
press interrupts.

An exact phrase comes first. When the phrase is long and rare, lines with
the same words close together stand beside it. Lines with one word wrong
come only when neither finds anything. Titles and dialogue fold a text the
same way: an apostrophe makes no difference, and "gonna" finds "going to".

A video shows once, with its best line. A tie goes to the languages that
the screen prefers, and then to the video's first audio language. A series
matches when one of its texts holds every word, and its card names the
episode.

A title equal to the text comes first, then the titles that start with
it. An article that the title does not have hides nothing, so "the
undertow" finds *Undertow*.

### The wall

Lines stand as frames with the words under them, in runs of their own after
the titles that match by name and before the matches in a plot. Loose
matches are last. At most 12 lines show, two for each series. An answer
that comes late never moves the card in focus.

A line opens the title's page with "Play from" in focus. The video starts
five seconds before the line, and the button shows the line's own time. A
play from a line changes no saved place, no watched mark, and nothing in
the row of titles to continue, because a person often looks up one scene.

### Memory

The words that a title search reads stay in memory. A test builds them for
a large catalog, and [plan 39](39-search-and-the-keyboard.md) set its
ceiling at 20 MB. The ceiling is now 28 MiB. It catches a change that makes
the list much larger, and it is no limit of a machine.

## Proof

- The tests of the fact run it over small films that the test builds, from
  the walk to the rows: a track, a subtitle file, each change that opens
  the gap, each kind of miss, and a catalog that was lost.
- On a workstation, the operator's own binary ran the scan, the probe, and
  the fact on real folders of a library through a read-only mount, with
  the writes in an overlay. One film gave 1,589 lines, and each of the 28
  videos of a series gave a text.
- Under a memory limit too small for its file, the kernel killed the
  process in the middle of the first film. The next process left that film
  and read the second one.
- One film took its Christmas theme from the lines of a track inside the
  video alone, and one from a subtitle file, with the counts that an
  earlier measurement of the whole library gave.
- For three of those videos, ffmpeg extracted the same SubRip track by
  reading the whole file. All 1,736 lines have the same text and times.
  An earlier comparison of one SubStation and one mp4 track gave the same
  result for all 547 lines.
