---
name: browser
description: "Put the media browser on a Player's screen in place of the idle screen, and learn its keys, its screens, and how it starts playback. Use when a Player should show the namespace's catalog and start a Play from a remote, or when a person wants to recommend a film or a series to somebody else in the house."
---

This skill is the guide at https://liken.sh/library/docs/guides/browser/, emitted for agents. Before the first command that reaches a cluster, run `kubectl config current-context` and confirm that it names the cluster the person means. A `liken` command that takes a deployment directory reaches that directory's cluster, whatever the context is.

# Put the media browser on a screen

The media browser is a native Wayland client that draws the namespace's
catalog on a screen, takes a remote's presses, and starts a `Play`.
It takes the place of `media-operator`'s idle screen on a `Player`.
This guide names it on a `Player` and describes what a person sees.

## 1. Hand the idle screen to the operator

A `Player`'s `spec.idle.controller` names the operator that draws its
screen when nothing plays. Set it to this operator's name:

    apiVersion: media.liken.sh/v1alpha1
    kind: Player
    metadata:
      name: living-room
      namespace: media
    spec:
      idle:
        controller: library.liken.sh/media-browser

`media-operator` resolves the name into `status.idle.controller`, and
this operator compares against that resolved value, never the spec.
The `Player` must be in the same namespace as the libraries it shows.
[Hand the idle screen to another controller](https://liken.sh/media/docs/guides/handing-the-idle-screen-to-another-controller/)
in the `media-operator` manual describes the delegation from its side.

## 2. What the operator runs

The operator creates a pod named `<player>-media-browser`, owned by
the `Player`, so deleting the `Player` deletes the pod. It has one
container, `browser`.

When the kubelet ends the pod, for an eviction, a rejection at
admission, or a node shutdown, the pod stays `Failed` or `Succeeded`.
The operator deletes it and creates it again in the same pass. A pod
that ended young waits first, 10 seconds after its creation for the
first try, doubling with each try to a limit of 5 minutes, because the
`Player`'s display claim puts the new pod on the same node, where the
kubelet can reject it again. The annotation `library.liken.sh/tries`
counts the tries. When you edit the `Player` or the namespace's
libraries so that the pod changes, an ended pod is replaced at once.
The operator posts a `LibraryPodRecreated` `Warning` `Event` on the
`Player`, with the kubelet's reason and message, for the first try,
and no further `Event` until a pod ran for longer than 5 minutes
before the kubelet ended it. `kubectl describe player` shows it.

The pod mounts every `Library` of the namespace read-only, whatever
the browser does. It mounts the machine's copies of the
[catalog and the watch history](https://liken.sh/library/docs/guides/catalog/#screens) read-only
too. Its art claim is for every piece of art that the browser scaled, and
for the index of what is said in each video. It uses
the existing `ResourceClaim` that `media-operator` holds for the
`Player`, so no second claim on the display is created.

    kubectl -n media get player living-room
    kubectl -n media get pod living-room-media-browser
    kubectl -n media logs living-room-media-browser -c browser

The browser's first log line reports the home page's open time:

    media-browser: the home page opened in 38.2 ms

After that, the browser prints one line for each press, each play
request, and each change the bus confirms. A line names a title by
its catalog id and never by its name, and it names a typed character
only as "a character":

    media-browser: press enter (KEY_OK): opened the movie page of movie:tmdb:1001 in media/films
    media-browser: play movie:tmdb:1001 in media/films from the start for person-a: sent a request for 1 file on liken/library/players/media/living-room/play
    media-browser: press enter (KEY_OK): asked to play movie:tmdb:1001
    media-browser: the player went from idle to starting

When the browser can't draw for 15 seconds, for example because its GPU
device is lost, it exits with code 8, and the kubelet starts it again.
Otherwise the display would keep the browser's last picture, and no key
would change it. The time under a film doesn't count, so a browser that
loses its device then exits after the film. The browser also waits for a
compositor that is too busy to take a frame. On a machine where `wgpu`
draws with OpenGL, the browser can't tell a hidden window from a driver
that hangs, so it never exits with code 8 for an old picture, and its log
says so once. Exit code 7 says that the compositor gave the browser no
window for 15 seconds. `kubectl describe pod` shows the code under `Last
State`.

A biography on a person's page comes from the library's volume. When the
volume doesn't answer, the page opens without it.

When the default `MediaPreferences` states `spec.timeZone`, the
browser draws its clock in that zone. Otherwise it runs on UTC.

The operator also gives the browser the `Player`'s language
preferences: `audioLanguages`, `subtitleLanguages`, `subtitles`, and
`sdh`, each from the `Player` where the `Player` states it and from the
default `MediaPreferences` where it does not. That is the order in which
`media-operator` resolves them for a `Play`. The browser reads them from
the variable `LIBRARY_MEDIA_PREFERENCES` and marks the tracks a play
takes on a movie's page (section 5). A change to them replaces the pod.

    kubectl -n media get pod living-room-media-browser \
      -o jsonpath='{.spec.containers[?(@.name=="browser")].env[?(@.name=="LIBRARY_MEDIA_PREFERENCES")].value}'

The variable `LIBRARY_SEASONS` holds the seasons of the namespace's
`Catalog`, as a JSON list with the theme, the name, and the first and
last day of each. The home page has strips for a season on its days
(section 5). The variable is absent when the `Catalog` turns the seasons
off, and then no strip of a season appears.

## 3. How presses reach it

The `Player`'s `status.idle.bus` names the bus topics for the
`Player`'s remotes. The browser subscribes to each remote's events
and its retained focus mark, and answers a press only while the mark
names this `Player`. Starting a `Play` moves the mark to the `Play`'s
`Player`. A `Play` ending moves nothing, because the `Player` it names
is still there, showing its idle screen.

When nothing plays and no press arrives for the `Player`'s
`fadeAfterSeconds`, the browser draws a black shade over the catalog.
The press that lifts the shade also acts on the screen under it, so
the first press of down moves focus and the first press of select
opens the card in focus. Back and backspace only lift the shade. The
browser never lowers the shade on back, but the stock idle
screen does, and one rule for every screen keeps a press of back from
undoing the wake there. When three hours have passed with no press
and the cluster holds a `Person`, that first press raises the person
picker instead, because the answer to who is watching has lapsed.
When the panel is off, because
`offAfterSeconds` ran out or the `Player` turned off, the first press
only lights the screen, because nobody could see what it would act
on. A remote that sends no key for the press that wakes it, such as a
T6, lifts the shade and does nothing else on that press, as
[When a remote wakes from sleep](https://liken.sh/bluetooth/docs/guides/pair-a-controller/#when-a-remote-wakes-from-sleep)
in the `bluetooth-operator` manual describes.

Over the bus, every key a remote sends reaches the browser under the
kernel's name, except the cycle key and the power keys.
`media-operator` reads the volume and mute keys from the same topic and
changes the level, and the browser binds nothing to them. The browser
draws the level as a fading row. The level arrives on the `Player`'s volume topic. When
its payload carries `"indicator": "receiver"`, the receiver draws the
level on the TV, so the browser draws no row. A payload with no
`indicator` field means the browser draws the row. So a remote with a keyboard
types into search, and its home and search buttons work once a
`Keymap` names them. The same keys reach the browser from a keyboard
attached to the screen's machine.

## 4. The keys

| Key | Effect |
|---|---|
| arrows | move focus |
| enter | open the card, open an episode's row, or press a button or a mark of a title's page |
| back | close an episode's row, or pop to the screen before this one. On a row the page opened on, pop to the screen before this one |
| home | pop to the home page |
| search | open the search wall with the on-screen keyboard |
| a letter or a digit | open the search wall with that character typed. The search finds titles, people, and [lines of dialogue](#searching-for-a-line) |

A green outline marks focus, light green on dark and dark green on a
pale page. On every screen, the strip, and the
person picker, the outline travels to the next card, button, or mark
on each press, and the row scrolls under it on the same press. While
focus rests, the outline brightens slowly every few seconds, so you
can find it from the couch. When a press opens a page or goes back,
the outline starts on the new page's focus with no travel. While the
loading screen covers a title's page, the outline is hidden.

Up from the top of any wall puts focus on the strip, the row across
the top that holds the clock and the search glass. The strip is at the
top right on every screen, where the idle screen has its clock. The page of a
movie or a series takes its color from its own backdrop, so one page is
white and the next one is dark, and the text is dark or light to match.
On a pale page the small text is also heavier, so you can read it from
across the room. The clock and the glass are over the backdrop there,
so they are dark or light to match the picture behind them. The
backdrop of a movie's page scrolls away with the page, so the rows of
posters and headshots are on the plain color. Right from the last
column of a long wall puts focus on the rail. The rail is the bars at
the right edge, and they jump through the wall by year, decade,
letter, rating, or season.
Enter on the rail's sort button cycles
[the wall's order](#the-order-of-a-wall).

### When the catalog is still arriving

A new screen, or one that was off for a long time, fills its copy of the
catalog from the cluster, and a large catalog can take many minutes. The
pages draw what has arrived so far, so a title can be missing from a wall,
or have no cast yet. While that lasts, the strip shows the liken mark
inside a ring, to the left of the people in the room. The ring fills
clockwise from the top as the catalog arrives.

The mark appears when the screen has less than 97 percent of the catalog's
rows. It stays until the screen has 99.9 percent. Then the ring closes and
the mark fades out. It also fades out when the screen has 97 percent or more
and no more rows arrive for 90 seconds. Focus never lands on it, and there is
nothing to press.

A ring that stays and stops moving means that the screen's copy stopped
filling before it had 97 percent. Look at the `DatabaseCopy` of the
screen's machine, as
[Troubleshoot](https://liken.sh/library/docs/guides/troubleshoot/#a-screen-lacks-a-part-of-the-library)
shows. A screen shows no mark until it has heard from the reporter over the
bus.

## 5. The screens

The home page is the bottom of the stack. It draws a banner, a
continue-watching row, what [somebody recommended](#recommending-a-title)
to the people at the screen, the strips of the season, what was recently
released and recently added, up to eight strips chosen for the day, the
libraries row, every genre, every subgenre, and every franchise.
The banner shows one title at a time. Left and right change it, and the
banner loops: right on the last title shows the first, and left on the
first shows the last. Every other row stops at its ends.
Selecting a library, a genre, or a subgenre opens a wall of posters under a
heading with its count. A wall longer than eight rows draws the rail.

### The size of the screen

Every page is laid out for a picture 1080 lines tall. On a TV with fewer
lines, such as 1366 by 768 or 1280 by 720, the browser draws the same
page smaller, so it holds the same rows, and the margins shrink with it.
The idle screen and the player's display do the same, so the clock stays
in its place when a film starts or ends. A 4K TV has [an output scale of
2](https://liken.sh/display/docs/guides/claim/), so a page looks the same
there as on a 1080-line TV, with more detail. A screen between the two,
such as 2560 by 1440, shows more rows of the page.

### Titles in other languages

A title, a tagline, a plot, a name, or an episode draws in the script that
its `.nfo` file has, and one line can mix scripts. The browser's image has
the fonts for them, so there is nothing to install or configure. A character
that has one form in Japan and another in China or Korea draws in the
Japanese form.

A plot in Arabic, Burmese, Thai, or Tibetan shows fewer lines than one in
English, because the letters of these scripts are taller and the lines are
further apart.

### The two lines under a poster

The line under a title holds its facts, such as `1987 · 1h 37m · PG-13`. A
poster in a row of the home page is narrower than one on a wall, so its
line can be too short for every fact. The last facts that do not fit are
then left out whole. The title's page has them all.

### The order of a wall

The rail of a library's wall, a genre's, a subgenre's, a season's, and a
studio's starts with the sort button, which names the wall's order. Each
Enter on it takes the next one:

| Button | Order | The rail's bars |
|---|---|---|
| `Genre` | the titles with this genre first in their list, then the others, each newest first. Only a genre's wall has it | the two groups |
| `Season` | the titles that belong to the season most first. Only a season's wall has it | one bar |
| `Newest` | the latest release first | years or decades |
| `Oldest` | the earliest release first | years or decades |
| `Highest` | the highest rating first | rating bands |
| `Lowest` | the lowest rating first | rating bands |
| `Title` | by title, without a leading "The", "A", or "An" | letters |

After `Title`, the button starts again from the top. A library's wall
opens in `Title`, a genre's in `Genre`, a season's in `Season`,
and a subgenre's and a studio's in `Newest`.

The rating is the IMDb rating. A title that IMDb has not rated uses its
TMDb rating, which is also out of 10. A title with neither comes last in
both rating orders, and titles with the same rating are in title order.
In these two orders the line under each poster starts with the rating,
as in `7.4 · 1987 · 1h 37m · PG-13`.

A rating band is named by its lowest rating, so the bar `7` jumps to the
titles rated from 7.0 to 7.9. Where many titles share one point and the
rail has room, the point has two bars: `7.5`, for 7.5 to 7.9, and `7`,
for 7.0 to 7.4. A band with less than one row of titles joins the bar
beside it. The bar `None` jumps to the titles with no rating.

The scan writes each title's rating to the catalog. The
[enrichment guide](https://liken.sh/library/docs/guides/enrichment/) describes the providers
that find ratings for the titles that lack one.

### The rows of the home page

In December the home page has a strip of Christmas films and series
under the rows for the people at the screen, and a strip of Christmas
episodes under that. The `Catalog` sets which seasons there are and the days of each,
and the scan decides which titles belong to them
([seasons](https://liken.sh/library/docs/guides/seasons-and-subgenres/#seasons)). A strip needs
at least 4 titles. If two seasons include today, the shorter one has the
strips. The other one has them only if the shorter one has too few titles
for either strip. The banner shows a title from the season first. It has
at most seven titles, and the subgenres of the day give it one each only
while it has room.

In the week after an actor or a director dies, a strip of their work is
between the continue-watching row and the season's strips, as
[People who died lately](#people-who-died-lately) describes.

The order of a season's strip changes every day. The titles that belong
to the season most are the most likely to be near the front. "See all"
at the end of the strip opens every title of the season, the ones that
belong to it most first. The wall of a season's episodes shows the still
of each episode, four in a row, and it has no rail and no sort button.
Enter on an episode opens its series at that episode, and going back
returns to the episode's place on the wall.

The day starts at midnight in the `spec.timeZone` of the default
`MediaPreferences`. Without one the browser uses UTC, so a season can
start and end some hours early or late.

The strips chosen for the day depend on the date, so they stay the same
all day, and a new film in the library rarely changes them. At midnight
the browser chooses again, even on a page that is open. The focus stays
on the title it was on. If that title's strip has gone, the focus moves
to the nearest strip that is still there. The browser picks up to four
subgenres and up to four other strips: a genre, a person, a set, and one
of the lists of films in the table below. A genre, a subgenre, or a set
needs at least 4 titles to be chosen.

The subgenres, such as Heists or Neo-noir, are a list in the `Catalog`. A
`Catalog` that names none has no strip of one, and
[Seasons and subgenres](https://liken.sh/library/docs/guides/seasons-and-subgenres/#subgenres)
has a list to start from. The subgenres take turns, four each day, and
[each has its turn before one comes back](https://liken.sh/library/docs/guides/seasons-and-subgenres/#when-a-subgenre-has-its-turn).
A subgenre's strip lists its titles newest first, and "See all" opens the
wall in the same order.

The subgenres row, between the genres and the franchises, has all of them
every day, in name order. Each tile shows up to four posters, from the
subgenre's newest titles, and how many movies and series it has. A poster
that is on one tile is left out of the later ones, unless a tile would have
none. A subgenre needs only
one title to be in this row. A `Catalog` with no subgenres has no such row.

The strips of the day alternate: a subgenre, one of the others, a
subgenre, and so on. Two strips of one kind, such as two subgenres, are
next to each other only where no strip of another kind is left to go
between them. The strips for
[people who died lately](#people-who-died-lately) count as strips of a person.

| Strip | The films in it | The line under each |
|---|---|---|
| Anniversaries | Films whose release turns 10, 20, 25, 30, and so on within 10 days of today, the nearest day first | The years, then the release date, as in `30 years` over `December 28, 1996` |
| Better than the critics said | Films that scored at least 65 out of 100 on IMDb and at least 25 points more there than with the critics, the widest gap first | Both scores, as in `IMDb 7.6 · Critics 30` |
| The critics liked these more | Films that scored at least 75 out of 100 with the critics and at least 20 points more there than on IMDb, the widest gap first | Both scores |

An anniversary is every tenth year, the 25th, and the 75th, and it needs
a full release date in the `.nfo` file. The critics' score that decides
the last two lists is the mean of Metacritic and the Tomatometer, so a
film needs those two ratings and IMDb's in its `.nfo` file. The card
shows Metacritic's score as the critics'. A list needs at least 4 films
to be chosen, and a day has only one of the lists.

On the birthday of someone who directed at least 8 titles in a library,
or is among the first six actors billed in them, the person of the day
is that person. The heading gives the age, as in `64 today`, or `born 96
years ago today` for a person who has died. The birth date comes from
the person's record, and a person with no full birth date has no
birthday here. In a year with no February 29, a birthday or an
anniversary on that day is on March 1.

The continue-watching row belongs to the people at the screen. The
browser asks who is watching, and every play it requests records those
people. The row then reads the plays that named exactly them. A person
alone sees what they watched alone, and a family sees what the family
watched together. A night with one more person in the room still counts,
as long as that play continued from where the group had stopped. For
each series, set, and franchise those plays touch, the row offers the
next thing in its order, or the thing to resume. The card's second line
says why it is there: "Resume", "Next in" the series, the set, or the
franchise. A card that is next in a series or a set opens that title's
page. A card that is next in a franchise alone opens the franchise page
on that member.

The row puts the card of the newest play first. When you finish every
episode of a series that the library holds, and a later episode arrives
after that, the series' card sorts by the time the episode's file arrived,
so it moves to the front of the row. Its second line then reads "New"
and the series, as in "New · Harbor Lights · S02". A series that you
stopped inside an episode, or that has an episode the library held before
your last play and you have not watched, keeps the time of your last
play.

When you choose people while focus is at the top of the home page, on
the banner or the first row, focus moves to their continue-watching
row when it comes in. If they have no such row, focus on the first row
moves to the strip of what was recommended to them, and focus on the
banner stays there. Further down the page, focus stays where it is.

A home card that names one episode opens the series' page with that
episode's row already open, and focus on its first button, Resume or
Play. The continue-watching row, the recently added row, and the banner
all open an episode this way, so the play is one press from the card.
Behind the row, the wall stands at that episode's season, with the
episode's still selected and scrolled into view, as if the person had
moved to the still and pressed select. Down from the row lands on that
still. Back from that row returns to the home page in one press, because
the wall under it was never on the screen. Once focus leaves the row for
the wall, back closes a row as it does on any series page. A card that
names a series and no episode opens the page on its wall.

A play that stands at position 0 is not started. The row draws no card
for it, and its series, set, or franchise offers nothing after it, so
the whole container leaves the row. A cleared title writes that play,
and so does a title marked unplayed in Jellyfin. A play that starts
over and stops before its first position report reads the same way.

The answer to who is watching lasts until three hours pass with no
press. The browser keeps it on the bus, retained, so a screen pod that
restarts inside those hours draws the same room and asks nobody.
[The library bus](https://liken.sh/library/docs/reference/bus/#who-is-watching) gives the
message.

Every poster of a film or a series shows who at the screen has seen it,
so you can pick a title that nobody has to watch again, or one that
everyone has started. This covers the walls, search, the rows of the
home page, the strips of a title's page, a person's page, and the
franchise page. The bar at the poster's foot shows how far everyone at the
screen got. Each person's share of a film is their furthest play of it,
alone or with anyone, and a play past the finished point counts as the
whole film. A clear takes back that person's earlier plays, so only the
plays after it count. The bar shows the least of those shares, so a
title that one person has not started draws no bar. When two or more
people are at the screen, a face for each of them who has a play of the
title draws along the foot of the poster. A person with no picture
draws as the first letter of their name.

A series is shared out by episode. Each person's share of an episode is
their furthest play of it after their latest clear of it, so a rewatch
never takes back an episode they finished. Their share of the series is
the sum of those shares over the episodes the library holds, divided by
the count of those episodes. Specials, season 0, and plays of an episode
the library no longer holds do not count. A series whose only episodes
are specials draws no bar. The card of the continue-watching row, and an
episode's still, keep the bar of the one play they name. The series
page's stills show the latest play in the room of each episode, which
is where the room resumes it, so a still can differ from the poster.

A movie's page shows its art, its facts, its people, and the set or
franchise it is part of. The backdrop is at the right and fades into the
color of the page, and the title, the facts, and the plot are on that
color. The title is the film's logo. It is plain text when the film has no
logo, and when the logo's own colors would disappear on the page. While a
poster or a headshot loads, a plain plate with the name on it holds its
place.

Under the plot, the playback row holds Play,
or Resume and Start over for a film the people at the screen are in the
middle of, and Trailer where the film has a trailer file. A page opened
from [a line of dialogue](#searching-for-a-line) has a button that plays
from that line, in place of Trailer. Each of these buttons
starts a play. Mark watched, one of the marks of
[section 6](#6-marking-a-title-watched-or-clearing-it), is at the end of
the same row.

Under the playback row, a bar as wide as the text column shows how far
the people at the screen reached. The line under the bar starts with the
time a play from the first button would end at the clock's reading, as in
`ends 10:42 pm`: the end of the rest of the film for Resume, and of the
whole film for Play. The status line follows it, and says where they
stand:

| Where they stand | Status line |
|---|---|
| Not started | `Not started · 1h 39m` |
| In the middle of the film | `0:13:07 watched · 1h 26m remaining` |
| Finished on a screen | A check, then `Watched · March 2026` |
| Marked watched by hand | A check, then `Marked watched` |
| Finished only in Jellyfin | A check, then `Watched` |

The other marks, Clear progress and
[Recommend](#recommending-a-title), follow the status. When the line has
no room for them, they are on a line of their own under it.

The month is the month of the last play on a screen of the cluster
that finished the film, because that play's position moved as the film
played. A mark you set with Mark watched says nothing about when you
saw the film, so it gives no month. A play that Jellyfin reports does
not say whether someone watched the film or marked it played there, so
it gives no month either.

When two or more people are at the screen and one of them has started the
film, the status says where all of them stand together, as in
`Not started together · 1h 30m`, and a face for each person follows it
with where that person stands: `watched`, the share they reached, as in
`68%`, or `not started`. The shares are the ones the faces on the film's poster come
from, so the page explains a poster that shows two faces on a film the
status calls not started. When nobody has started it, the status is the
one for a single person, `Not started · 1h 39m`, with no faces.

The status, the bar, and the marks read the newest play that named
every person at the screen. A play that also named someone else
counts, because everyone at the screen saw it. A play without one of
them does not count. So two people who each finished the film on a
different night read `Not started together`, with `watched` beside
both faces. When you finish a film together and later start it again
together, the status gives where the second play stopped. The playback
row resumes by the rule of the continue-watching row, which starts at a
play that named exactly the people at the screen. So a film that two
people stopped part way through with a guest reads as part watched
together, and the row still offers Play from the beginning. With one
person at the screen, the status reads by the rule of the
continue-watching row too.

The position has hours in a title an hour or longer, as in `0:13:07`,
and minutes and seconds in a shorter one, as in `21:40`. Left and right
move along the playback row, and right from its last button reaches Mark
watched. Down from the row puts focus on the first mark under the bar. When
there is none, and from the marks too, down moves on to the rows under
them, and up comes back the same way. While a
mark has focus, the bar is twice as tall and the status is brighter.

The rows of a movie's page are in one order on every page: the cast, the
crew, the movie's set, its franchises, More like this, and More from a
studio. A page leaves out a row it has nothing for. Almost every movie
has a cast, so the first row under the title is nearly always a full one.

A film that is in no set and no franchise draws a More like this strip
under its people: up to 12 films of the same library that share a
director or a lead actor with it. A shared director scores 3, each actor
billed in the first four of both films scores 2, and the same leading
genre adds 1, so a film never joins the strip for its genre alone. The
films nobody at the screen has finished come first, then the higher
score, then the higher IMDb rating. The line under each poster names the
people the two films share, directors first, and leaves out the names
that do not fit. A film with no poster draws its title in the poster's
place. Enter on a film opens its page, and back returns here. A film that shares nobody with another draws no
strip.

A studio that made more of the catalog draws a strip under that, such
as `More from Gullwing Pictures`: the other movies and series of the
catalog whose `.nfo` file names that studio, in every library, newest
release first. The strip leaves out the film itself and the films its
set strip and its franchise strips already show. A studio draws the
strip only when at least 4 such titles remain, the floor the home page
sets for the strips it draws each day, and the strip shows the newest
24, as a strip of the home page does. A See all slot ends it and opens the studio's wall.
When several studios of the film qualify, the first one the `.nfo` file
names draws the strip, so the page is the same every time it opens.
Enter on a title opens its page, and back returns here.

The end of a movie's page names the other studios after `Produced by`.
The studio of the More from strip is not on that line, and a film whose
only studio draws the strip has no line. Down from the last row of
the page puts focus on the first
studio, left and right move between the studios, and Enter opens the
studio's wall: every movie and series of the catalog whose `.nfo` file
names that studio, in every library, newest first, under a heading such
as `Gullwing Pictures · 7 movies, 2 series`. The rail's sort button
cycles [the wall's order](#the-order-of-a-wall). A studio is
matched by its exact name, so `Fox Searchlight Pictures` and
`Searchlight Pictures` are two walls and two strips. A series' page
draws the More from strip for its studios and networks by the same
rule, under its people, and names the others at its end the same way,
each of which opens a wall.

Under the studios, the Files
section shows each video file of the film, so you can see which copy a
play takes and what it plays with. A film with two copies, such as a
4K remux and a 1080p encode, shows them side by side. Each file shows a
short name, its quality tag from the file name, such as `Bluray-1080p`,
or its resolution, such as `4K`, its container, and its size, as in
`MKV · 14.3 GB`. Under the name are the frame, the codec, the dynamic
range, and the frame rate, then a row for each sound track and each subtitle track. A subtitle row counts the
track's lines and names its role: `SDH`, `forced`, or `commentary`. The
subtitle files beside the video that mpv loads are rows too, and a track
with no lines is left out.

A dot marks the file a play takes, and in it the sound track and the
subtitle track the play takes. The file is the first video file of the
film by path, the same one the play request names. The sound track is
the first in the order of the `Player`'s `audioLanguages`, by the
default flag among tracks of one language. The subtitle track is the
one `media-operator` chooses by role, under `subtitles: on` or `auto`,
as
[How the subtitle track is chosen](https://liken.sh/media/docs/reference/mediapreferences/#how-the-subtitle-track-is-chosen)
describes.
Among tracks of the same role, the rule takes a text track before an
image track, such as the PGS track of a Blu-ray, so a film with both
marks the text track.
With `subtitles: off`, or with no mode stated, no subtitle row has a dot.
A `Play` that states its own preferences can take other tracks than the
page marks, because the page reads the `Player`'s preferences before any
`Play` exists.

A series' page opens with a header whose facts line reads the year,
the season count, the content rating, the creators, and the genres, as
in `2004 · 3 seasons · TV-14 · Created by Dale Morrow · Drama`. The
line is cut at the edge of the header's text column, and the genres
are last, so a long line loses a genre before a creator's name. The
creators are the `<creator>` elements of `tvshow.nfo`, which the
`overview` fact writes, as
[The write rule](https://liken.sh/library/docs/guides/enrichment/#the-write-rule) describes.

The content rating comes from the `<mpaa>` or `<certification>`
element of the `.nfo` file, and the program that wrote the file chose
its spelling. Every card and page draws a US rating in one form, the
one the MPA and the TV Parental Guidelines print, so `TV14`,
`US:TV-14`, and `Rated PG-13` draw as `TV-14` and `PG-13`. A bare `14`
on a series draws as `TV-14`. `NR`, `Not Rated`, `Unrated`, and `N/A`
state that the title has no rating, and the facts line leaves the
rating out. Any other value, such as another country's `16+` or
`MA15+`, draws as the file holds it. The browser does not change the
file.

Under the header, the page shows its seasons as a wall of episode stills. A series
whose folder holds no file with an episode number in its name, as
[Scanning](https://liken.sh/library/docs/guides/scanning/) describes, shows a line that says so
in place of the wall. While focus is on the wall, the header stays at
the top of the screen and the wall scrolls under it, because the header
is about the episode in focus: its name, air date, and plot, and
the episode's own row under the plot. Down from the last
season to the rows under it, such as the cast or the studios, scrolls
the header and the backdrop away, and up to the wall brings them back.

The row holds Play, or Resume and Start over, with the bar and the status
line of a movie's page. Enter on a still puts focus on the row's first
button, and so does up from the first row of stills. Right along the row
reaches Mark watched, Pick up here, Clear progress, Trailer, and
[Recommend](#recommending-a-title). The page shows the marks after Mark
watched only while the row has focus, so the header is quiet while you look
through the stills. Down or back returns to the still. The time a play
would end is left out when the text column has no room for it.

Some files hold more than one episode, such as `Show - S01E01-E02.mkv`.
The episodes split such a file evenly, as
[Scanning](https://liken.sh/library/docs/guides/scanning/) describes, so each episode has its
own bar, status line, and Resume. Play and Start over on a later
episode start the file at that episode's share of it, which is the
midpoint for the second episode of a double, and Resume starts at that
share plus where the people at the screen stopped in the episode. One
play runs from the chosen episode to the end of the file. As it passes
the end of an episode, the browser shows that episode as finished and
the next episode of the file as in progress. The display's header names
the chosen episode for the whole play.

Pick up here follows Mark watched on an episode's row. It marks
every earlier episode of the series watched and clears every later
episode, for the people at the screen, and plays the episode from the
beginning, as Play does, with the same next episode after it. The
earlier episodes are every episode before this one in season and
episode order, across seasons, and the later episodes are every episode
after it. The press marks the earlier ones the people at the screen
have not finished, a partly watched one included. It clears the later
ones they started or finished, as Clear progress on each row would, and
leaves the later ones they never started. It leaves the specials of
season 0 alone. The row shows the button only where the press changes
at least one episode: an earlier one is still to mark, or a later one
holds progress. So a special does not show it, and neither does an
episode with every earlier episode finished and no later one started.
Its glyph is a bar with a triangle that points away from it.

A person's page shows when the person worked, what they did, and what
the people at the screen have seen of it. Under the name, a line gives
the dates of the life, the credits and the years they span, and how
many of them everyone at the screen has seen, as in
`born 1970 · 31 credits from 1985 to now · you've seen 9`. A credit
with no release date is counted after the others, as in
`, and 3 undated`. The biography follows, cut to 3 lines.

Under the head is the career axis, a timeline of every credit with a
release date. Each credit is a dot at its release year, and the credits
of one year stack. An open ring is a credit nobody at the screen has
seen, a ring with its left half filled is one that some of them have
seen, and a full dot is one that everyone at the screen has seen. A
person has seen a film when they finished it, and a series when they
finished every episode the library holds, specials aside. A rewatch of
an episode does not take a finished series back. When any one year has more
than 5 credits, the axis draws one bar per year instead: the bright
part at the bottom is what everyone has seen, and the lighter part over
it what only some have seen. The axis starts at the birth when the
first credit came within 25 years of it, and is labeled "born" there.
Otherwise the line fades in over the 3 years before the first credit.
It ends now when the person has a credit in the last 2 years. A death
inside the span is a tick labeled with the year and the age, and the
line is dimmer after it. A series still running is a bar from its
first year to now. The brighter part of the line spans the years of
the posters the row shows.

Under the axis is one row of posters, oldest at the left and the
credits with no release date at the right end. The posters take the
height that the head and the axis leave, and the row holds as many as
fit across: six on a 16:9 screen, and more on a wider screen, such as
eight on a 2560 by 1080 screen. Under each poster, the
first line is the character the person played, or the job, such as
`Director`, and the second is the year and the age, as in
`1986 · age 15`. A work released after the death reads
`1996 · 380 years after death`. With no birth date, or with a birth
date that comes after one of the credits, no card shows an age.

The page opens on the work whose page you came from, or on the newest
credit. Left and right move one poster. The dot of the poster in focus
draws in green and keeps its shape, and in the bar mode a short green
stroke under the bar marks its year. Up moves focus to the axis, on
that poster's year. The focus there is a short green underline under
the line, centred on the year, and outside the bar mode the year's
dots draw bright. A
label over the year gives its count, as in
`2009 · 11 credits · 3 seen`. Left and right on the axis move to the
previous or next year with credits, and the row shows that year's
credits from its left edge. Down or enter returns to the posters: to the
poster you left when you made no move on the axis, and to the year's
first credit when you did. Up from the axis moves to the browser's
strip. A person with fewer than 5 credits with a date, or with credits
over less than 5 years, has no axis, and up from the row moves to the
strip.

A franchise's page draws its story order as one lane, with a line per
universe beside it. Over the first row of each era it draws a heading,
with the era's length beside its name. An era inside a wider one reads
as a smaller line under it. While the wall scrolls inside an era, one
line held over the cards names the eras around it, outer to inner. Left
and right jump an era at a time. The wall moves only when the row in
focus would leave the screen.

The bar under a film of the order is the film's poster bar. The bar
under a series member covers the episodes that member names, specials
included, because an order can name a special as a member of its own.
It is the least share of that run across the people at the screen,
each from their furthest plays of each episode, and a face draws for
each of them with a play of an episode in that run.

Search is a wall like any other. Every typed character rereads it.
The heading over the wall reads the text and the count of hits, such
as `live · 365`. It reads `Search` while the field is empty and `No
titles match` when the text matches nothing. The count includes the lines
of [dialogue](#searching-for-a-line) on the wall.
The index is built in memory from titles, alternate titles, folder
names and provider ids, people's names, episode titles, and
descriptions, in that rank. The alternate titles are the ones the
[`alternate-titles` fact](https://liken.sh/library/docs/guides/enrichment/#alternate-titles-from-the-datasets)
finds, such as the title a film was released under in the UK. A hit
whose own title does not match the text, and that one of its alternate
titles does, shows that alternate title as the second line of its card
in place of its year, runtime, and rating. A search for `die hard 4`
finds "Live Free or Die Hard" and shows `Die Hard 4.0` under it.

A search of several words finds a series only where one of its texts holds
them all: the title and the description of one episode, or the series'
own description. The names of the series count with either, so you can
type the name of a show and then a word of the episode. When an episode
is the reason a series is there, the second line of its card names the
episode, such as `S02 · E04 · The Harvest`.

The title you typed comes first, then the titles that start with it, and
then the rest. You can leave out a leading `the`, `a`, or `an`, or type
one that the title doesn't have: `lantern road` puts "The Lantern Road"
ahead of "The Lantern Road Part II", and `the undertow` finds
"Undertow". Where one title has the article you typed and another
doesn't, the one that has it comes first.

A film is also found under a title typed without its apostrophes, so
`charlottes web` finds "Charlotte's Web". Between two titles that match
as well, the one spelled the way you typed it comes first.

### Searching for a line

Search also reads what is said in each video. Type a line you remember,
and the wall shows the films and episodes that say it under the heading
`Dialogue`. Each card is a frame of the video from that moment, with the
line under it, and then the title and the time of the line. A video with
no preview images shows its still or its poster in place of the frame.

The text comes from the subtitles of each video, in the files that the
catalog's `dialogue` table names. A video whose subtitles are pictures,
or that has none, is not found by a line.

You don't need the exact words:

- Capitals, punctuation, and apostrophes make no difference, and `gonna`
  is the same as `going to`.
- When no video says the words as you typed them, the search looks for
  the same words close together. For five words or more that few videos
  say, the wall shows both.
- When no video says all of the words, the search looks for lines with
  one word wrong. From six words on, two wrong words that stand together
  are forgiven too. Two wrong words in different places are not.
- The last word can be unfinished.
- Chinese, Japanese, Thai, Lao, Burmese, and Khmer put no space between
  words, so the search takes each letter of them as a word. You can start
  from the middle of a line, and two letters are enough where no title
  holds them.

A search of one or two words finds titles alone, unless no title holds
them. From three words on, it reads the dialogue too. The titles land
with each key, and the lines land after them, a moment after you stop
typing. A line that lands late never moves the card you are on.

A video with subtitles in several languages is found by a line in any of
them, and shows once, with the line that fits your words best. When two
of its languages fit as well, the card shows the one that comes first in
the `Player`'s `subtitleLanguages`, then in its `audioLanguages`, and
then the language of the video's first audio track.

The wall shows at most 12 lines, and at most two from one series. Films
come first, and the highest rated of them first. The lines stand after
the titles whose name matches, and before the ones where only an
episode's title or a description does. Words that many videos say, such
as `i'll be back`, and lines found with a word wrong stand after every
title.

Enter on a line opens the page of its film, or of its series with the
episode's row open, and puts focus on a button such as `Play from
57:17`. That play starts five seconds before the line. It does not count
as progress: it leaves the place you had in the film where it was, marks
nothing watched, and adds no card to the continue-watching row. So a
film you leave in the middle of such a play has no Resume from there. To
watch the whole film and keep your place, press Play or Resume beside
it. On that page the button takes the place of Trailer and of Pick up
here. Back returns to the search.

Each screen builds an index of the dialogue for itself, in the file
`index/dialogue.db` on its art claim. It takes about 21 KB for each
subtitle file, so about 170 MB for 8,000 of them. A library that
holds subtitles in several languages takes that much for each language.
The browser builds the index in the background, the highest rated films
first, and a search finds each video as soon as it is in the index. A new subtitle file is found within
a minute of its row in the catalog. A file that the browser can't read is
tried again, first after a minute and then less often, up to once an
hour. You can delete the index at any time, and the browser builds it
again when it next starts.

The browser reads each library apart from the others. When the volume of
one does not answer for a minute, the rest are still indexed, the
browser's log names the library, and the metric
[`library_browser_dialogue_library_hung`](https://liken.sh/library/docs/reference/metrics/)
reads 1 for it. The browser goes on with that library when the volume
answers again.

A video that leaves the catalog leaves the index, and the file gets
smaller. When the catalog names less than half of the videos in the
index, the browser keeps them all until the catalog names every one again,
or for 30 minutes, because a new copy of the catalog starts empty and
fills. A library with no subtitles has no index
file.

The index shares its volume with the scaled art, and gives way to it:

| Free space on the volume | What the index does |
|---|---|
| 192 MiB or more | It grows. |
| less than 192 MiB | It stops growing. A search still finds the videos that are in it, and videos that leave the catalog still leave it. |
| less than 48 MiB | The browser deletes it, and a search finds titles only. |

It starts to grow again within a minute after 198 MiB are free. The
browser's log says when one of these changes, and the metric
[`library_browser_dialogue_volume_short`](https://liken.sh/library/docs/reference/metrics/)
reads 1 below 192 MiB. The highest rated films are indexed first, so an
index that stopped holds those. To index the rest,
[give the art claim more space](https://liken.sh/library/docs/guides/catalog/#screens).

### The on-screen keyboard

The on-screen keyboard is a grid over the wall. The arrows move across
it and enter types the focused cell. Down off the bottom row closes
the grid and puts focus on the first hit, which is how a remote with
no keyboard accepts the text. Back over the grid closes it and keeps
the text. Back over the wall with the grid closed clears the text, and
back over an empty search leaves the wall. Back on the field in the
strip does the same as back on the hits. Up from the first row of
hits puts focus on the field, and enter there opens the grid again.
While the grid is closed and the wall holds no hit, because the field
is empty or the text matches nothing, focus stays on the field.

### People who died lately

For 7 days after an actor or a director dies, the home page shows their work
near the top. If the death was found late, but within 30 days, the 7 days start
on the day it was found. After the last day the strip goes at midnight.

- **In memoriam** has up to 3 titles of each person, the most recent death
  first. The name and the years are under each poster, as in `Ada Example`
  over `1930–2026`. They are the newest titles that the person directed or
  was among the first six actors billed in, or smaller parts if there are none.
- **A person with at least 4 such titles** has a strip of their own instead,
  such as `Ada Example · in memoriam · 1930–2026`. It ends in the slot that
  opens their page. A day has at most two of these, for the most recent
  deaths, and anyone else is in the shared strip.

The first of these strips is under the continue-watching row and
[Recommended to you](#recommending-a-title). The others are
further down, each behind the next strip that is not about a person: the
season's strips, which stay together, then Recently released, then Recently
added. So two people are next to each other only where no other strip is left to
go between them.

A new death appears at the next change to a title in the catalog, or at
midnight. The strips need a `wikidata` provider and a `tmdb` provider in the
`Library`'s sources, and
[People who died lately](https://liken.sh/library/docs/guides/enrichment/#people-who-died-lately)
says how to turn that on and why someone can be missing.

### Recommending a title

The page of a film and the page of a series have a mark, Recommend, that
recommends the title to other people. It works for a title that nobody
has watched too. A film's page has it after the marks of
[section 6](#6-marking-a-title-watched-or-clearing-it). On a series' page
it is the last mark of the episode's row: up from the first row of stills
reaches the row, and right goes along it to the mark. The mark recommends
the whole series, whichever episode is in focus.

The page has the mark only when somebody is watching and at least one
`Person` of the cluster isn't at the screen.

Enter on the mark asks "Who would like" the title, and shows everyone who
isn't at the screen. The line under the question says who recommends it:
everybody at the screen. Under a name is how far that person got in the
title, `watched` or a share such as `68%`, and nothing for a person who
hasn't started it. You can choose somebody who has already seen it.

| Key | Effect |
|---|---|
| left, right, up, down | move between the people. Down from the last row reaches the link at the foot |
| enter on a person | choose them, or take them out again |
| enter on Recommend | send it to the people with a ring around their picture. The link says `Nobody` while nobody is chosen |
| back | leave without a change |

The mark then says `Recommended to` and shows the faces of those people.
Enter on it opens the same question with them chosen. If you take
somebody out and press enter on the link, they lose the recommendation.
That changes only what the people at the screen recommended, so a
recommendation from anybody else stays.

When a film ends and the people at the screen have finished it, the focus
on its page is on the mark. When they stopped before the end, or when the
page has no mark, the focus is on Play or Resume.

**Recommended to you** is a strip on the home page, under the
continue-watching row. The latest recommendation is first:

- One person sees each title that somebody recommended to them.
- Two or more people see only the titles that were recommended to every
  one of them. If one of them recommended a title to the others, it
  counts for that person too.
- A film leaves the strip when everyone at the screen has finished it. A
  series leaves when everyone has finished one of its episodes, because
  the continue-watching row has it from then on. If you clear the
  progress, the title comes back.

Under each poster are the word "by" and the faces of the people who
recommended it. Five faces fit. For more people, the card shows four and a
count, such as `+3`. A face on the poster itself means something else, as
on every poster: that person is at the screen and has a play of the title.
The strip shows the latest 24 titles, and then See all opens a wall of
every one. With nobody watching there is no strip.

The page of a title says who recommended it to somebody at the screen,
under the ratings, as in `Recommended by Ada and Bo`. The first person to
recommend it is first. The line stays after you watch the title. If there
are too many people for the line, it counts the rest, as in `and 4 more`.

A recommendation shows on every screen of the namespace, as a mark does,
and nobody is notified. The browser publishes it on the bus, retained, and
the progress role writes it to the progress store. Until then this screen
shows it from its own memory, and publishes it again when it connects to
the bus again. [The library bus](https://liken.sh/library/docs/reference/bus/#a-recommendation) has
the message. When you delete a `Person`, every recommendation they made or
were given goes with them.

## 6. Marking a title watched or clearing it

A movie's page and an episode's row have the marks that apply to the
title. Mark watched is at the end of the playback buttons, and Clear
progress follows the status. Each mark applies to everyone at the
screen, the same people the continue-watching row is read for, and it
takes effect at once, with no confirmation step.

| Mark | Where it shows | Effect |
|---|---|---|
| Mark watched | on a title they have not finished | The title counts as finished. A film leaves the continue-watching row. In a series, a set, or a franchise, the next title takes the card. |
| Clear progress | on a title they started or finished | The title counts as not started, and its whole series, set, or franchise leaves the row. |

If you rewind and stop, Resume uses the earlier position. If you
then clear progress, a delayed report of that stop cannot bring the
card back. A new play or continued playback on another screen can
move the position again. This ordering needs a player and browser
that send [position versions](https://liken.sh/library/docs/reference/bus/#how-positions-are-ordered).

The actions of a continue-watching card are on the page the card
opens. A film's card opens the film's page, and an episode's card
opens the series' page with that episode's row open.

Pick up here on an episode's row, in [section 5](#5-the-screens), marks
every earlier episode watched and clears every later one in one press.
The browser publishes one mark that lists those episodes, each with its
own mark, and the progress role writes a row for each of them. An
earlier episode with no duration in the audience's play or in the
catalog is left out, as a single watched mark on it sends nothing. A
later episode the press cleared never takes the series'
continue-watching card from the episodes the press marked watched, or
from the play of the picked episode.

The browser does not write the progress store. It publishes the mark
on the bus, retained, and the progress role writes it as one play at
the end of the title for watched, or at 0 for a clear. The mark states
the duration of the audience's play of the title where one exists, and
the catalog's running time where none does. A title with neither
sends no watched mark, and the browser logs a line that says so.

The screen shows the mark with no press, once the progress role has
recorded it. The agent of `sqlite-operator` on the screen's machine tells
the browser when a play changes, and the browser then reads the
progress of the titles on its screen again. So every screen of the
namespace shows a mark pressed on another screen, and a position that
a `Play` records moves the bars, the status lines, and the
continue-watching row the same way. A change to a title the screen
does not show reads nothing more.

Neither mark deletes a play. The store keeps the earlier plays, but
the browser reads the newest play of a title, so after a clear the
screen offers no Resume and draws no position for the title. A later
play of the title replaces either mark.
[The library bus](https://liken.sh/library/docs/reference/bus/#a-mark) gives the message, and
[a list of episodes](https://liken.sh/library/docs/reference/bus/#a-list-of-episodes) gives the
form Pick up here publishes.

A play counts as finished when the time left is at or under a twentieth
of the work, and at or under five minutes, whichever leaves less time.
Where the catalog holds the operator's
[answer](https://liken.sh/library/docs/guides/enrichment/#estimated-marks) for the credits of
the title's file, the play counts as finished from the start of those
credits instead.
The jellyfin role writes a title played in Jellyfin by the same rule,
and [Keep progress with Jellyfin](https://liken.sh/library/docs/guides/jellyfin/#3-what-crosses)
states it in full. Where the `Catalog` names a Jellyfin server, the
jellyfin role also sends each mark to Jellyfin.

## 7. Playback

Enter on a title resolves what to play from the browser's own copy of
the catalog. It then publishes the list on the bus, as a play request
on `liken/library/players/{namespace}/{player}/play`. The operator names
the topic on the browser container as `LIBRARY_PLAY_TOPIC`, and
[The library bus](https://liken.sh/library/docs/reference/bus/#the-play-request) gives every field
of the request. The operator turns it into a `Play` for the `Player`,
with each item's path as a claim reference, and `media-operator` runs
it. The `Play` is named after the title, so `kubectl get plays` reads
like a listing. When the `Play` ends, the browser is shown again
on the page it left.

A play of an episode of a file of several episodes asks for the second
of the file where the episode starts, and plays to the end of the file.
So the offer of what comes next names the work after the file's last
episode: a play of the first episode of a double offers the episode
after the double. When the file has no duration to split, the play
starts at the beginning of the file, and the browser's log has a line
that says so.

## Every screen shows every library

Nothing scopes a `Player`'s screen to a subset of the namespace's
libraries. A screen that should show fewer libraries needs a namespace
of its own. See
[The namespace is a boundary](https://liken.sh/library/docs/guides/libraries/#the-namespace-is-a-boundary).
