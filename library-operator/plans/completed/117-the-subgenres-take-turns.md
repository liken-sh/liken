# 117, The subgenres take turns

Proposed and built on 2026-12-23. No drill has run on a cluster.

## The problem

The home page drew four strips a day, one of each kind: a genre, a person,
a set, and a list. The subgenres of `spec.subgenres`
([plan 114](114-subgenres-of-the-catalog.md)) shared the genre's place, and
the draw weighed them by their titles. With 34 subgenres in one library, a
subgenre of 36 titles came up on one day in 94. Each subgenre that a person
added made the others rarer, so a longer list gave a person less of what
they asked for.

A subgenre's strip was also in the order of the rating, highest first, and
the genre's strip beside it was newest first.

## The rotation

The page has four places for subgenres each day, beside the four that the
day draws. The genre's place has only genres.

The subgenres take turns. A cycle is every subgenre with at least 4 titles,
once, in an order that is shuffled for that cycle. The cycles make one long
line, and each day takes the next four places of it. So 34 subgenres take
nine days.

- **The strips depend on the date and on the set of subgenres, and on nothing
  else.** Every screen works them out alone, in integers, and gets the same
  ones. No screen keeps a record or sends a message.
- **The last day of a cycle is not short.** Where the count does not divide by
  four, that day takes its other places from the start of the next cycle.
- **Two turns of one subgenre are at least eight places apart**, which is two
  days of places, or half the count where that is more. So with 8 or more, none
  shows on two days in a row, at the edge of a cycle too, and one of 34 comes
  back after four days at the earliest. With fewer than 8, two turns are as far
  apart as there are subgenres. With 4 or fewer, every day has all of them.
- **The order of a cycle depends on the cycle before it**, because of that
  distance. So the browser walks the cycles from the first of January 2026 to
  today. That is about 1,500 places for each year.
- **A subgenre that joins or leaves changes all the turns**, because it changes
  the length of every cycle. One that showed yesterday can show again today.

## The order of a strip

A subgenre's strip is newest first, and so is the wall that opens from it. It
breaks ties as a genre does, by library and then by id, and a title with no
release date is last. A genre puts the titles that lead with it before the
others, and a subgenre has no such rank. The wall's sort button has the same
orders as before. A season's strip keeps its daily shuffle.

## The order of the page

No two strips of one kind are one above the other while a strip of another
kind is left to go between them. With every kind present, the page alternates:
a subgenre, one of the four others, a subgenre, and so on. The four others keep
the order that the day drew.

One function over kinds finds the order. It takes the kinds of the strips, and
the kind of the strip above them and of the one below, and it gives an order
with as few touching pairs as possible. Where two of a kind must touch, they do
so at the end. It runs after the strips are read, so a strip that turns out to
be empty, and draws nothing, separates nothing.

The strips for the people who died lately ([plan 116](116-in-memoriam.md)) are
strips of people too, and they are higher on the page. The first is under
Continue watching. Each further one is behind the next strip of another kind:
the season's strips as one group, then Recently released, then Recently added.
With a season, a page with three of them starts like this:

1. In memoriam, which people share
2. Christmas, and Christmas episodes
3. the first person with a strip of their own
4. Recently released
5. the second person with a strip of their own
6. Recently added
7. the strips of the day

Where one of the strips between them is empty, the next one separates them. Any
that are left over go into the group that the function orders. The function
gets the kind of the strip above the group, so the day's own person is not
directly under one of them while another strip can go between.

Focus follows its strip to a new place when the page is read again. When the
strip has gone, or holds nothing now, focus goes to the nearest strip that is
still there, by the order the page had.

The banner still has at most seven titles. The season, the four drawn strips,
and the two strips of new titles come first, and the subgenres take the places
that are left.

## What was set aside

- **A weighted draw with more places.** A random draw leaves long gaps. A
  subgenre can miss its chance for weeks at any weight, and a person who added
  it can't tell whether it works.
- **A daily shuffle of a strip's titles**, with the better ones favored, as a
  season's strip has. It would put other titles in front each time, but it
  differs from the strips of the genres beside it.
- **A cycle that ends with its last day.** The places left on that day would go
  to subgenres that then have two turns in a short time.
- **A record of what each screen showed.** Two screens would differ, or they
  would need a message between them.

## Proof

The tests cover 0 to 35 subgenres over 400 days: each subgenre once in a
cycle, the days of a cycle, none twice in a day or on two days in a row, and
the same strips on every call. They compare a subgenre's wall with the wall of
a genre that has the same titles, in every order. The order of the page is
compared with every possible order of up to five strips. A table covers the
strips for the people who died, with and without each strip between them.
