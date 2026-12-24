# 121, The browser on a small TV

Proposed and built on 2026-12-23. No drill has run on a TV.

## The problem

The browser's pages are drawn for a frame of 1920 by 1080 logical
pixels, and the compositor's scale decides how many of those a TV has. A
4K TV at a scale of 2 has all of them. A TV of 1366 by 768 states a scale
of 1, so its frame was 768 logical pixels tall, with the margins, the
posters, and the type of a frame of 1080. On such a TV:

- the home page's banner lost its logo and its facts off the top as soon
  as the first row had focus
- a movie's page cut off the posters of its set, and its status line ran
  under the marks
- the table of a movie's files broke a line over the row under it
- a person's page shrank its posters to fit the rows left, and their
  names ran into each other
- card lines were cut to the wrong width, because a read cuts them for a
  frame 1920 wide

## The scale

A window that would have fewer than 1080 logical rows is laid out at its
height divided by 1080. Any other window keeps the compositor's scale,
and `--scale` wins over both.

| Output | Stated scale | Scale used | Logical frame |
|---|---|---|---|
| 1280 by 720 | 1 | 0.667 | 1920 by 1080 |
| 1366 by 768 | 1 | 0.711 | 1921 by 1080 |
| 1920 by 1080 | 1 | 1 | 1920 by 1080 |
| 3840 by 2160 | 2 | 2 | 1920 by 1080 |
| 2560 by 1440 | 1 | 1 | 2560 by 1440 |
| 3840 by 1600 | 2 | 1.481 | 2592 by 1080 |

`display-operator` gives every output 3840 or more pixels wide a scale of
2, so the rule also reaches a wide monitor of 1600 lines, which had 800
logical rows.

The idle screen and the player's display already draw at the height over
1080 on every output. They take turns with the browser on one TV, so with
this rule the clock and the margins stay in one place there too. At 768
lines the side margin goes from 96 pixels to 68.

### Set aside

- **A frame of about 900 rows**, with larger type. Captured at 768 lines,
  the banner's logo was still cut off, the status line of a movie's page
  took two rows, and the posters of a set were cut at the foot. It would
  also move the clock when a film starts. The smallest type of the
  1080-row frame is 15 pixels at 768 lines and 14 at 720, the size the
  player's display uses there, and it reads.
- **A second set of margins, posters, and type for small screens.** Each
  page would have two layouts to design and check, and the reads would need
  to know the frame they cut lines for.
- **A smaller output scale from the compositor.** `display-operator`
  gives Weston a whole number of 1 or more.

## Lines and curves on a scaled frame

The browser draws shapes with no antialiasing: a shape fills a pixel
where it covers the pixel's centre. At a scale of 0.711, a line one
logical pixel thick covers no centre at about three places in ten, and
there it wasn't drawn. The sides of a focus outline came out two or three
pixels thick. The turned words on a wall's rail are shapes too, and they
lost their dashes, so `A–C` read as `A C`.

Two rules fix this:

- Every thin line goes through one module, which moves the line to whole
  pixels of the panel and gives it a thickness of at least one. The edges
  of a gradient, and of the solid ground beside it, move to the same pixel,
  because a gap between the two showed as a bright line across a movie's
  page. A line that is on whole pixels already is drawn where it was.
- A window shorter than 1080 lines draws its shapes with four samples to
  the pixel, which keeps the turned words and smooths the dots, the faces,
  and the loading mark. The renderer fixes this when it is built, so a
  window that crosses 1080 lines gets a new renderer. The cost is a target
  of four samples for each pixel, 17 MB at 1366 by 768. A taller window
  keeps no such target, and its pixels don't change.

Four samples alone would leave a thin line sharp in one place and two dim
pixels in another, so the first rule stays.

## The backdrop's size

At 1366 by 768 the frame is 1920.94 logical pixels wide. The prefetch
rounded that and a page cut it down, so the page asked for a backdrop
nobody had decoded and opened on black. Both now round.

## Proof

Table tests cover the scale and the smoothing for each output, the
thickness of a line at every place on the panel, and the size a backdrop
is asked for at.
Captures of every screen, over a copy of a catalog, were compared by eye at
1366 by 768 and 1280 by 720.

At 1920 by 1080, 3840 by 2160, and 3840 by 1600 with a scale of 1, the
captures of the old and the new browser were compared by pixel. Two runs of
the old browser already differ by up to 2 levels of 255 in some pixels of
the art. The old and the new differ by no more than that, except for one
pixel of a wall, which differs by 3.
