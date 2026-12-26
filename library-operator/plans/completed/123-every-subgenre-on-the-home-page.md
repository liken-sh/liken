# 123, Every subgenre on the home page

Proposed and built on 2026-12-26, in the media browser. No drill has run on
a cluster.

## The problem

The home page shows four subgenres a day, in turns
([plan 117](117-the-subgenres-take-turns.md)). With 34 of them, a person who
wants a heist film tonight can wait nine days for its strip, and nothing else
in the browser opens the wall of a subgenre. A subgenre with fewer than four
titles never has a turn, so no screen shows it at all.

## The row

A row of every subgenre is between the genres and the franchises, and it
works as the genres row does. Each tile has the subgenre's name, the count of
its movies and series, and up to four posters. Enter opens the wall that "See
all" opens from a day's strip.

- **The order is by name**, because the row is a list to look something up
  in. The day's strips stay as they are.
- **One title is enough.** The four that a strip needs keep a row of posters
  from looking empty, and a tile has no such need. A subgenre whose rows came
  in before its titles is left out until one arrives.
- **The posters are those of the newest titles**, the order of the wall
  behind the tile. A genre's tile starts with the titles that lead with the
  genre, and a subgenre has no such rank. A poster is on one tile of the row
  only, as in the genres row. The one exception is new, and both rows have it:
  where earlier tiles took every poster of a tile, it draws its first one
  again. A subgenre of one film is likely to share that film with a larger
  subgenre, and its tile would be blank.
- **A season is not in the row.** It has its own days.
- **An empty row draws nothing**, so a `Catalog` with no `spec.subgenres` has
  the page it had.

The counts come from the read that the day's strips already make, once for
each page. The posters are one more read for each library.

## What was set aside

- **Subgenres among the genres, in one row.** A genre comes from the title's
  own file and a subgenre from the household's list, and 34 more tiles would
  bury the genres.
- **A screen of its own for the list.** The home page has every genre and
  every franchise as a row, and a third list that opened in another way would
  be harder to find.
