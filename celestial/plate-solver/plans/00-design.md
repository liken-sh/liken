# The plate-solver design

Proposed and built on 2026-12-22, as the `plate-solver` part of
[plan 12 of `astrophotography-operator`](../../../astrophotography-operator/plans/completed/12-the-sky-and-the-solver-come-from-celestial.md).
That plan has the alternatives that we set aside.

## The problem

`astrophotography-operator` finds the stars of a frame with
SourceExtractor and solves them with astrometry.net, and the
[`astrometry`](../../../astrometry/) image has both. astrometry.net needs
index files for each field of view, takes no account of the motion of the
stars, and is hard to build small. `celestial-solver` needs one file for
every field of view, and moves each star to where it was when the frame was
exposed.

## The design

A Rust server links
[`celestial-solver`](https://github.com/gaker/celestial) and answers two
questions over HTTP with JSON on a Unix socket, as [`sky`](../../sky/) does.
The [README](../README.md) documents the questions, and the crate
`questions/` has their types and a client.

- **Each question has a process.** A search in the library can't be
  stopped, and a thread can't be killed. A process ends when the time is up
  or the client goes away, and gives its memory back. It costs a few
  milliseconds.
- **The detector searches one tile at a time.** It needs several times the
  memory of the pixels that it searches, so the memory of a whole frame
  would grow with the camera. A tile is 1024 pixels wide, with a margin of
  64 pixels of its neighbors. Four tiles are searched at once, and a thread
  that is done takes the next one.
- **A wide search is many small ones.** One search over a radius of 5
  degrees took 167 seconds for a frame 20 arcminutes wide, because it
  compares every pattern in the frame with every pattern in the area.
  `src/cones.rs` covers the area with small circles, nearest first. A
  frame near the hint takes the same time whatever the radius is.
- **A match has to be one of this camera.** `celestial-solver` accepts a
  match when chance explains it with odds of less than one in a billion,
  if false stars are spread evenly. In a nebula they aren't. On a plate of
  M42 it accepts matches with a scale that is 4 to 11 times too large. So
  `src/solution.rs` also asks for the scale and the center that the question
  allows, for square pixels, and for 15 stars that match.
- **The center has to be near the stars.** The odds say that the stars
  match, and not that the center of the frame is right. Clouds or a tree can
  leave stars only in a corner. So the server fits no polynomial for the
  distortion of the optics, which is free to bend outside of the stars. A fit
  without one matches only a part of a distorted frame. So the server gives no
  solution when the center is too far from the stars that match, for the size
  of their residuals.
- **The server measures the width of a star itself,** because
  `celestial-solver` doesn't. `src/width.rs` fits a Gaussian to a star in
  focus. A star far out of focus is a ring, and `src/outline.rs` measures the
  whole outline, because each piece of a ring is as narrow as a sharp star.
  For a star in focus, `src/center.rs` refines the detector's position
  with a Gaussian window sized to the measured width. The server then
  measures the width at that position.
- **The program is static, on `scratch`,** and the image has no catalog.
  The data of Gaia is under CC BY-NC 3.0 IGO.

## Why the crate comes from a fork

Upstream has merged all five changes below. `Cargo.toml` pins a commit on
[the fork's main branch](https://github.com/chrisguidry/celestial/tree/main)
that matches upstream. Both servers can switch to the published crates
when a release newer than 0.5.0 includes these changes.

[Upstream moved the detector to `celestial-images`](https://github.com/gaker/celestial/pull/27).
`celestial-solver` still exposes it through its existing API.

- **It solves a list of stars**
  ([gaker/celestial#19](https://github.com/gaker/celestial/pull/19)). The
  public functions of 0.5.0 take an image. There are two ways to solve a list
  without a change. One draws an image with the stars of the list and solves
  that, which costs the memory that the tiles save, and moves each star
  again. The other copies the matching and the verification into this
  repository, on top of the functions of `celestial-catalog`. Both are worse
  than a small function in the crate, `solve_stars`, which starts the crate's
  own solve after its detector.
- **A star of the catalog is evidence once**
  ([gaker/celestial#18](https://github.com/gaker/celestial/pull/18)). Version
  0.5.0 adds up the odds of each detection as if every one were a separate
  star. When a list has several detections of each star, and one of them is
  near a star of the catalog by chance, the others are too. Three wrong pairs
  and two copies of each detection reach log-odds of 66, and 20.7 is enough.
  With the change, a star of the catalog counts for one detection, and the
  others near it count as false ones.
- **The detector is several times faster**
  ([gaker/celestial#20](https://github.com/gaker/celestial/pull/20)). Version
  0.5.0 goes over the whole image once for each step. Upstream runs the steps
  together on a few rows at a time, which stay in the processor's cache. The
  stars are the same to the last bit.
- **The noise of a large image comes from a sample** of its pixels
  ([gaker/celestial#21](https://github.com/gaker/celestial/pull/21)). The
  detector picks one pixel from each successive interval using a fixed
  pseudorandom sequence. Varying the offset reduces the risk of sampling
  the same phase of a repeating pattern in the frame. Small frames and samples
  with too little information still use every finite residual. Sampling
  can change a star's position and signal in the last digits, and which
  of the faintest stars are found.
- **The detector centers a star with a Gaussian window**
  ([gaker/celestial#22](https://github.com/gaker/celestial/pull/22)).
  Sizing the window to the star gives the solver a better starting position.

## The plates

The plates are from the STScI Digitized Sky Survey, with the hint off by 1
degree and the right scale give or take 10 percent. The parameters were
chosen on the first two sets. The third was fetched afterwards, and half of
it is in the Milky Way. astrometry.net had SourceExtractor's list, the 2MASS
and Tycho-2 indexes, and 90 seconds of CPU time. `plate-solver` had the
standard DR4 catalog of 2.2 GB. A solve counts when the center is within 30
arcseconds of the plate's own.

| Plates | astrometry.net | `plate-solver` |
|---|---|---|
| 18 of 20 arcminutes | 17 | 17 |
| 6 of 100 arcminutes | 5 | 6 |
| 20 of 20 to 60 arcminutes, not tuned on | 17 | 19 |

Neither gave a wrong answer. Neither solved M42 at 20 arcminutes, where the
nebula hides all but 17 stars, or M11 at 25 arcminutes, a dense cluster in
which most stars overlap. Only `plate-solver` solved M8, a field in Carina,
and NGC 7000 at 100 arcminutes.

With the detector's own settings, three fewer of the first 18 solve. It
drops a star within 20 pixels of a brighter one, and one that overlaps a
neighbor, so the Milky Way has too few left. More stars in a pattern, more
patterns for each star, finer tiles, and a lower limit on the signal solved
no other plate.

To test the rejection, we asked with each of the 44 plates' lists about a
place 40 degrees away or more, and with 500 random stars about the place of
each plate, over a radius of 1 degree. None of the 88 questions had a
solution. The longest took 21 seconds.

A list doesn't have to be random to be wrong. Against the DR4 catalog, at
places all over the sky, we asked about lists that a detector or a mount can
make: several detections within 2 to 6 pixels of each star, exact copies, two
to four images of each star, clusters, trails, grids, columns, arcs, a few
stars, and stars in one patch. The crate as published accepts false matches
with 3 to 12 stars from such lists. With each star of the catalog as evidence
once, it accepted none of 3480, before the checks of `src/solution.rs`. The
fewest stars of a plate that solves are 21, so a minimum of 15 loses no plate.

Real stars that were there two to four times, or behind clouds, solved at the
right place or not at all: 500 lists, half of them asked about another place.

For the distance of the center, we asked about real stars through a lens that
moves each one outwards or inwards by the cube of its distance from the
center. The frame has 4000 x 3000 pixels, and the list has the 500 brightest
stars, with errors of up to half a pixel. Before the check of the residuals,
centers were off by up to 506 arcseconds:

| Moved in the corner | Scale | Part of each side with stars | Solved | Largest error of the center |
|---|---|---|---|---|
| 15 pixels | 6 arcseconds per pixel | all | 40 of 40 | 0.9 arcseconds |
| 25 | 6 | all | 36 of 40 | 1.1 |
| 50 | 6 | all | 3 of 80 | 0.6 |
| 100 | 6 | all | 3 of 80 | 0.8 |
| 50 and 100 | 6 | 0.6 | 0 of 160 | |
| 20 | 1.5 | all | 23 of 24 | 0.2 |
| 50 | 1.5 | all | 0 of 48 | |
| 100 | 1.5 | all | 3 of 48 | 0.4 |
| 50 and 100 | 1.5 | 0.6 | 0 of 96 | |

The check compares the residuals, because they show the distortion. They are
about 1.4 to 2.1 pixels in a frame with 50 pixels or more, and 0.1 to 0.5 for
nearly every plate. The highest of a plate is 1.03. A check that compares the
middle of the matched stars with the middle of the list left a third of the
wrong centers.

The limit of 1.5 pixels for a center near the matched stars is there for
distortion that isn't centered in the frame. Of 1174 solutions behind random
lenses, two had wrong centers without it, by 50.5 and 35.2 arcseconds, with 38
and 23 stars that matched. Its price is most of the frames with 50 pixels of
distortion: without it, 64 of the 80 at 6 arcseconds per pixel solve, and
their centers are right.

The same check costs little when something hides a part of a plate. We left
out the stars of each of the 44 plates outside of one part, and asked about a
place 3 arcminutes away, within 0.3 degrees:

| Stars in | Solved without the check | With it |
|---|---|---|
| the whole plate | 41 | 41 |
| the left half | 35 | 34 |
| a corner of 0.6 of each side | 29 | 28 |
| 0.5 | 19 | 19 |
| 0.4 | 9 | 8 |

No center was off by more than 1.8 arcseconds.

## Width and count of the stars

On synthetic frames with noise and 400 stars of a known width,
SourceExtractor has the settings of the worker: no filter, and its
defaults.

| Width of the stars | `plate-solver` | SourceExtractor |
|---|---|---|
| 1.6 pixels | 1.62 | 4.38 |
| 2.5 | 2.50 | 4.39 |
| 4 | 4.00 | 4.47 |
| 7 | 7.00 | 5.33 |
| 12 | 11.99 | 6.59 |

SourceExtractor finds 772 to 1534 stars in these frames. Without a filter,
most of them are noise, and the median width is mostly that of the noise.
So `medianFWHM` changes for the same frame when an operator moves to
`plate-solver`, and a limit on it needs a new value. The count of stars
is also lower: 17 to 28,130 on the plates, where SourceExtractor finds 1522
to 50,651.

For stars out of focus, 40 rings with a hole of 0.4 of their radius were
drawn in a frame, with 2.6 pixels of seeing. The noise of a pixel was 8, and
the flux of a star was 20,000, up to five times more or less:

| Radius of the ring | Found, of 40 | Width |
|---|---|---|
| in focus | 40 | 2.6 |
| 2 pixels | 40 | 4.1 |
| 4 | 40 | 8.5 |
| 6 | 35 | 12.7 |
| 8 | 25 | 16.4 |
| 10 | 24 | 20.3 |
| 12 | 16 | 24.3 |
| 16 | 1 | 28.4 |
| 20 | 0 | none |

The detector looks for small bright spots, so it misses more of the rings as
they get larger. A frame where it finds none has no width.

## Time and memory

Measured with 4 threads on a laptop, and on a small computer of the kind that
sits beside a telescope (an Intel N5105, with other programs running). The
frames have 16-bit pixels: two real ones of 20 megapixels, with 90 and 3200
stars, and a synthetic one of 62 megapixels with 8000. The memory is that of
the small computer.

| `stars` | Laptop | Small computer | Memory |
|---|---|---|---|
| 20 megapixels, 90 stars | 0.09 s | 0.2 s | 49 MB |
| 20 megapixels, 3200 stars | 0.13 s | 0.3 s | 60 MB |
| 62 megapixels, 8000 stars | 0.3 s | 1.1 s | 51 MB |

With the detector of `celestial-solver` 0.5.0, the same frames took 0.9 to 3.3
seconds on the laptop, 2 to 7 seconds on the small computer, and up to 190 MB.

From a real frame of 20 megapixels to its position, with both questions, the
small computer took 0.55 to 0.8 seconds for each of five frames. That used the
small catalog, a field of 1.8 by 1.2 degrees, and a hint within half a degree.

A solve took 1 to 10 seconds on the plates, with a hint 1 degree off and 6
threads, and at most 190 MB. For a plate 20 arcminutes wide, with a radius
of 5 degrees and 4 threads:

| The frame is off by | Longest time of two plates |
|---|---|
| 0 degrees | 0.8 s |
| 1 degree | 4 s |
| 2 degrees | 20 s |
| 3 degrees | 40 s |

The memory counts the pages of the catalog that a search read, which the
kernel can take back. The number of circles grows with the area, so a frame
half as wide should take about four times as long.
