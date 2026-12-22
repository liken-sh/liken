# 103, One style for the full-screen programs

Proposed and built on 2026-12-21.

## The problem

Three `iced` programs fill a screen: the idle screen
(`media-operator/idle`), the media browser
(`library-operator/media-browser`), and `studio-screen`
(`recording-operator/screen`). Each had its own copy of the same canvas,
margins, type sizes, opacities, and colors, with a comment that named the
file the numbers came from. The idle screen and the browser take turns on one
panel, so a copy that changes alone moves the clock when one replaces the
other. `studio-screen` also had its own copy of the brand's amber, because
`liken-iced` didn't export `--warm`.

## The design

`liken-iced`, the crate in `brand/iced`, will have a module `screen` with the
values that more than one of the programs draws with:

- the canvas of 1080 rows, and its width for a surface
- the side margin and the top and bottom margin
- the metric of the typeface, the conversion between a type size and its line
  box, and the type sizes of small text
- the colors of text, secondary text, a bar's fill, and its track
- the opacities of a dim part, a bar's track, and a panel
- the rounded rectangle

The palette will have `--warm` as its sixth token.

Each program keeps its `look.rs`. It takes the shared values from the module
and adds the ones that only it has, so its views still read one file.

Nothing on a screen will change. A value that differs between the programs
stays with its program:

- **Dimmed art in the browser.** It has an opacity of 0.42, and the shared
  `DIM` is 87/255, about 0.34. The browser's applies to art that nobody chose,
  and the shared one to text.
- **The browser's type scale.** It has steps of 54, 39, 25, and 22 for reading
  from a couch. Only its smallest step, 21, is a shared size.
- **The browser's line height.** It is 1.32 times the type size, and the
  shared line box is 1.326 times.
- **The browser's volume row.** It starts 56 below the top edge, and its panel
  and track have the opacities 0.8 and 0.69. The idle screen's row is two
  lines under the clock, with 203/255 and 175/255.
- **The background.** The idle screen and the browser are black, because they
  share a panel with a film. `studio-screen` uses the brand's `--page`.

## What we set aside

- **One look for all three.** The browser's row and type scale could take the
  shared values. That changes what people see, so it is a decision of its own.
- **The player's display.** `media-operator/display` states the same margins
  and sizes in `theme.rs`, in ASS units. It is an overlay on a film and not a
  full-screen program, so it isn't part of this change.
- **A shared harness.** The programs also copy their window, frame loop, and
  supervisor. This plan covers only the style.

## A picture that is out of date

The same change ends the idle screen and the browser when they can't draw,
as `studio-screen` already does. A compositor keeps the last picture of a
program that stops drawing, so after a lost GPU device the old picture would
stay on the panel. Each program will exit with code 8 when its picture has
been out of date for the grace period, and the kubelet will start it again.

- **A compositor that stalls.** It holds every buffer, and the wait for the
  next one times out. The idle screen and the browser will wait, because a new
  program couldn't draw either. The price is that a swapchain that times out
  forever, under a compositor that works, no longer ends the process.
  `studio-screen` will exit, because its old picture can say Ready while a
  session runs.
- **A film over the browser.** The browser draws nothing then, so the time
  doesn't count. A browser that loses its device under a film exits after the
  film.
- **OpenGL.** `wgpu`'s GL backend waits in the driver while the window is
  hidden, which looks like a driver that hangs. The idle screen and the
  browser will not watch for an old picture there.
- **Files on a library volume.** A read of a network share can wait for as
  long as the server is away. The browser will read a person's biography on a
  thread of its own, as it does with art, so its frame loop doesn't wait.

## How we proved it

We captured the screens of the three programs before and after the change with
each program's own capture flag, and compared the pictures pixel by pixel. The
wall clock and the time of each captured frame were held still, so two runs of
one build draw the same picture.

A few of the browser's pictures still differed between two runs of the
unchanged build, because a press or a piece of art arrived in another frame.
We repeated those runs with both builds. For each such picture, the two builds
drew at least one identical frame. Every other picture was identical.
