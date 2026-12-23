# 114, Subgenres of the catalog

Proposed and built on 2026-12-23, in the operator. No drill has run on a
cluster.

## The problem

[Plan 110](110-seasons-and-themes.md) gave the home page strips of
subgenres, such as Heists and Neo-noir. The list of twenty is in the
operator's code. A household that wants a strip of time travel films, or
that doesn't want Kaiju, has to wait for a release. The seasons are already
the household's choice, in `spec.seasons` of its `Catalog`.

A person also has no file to start from. The manual shows seasons in
fragments, and it doesn't say how to find the keywords that a library has.

## The contract

The operator has no subgenres of its own. `spec.subgenres` of a `Catalog`
is the whole list, keyed by `theme`:

    spec:
      subgenres:
        - theme: heists
          name: Heists
          keywords: [heist film, heist]
        - theme: time-travel
          name: Time travel
          keywords: [time travel, time machine, time loop]
        - theme: black-and-white
          name: In Black and White
          picture: BlackAndWhite

- **A `Catalog` that names no subgenre has none.** The field has no
  default. Which subgenres suit a library is a matter of taste, and a
  default would be a built-in list under another name. The twenty of plan
  110 and In Black and White move to the example file, with the same names
  and keywords.
- **An entry needs a `theme`, a `name`, and a rule.** The rule is at least
  one keyword, or `picture: BlackAndWhite`, which takes the films whose
  pictures have no color. The schema refuses an entry without a rule, and
  it refuses the `theme` of a season.
- **A keyword is a whole tag**, compared without regard to case. It matches
  a keyword of TMDb's, a class of Wikidata's by the name the operator
  writes, and a tag that a person put in the `.nfo` file.
- **The next walk applies a change.** Each walk scores every title from
  what the volume holds, so a change opens no video and asks no provider.
  The walk removes the rows of a theme that the list no longer has.
- **Every container that scores a title gets the same list** from the
  operator, when the `Job` is created. The pod holds the list once, in an
  annotation, and each container reads it through the downward API, so the
  longest list fits in the `Job`. A container without it would delete
  the rows that another one wrote. A `Job` that was running when the
  list changed ends with the old one, and the next walk corrects the rows.
- **The browser doesn't change.** It reads the name of a strip from the
  rows, so a change of this list replaces no screen pod.

## What was set aside

- **Classes of Wikidata in the list.** The `keywords` fact asks for the
  classes and writes them to each title. A new class would be missing from
  every title that has already been asked about, until the fact asks
  again. Keywords are already on the volume.
- **A built-in list that the `Catalog` adds to.** The household would have
  two places to look for one strip, and a way to turn off what it never
  asked for.
- **A default in the schema, as the seasons have.** A new default would
  change the home page of every household that wrote no list.
- **Patterns in place of whole tags.** TMDb has `alien` beside `alienation`,
  and a pattern that is a little too wide fills a strip with strangers.

## The examples and the manual

`examples/` gets one file for the seasons and one for the subgenres. Each
is a whole `Catalog`, so that a test can hold it to the schema, and the
site serves them. A person copies the one field into the `Catalog` of the
namespace. The file as it is suits only a namespace with no `Catalog`:
applied over one, it removes the settings that it doesn't name, and a
second `Catalog` blocks every `Library` of the namespace. One guide covers
both lists: how to choose, how to find the keywords that a library has, how
to see why a title is in a strip, and what to do when a strip is empty or
holds the wrong titles. The guide is also the skill that a household's
agent reads.

## Proof

The tests cover an added, a renamed, and a removed subgenre, an entry that
the schema refuses, and the environment of each container that scores. A
walk with a changed list adds and removes rows in a test catalog.
