# 115, A subgenre of short films

Proposed and built on 2026-12-23. No drill has run on a cluster.

## The problem

An entry of `spec.subgenres`
([plan 114](114-subgenres-of-the-catalog.md)) takes titles by their tags or
by their pictures. A household that wants a strip of short films can only
list TMDb's keyword for them, and many short films don't have it. The
volume already says how long each film runs.

## The rule

An entry can have `maxMinutes`, a whole number from 1 to 240:

    - theme: short-films
      name: Short films
      maxMinutes: 40

- **It takes films only.** A series and an episode are never in a strip for
  their length.
- **The length of a film is the longer of two**: the running time that its
  `.nfo` file states, and the longest of its main videos as the probe
  measured it. A film with one of them uses that one. A film with neither
  is not in the strip.
- **`maxMinutes` itself is in.** The seconds of the last minute don't count.
  A stated running time has no seconds, and the media browser shows none. So
  a film of 40 minutes and 20 seconds that its `.nfo` file states as 40 is
  in a strip of 40 by both lengths.
- **It is one more alternative.** A title that fits the keywords, the
  picture, or the length is in the strip, and the schema takes an entry with
  any one of them.
- **The evidence is the length**, as in `["length", 4, "22 min"]`.
- **The probe writes the themes of a film.** It is the first to know the
  length of a new film, so the film doesn't wait for the next walk. Each
  other fact that writes the themes reads the same two lengths from the
  volume.

The limit of 240 minutes is longer than nearly every film, and it refuses a
length that was written in seconds.

## Why the longer of the two

Each length can be wrong on its own. A video that is cut short, or a bonus
feature in the place of the film, measures a few minutes, and it would put a
feature film among the shorts. A stated running time can be wrong too. The
longer one errs toward leaving a film out, and a strip that lacks one short
film is better than one that shows a broken file as a short.

The catalog's `duration` of a film is the length of its file wherever the
`.nfo` file has one, so it can't answer this. The stated running time goes
to the score beside it, and `duration` doesn't change.

## What was set aside

- **The keyword alone.** It is missing from many short films. An entry can
  still list it beside `maxMinutes`.
- **An exclusion by genre, for TV specials.** A special that is stored in a
  library of movies is a film to the operator, and a short one suits the
  strip. A household that disagrees can keep its specials in a series
  library.

## Proof

The tests cover both lengths, each one alone, neither, a file that is cut
short, a long extra, the last minute that fits and the first that doesn't, a
series, an entry with keywords as well, and what the schema refuses. One
test compares the rows of the walk with the rows of each fact that writes
themes.
