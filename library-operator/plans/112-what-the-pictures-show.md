# 112, What the pictures show

Proposed on 2026-12-22. Part 1 is built on 2026-12-23. Part 2 is not built.

## The problem

Some of what a person asks for is in the picture, and no provider states
it. A black and white film has no genre that says so, and TMDb's keyword
for it is on some of them and missing from others. A film that is snow
from end to end, or water, says it in its frames and only sometimes in its
plot.

The trickplay tiles already hold a small picture of every ten seconds of a
video. A fact can read them without opening the video.

## The rule

The pictures are measured once, when a film's tiles arrive. The
measurement goes in a ledger beside the film. The walk scores the ledger
into the `themes` table of
[plan 110](completed/110-seasons-and-themes.md), as evidence with the signal
`picture`, and the media browser draws a theme from the picture as it
draws any other. No reader opens a tile to choose a film.

## Part 1, In Black and White

### The fact

`color` is a fact of the library `Job`, in a small container of its own.
It reads the sheets of a film's tiles, and it uses only arithmetic: no
model, no GPU, and no provider. It is on unless `spec.color.enabled` is
false, because it costs about a second and 4 MB for a film. The switch is
for a cluster that reads a volume which another one writes to: it then
reads no tiles and writes no ledger, and its walk still scores the ledger
that the other cluster wrote. It measures movies
alone, because an episode in black and white says nothing of its series.

One picture has no color when its color follows from its lightness alone.
A gray picture is the plain case. A sepia print and a blue night tint are
the others, because the tint of each gray is the same everywhere in the
picture. The fact fits one smooth curve from lightness to tint for each
picture, in the Lab color space, and measures how far the picture is from
the curve on average. Under a distance of 1, the picture has no color. A
distance of about 2 is the smallest that a person sees. A strong tint gets
more room, 18% of its own strength, because a JPEG stores color at half
the resolution of light and a strong tint is therefore less even. Real
tinted prints of *Nosferatu* (1922) and *Häxan* (1922) needed that room.

A film is in the theme when four fifths of its pictures have no color.

| A film | In the theme |
|---|---|
| Tinted or toned from end to end, one tint or one for each scene, as many prints of *Nosferatu* (1922) are | Yes |
| In black and white with a part in color under a fifth of its length, as *The Phantom of the Opera* (1925) has | Yes |
| With more color than that, or with a colored object in more of its scenes | No |
| In color that was drained until little is left | No |
| Colorized later | No |
| In a black and white and a color version, as two videos | Yes, because a person can play the one in black and white |
| With no tiles, or with fewer than 30 pictures that aren't black | No, and it is measured when its tiles arrive |
| A documentary, or shorter than an hour | No. The first is often archive film, and the second is not what the strip is for |

Black pictures count for nothing, so fades and the empty end of the last
sheet change no answer.

### The ledger

`.liken/color.yaml` has one entry for each video that has tiles: how many
pictures counted, the share with no color, the time the tiles were made,
and the version of the measurement. The walk opens the gap of a film again
when the tiles are newer or the version is older. Tiles that are made
again, for an HDR film whose earlier ones were washed out, are therefore
measured again.

An operator keeps the answer of a later version of the measurement. Two
clusters with different releases would otherwise measure every film again
in turn.

The fact asks whether the folder takes the ledger before it opens a sheet.
A volume that refuses writes keeps no attempt, so each walk opens its films
again, and only the check runs.

The container has 128Mi, so a sheet over 3200 by 3200 pixels is refused by
its header, and so is a progressive JPEG or one in four inks, which take
several times the memory of the picture. A refusal is an error attempt. The
largest sheet that is left takes 63 MB. Tiles of 10 by 10 pictures fit up
to 320 pixels wide, and a wider layout is measured only where no narrower
one is beside it.

A walk scores what the ledger holds, so a change to the four fifths costs
a walk. A change to the measurement of one picture raises its version and
costs a read of the tiles.

## Part 2, moods and places from a picture model

`pictures` is a second fact, in a worker `Job` of its own, off unless
`spec.pictures.enabled` is on. It has the shape of `appearances` and
`titles`: an image of its own, a share of the processor or a GPU, a bound
on the videos of each `Job`, and a ledger entry after each video, so a
stopped run loses one film.

It takes 40 pictures from a film, spread evenly, and gives each to an image
encoder that was trained to match pictures with sentences. It compares
each with a fixed list of phrases, such as "snow falling on a forest". The
image includes the vectors of the phrases and no text model. The ledger,
`.liken/pictures.yaml`, holds how many of the 40 match each subject, and
the name and digest of the model. `.liken/pictures/` holds the vectors, 31
KB for a film, so a new phrase needs no second look at the tiles.

The themes, each with a gate on the genres so that the picture chooses
among films that could belong:

| Theme | From the pictures | Gate |
|---|---|---|
| Quiet Science Fiction | calm, dreamlike, and sad pictures | Science Fiction, and not Action, Comedy, Family, or Horror |
| Crime After Dark | dark streets, hard light, little color | Crime with Mystery, or Wikidata's class of neo-noir, detective film, or whodunit |
| Snowbound | snow in a tenth of the pictures | Horror, Thriller, Mystery, or Crime, and not Family |
| Something in the Water | sea or underwater in an eighth of them | Horror or Thriller, and not Family |

The score needs fixed numbers, such as how well a phrase matches an
average film. They must come from films in the public domain or under an
open license. They can't come from one household's library, and they can't
be worked out from the library at hand, because a film would then change
its theme when another film arrives. **Part 2 lands only if the lists with
those numbers are as good as the prototype's.** Otherwise it stays a
proposal.

The model under test is SigLIP 2. Its weights are under the Apache License
2.0. Its training set, WebLI, isn't public, so nobody outside its maker
can say what the model saw. The manual has to say so where it says how to
turn the fact on.

## Decisions

- **Two facts and two ledgers.** Part 2 adds a file and a worker, and
  changes nothing of part 1. A cluster that never turns part 2 on has the
  black and white films anyway.
- **The tiles, and not the video.** A decode costs minutes and the tiles
  cost about a second. Jellyfin's own tiles serve as well as the
  worker's.
- **A container in the library `Job`, and not the trickplay worker.** The
  worker has the pictures in hand, but it never sees tiles that Jellyfin
  made or that exist already. A second path for those would be all of this
  fact again.
- **The picture alone makes a black and white member**, with 4 points.
  Nothing else on the volume says it better.
- **Distance from a curve, and not the amount of color.** The amount alone
  puts a tinted film beside a drained color film, and it has no number that
  parts them. In a test library of 1,600 films, at least 88% of the pictures
  of each black and white film had no color, and at most 71% of the
  pictures of any color film. The four fifths is between the two.
- **No theme of deserts.** The prototype found the deserts, and the films
  had nothing else in common.

## How it is proved

Tests draw their own pictures: gray, sepia, a tint for each scene, a
colored object, drained color, and a film with too few pictures. No frame
of a film is in the repository. The lists are read by a person on a real
library before each part lands.
