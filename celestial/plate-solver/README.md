# plate-solver

`plate-solver` is a small server that reads a frame of the night sky. Its
first question is which stars the frame has, and how wide they are, which
says how good the focus is. Its second is where those stars are on the
sky, which says where the telescope really points.

A program that has such questions runs `plate-solver` beside it, in the
same pod, and asks over a Unix socket. The server keeps no state and
reaches no network. The caller has to know about where the telescope points
and what its plate scale is. The server has no search of the whole sky.

The detector and the solver are
[`celestial-solver`](https://github.com/gaker/celestial) by Greg Aker,
which matches patterns of four stars against a catalog of Gaia's stars.
`plate-solver` adds a small memory for a frame of any size, the width of the
stars, the search around a hint, and checks that reject a wrong match. It
builds the crate with [two patches](celestial-solver/fetch.sh).
[The design](plans/00-design.md) has the reasons and the measurements.

`astrophotography-operator` runs `plate-solver` as a sidecar. `plate-solver`
has no manual, because nobody installs it by hand.

## The star catalog

The image has no catalog. Upstream's [page about the star
catalog](https://github.com/gaker/celestial/blob/main/book/src/solver/catalog.md)
says where to download one, and how large each is. Mount the file in the
pod and name it with `--catalog`.

The catalogs have data of ESA's Gaia mission, whose license, [CC BY-NC 3.0
IGO](https://creativecommons.org/licenses/by-nc/3.0/igo/), doesn't allow
commercial use. The MIT license of `plate-solver` doesn't cover a catalog.

The server maps the file into memory, and the kernel reads only the parts
of the sky that a search needs. Never change the file while a server has it
open. To move to another catalog, write a new file and restart the server.

## Run it beside a program

The image `ghcr.io/liken-sh/plate-solver` has one static program, and runs
as the user 65534. Declare it as a native sidecar, an init container with
`restartPolicy: Always`. The kubelet starts the program once the startup
probe passes, and restarts `plate-solver` alone when it fails.

```yaml
spec:
  initContainers:
    - name: plate-solver
      image: ghcr.io/liken-sh/plate-solver:<version>
      restartPolicy: Always
      args: ["--frames", "/frames", "--catalog", "/catalog/catalog-standard.bin"]
      startupProbe:
        exec:
          command: ["/plate-solver", "ready"]
        periodSeconds: 1
      resources:
        requests:
          memory: 256Mi
        limits:
          memory: 512Mi
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: ["ALL"]
      volumeMounts:
        - name: plate-solver
          mountPath: /run/plate-solver
        - name: frames
          mountPath: /frames
          readOnly: true
        - name: catalog
          mountPath: /catalog
          readOnly: true
  containers:
    - name: operator
      volumeMounts:
        - name: plate-solver
          mountPath: /run/plate-solver
  volumes:
    - name: plate-solver
      emptyDir: {}
```

| Flag | |
|---|---|
| `--socket <path>` | The default is `/run/plate-solver/plate-solver.sock`. |
| `--frames <directory>` | The frames that `stars` can read. A server without it refuses `stars`. |
| `--catalog <file>` | The star catalog. A server without it refuses `solve`. A file that doesn't open ends the server at its start. |
| `--limit <seconds>` | The longest time for one answer. The default is 60. |

The kubelet can't send an HTTP probe to a Unix socket, so
`plate-solver ready` asks the server and exits with 0 when it is ready.
Every user in the pod can connect to the socket.

Give the container a memory limit of 512 MiB. The largest questions that we
tried also have an answer under 256 MiB: a frame of 62 megapixels, and a
solve of 10,000 stars with 16 threads. Each question has a process of its
own, but on a node with cgroup v2 a question that goes over the limit ends
the server too. The kubelet sets
[`memory.oom.group`](https://docs.kernel.org/admin-guide/cgroup-v2.html) on
the container, so the kernel kills all of its processes together, and the
kubelet starts the container again. A node whose
[kubelet configuration](https://kubernetes.io/docs/reference/config-api/kubelet-config.v1beta1/)
has `singleProcessOOMKill: true` loses only the question, which gets the
status 500.

The server answers one question at a time, with every CPU that the
container may use. A question waits for its turn, and the limit counts from
its turn. A client that closes its connection ends its question at once,
also while it waits. On SIGTERM the server gives the answer in progress ten
seconds to finish. It leaves its socket behind, and the next server at the
same path replaces it. It logs its start and its failures, and nothing about
the questions.

## Ask from Go

The package `client` has a type for each question and answer:

```go
solver := client.New(client.Socket("/run/plate-solver/plate-solver.sock"))
found, err := solver.Stars(ctx, client.StarsQuestion{Frame: "2026-12-22/0001.fits"})
answer, err := solver.Solve(ctx, client.SolveQuestion{
	Width: found.Width, Height: found.Height, Stars: found.Stars,
	RADegrees: 10.68, DecDegrees: 41.27, RadiusDegrees: 2,
	ScaleLow: 1.35, ScaleHigh: 1.65, Time: exposed,
})
```

There are three ways not to get a solution:

- **No match.** `err` is nil, `answer.Solution` is nil, and `answer.Reason`
  says why. The frame can have clouds, or point somewhere else. When
  `answer.LimitReached` is true, the time ran out first, so a smaller radius
  or a better hint can help.
- **No answer.** The error has `client.ErrNoAnswer` in its chain. The server
  isn't there, or failed, or took longer than the context allows, or gave an
  answer without a field that the client knows. The same question can have an
  answer later. When the error also has `client.ErrUnfinishedFrame`, the
  file is only the start of a frame. Ask again when the file changes, and not
  forever: a file that was cut short for good has the same error.
- **Refused.** The error is a `*client.RefusedError`. The question is
  wrong, or the server has no catalog, and asking again doesn't help.

The package `client/clienttest` has a fake server for a test. It works in
a `testing/synctest` bubble, and its default answers are answers of the
real server.

## The questions

Each question is a `POST` with a JSON object to the path of its name, and
its answer is a JSON object. Every angle is in degrees.

**A position in a frame** is in pixels. The center of the first pixel of
the file is (0, 0), `x` is along `NAXIS1`, and `y` is along `NAXIS2`. FITS
itself, SourceExtractor, and astrometry.net call the same place (1, 1).

A question that is wrong gets the status 400 and one line of text that
names the field, such as `decDegrees: 91 is not from -90 to 90`. A field
that the question doesn't have is refused. A line repeats at most 100
characters of a value. The other statuses are:

| Status | |
|---|---|
| 404 | The question doesn't exist. |
| 405 | The method is wrong. |
| 408 | The question did not arrive within five seconds. |
| 409 | The file of `stars` ends before its frame does. A program may still write it. |
| 413 | The question is over 1 MiB. |
| 500 | The server failed. It logs why. |
| 504 | `stars` reached the limit. The server logs it. |

### `GET /ready`

| Field of the answer | |
|---|---|
| `frames` | Whether the server has a directory of frames. |
| `catalog` | The open catalog, or `null`. |
| `catalog.release` | The release of Gaia, `DR3` or `DR4`, from the epoch. Empty for another epoch. |
| `catalog.epoch` | The year that the catalog's positions are for. |
| `catalog.limitingMagnitude` | The magnitude of its faintest stars. |
| `catalog.stars` | How many stars it has. |

### `stars`

The stars of a frame.

| Field of the question | |
|---|---|
| `frame` | The path of a FITS file under the directory of the frames. A path that leaves the directory is refused, also when a link does it. |

The server reads the image of the first header, in any of FITS's integer
and floating-point formats. It doesn't read a compressed image, which is in
an extension. It takes the pixels of a color camera's mosaic as they are,
and of an image with three planes, the first. A side of the frame can have
100,000 pixels.

A program that writes a frame should write it under another name and rename
it when it is done. The server notices a file that is too short. It can't
notice one that has its whole length and not yet its pixels.

| Field of the answer | |
|---|---|
| `width`, `height` | The size of the frame, in pixels. |
| `found` | How many stars the frame has. |
| `stars` | The 5000 brightest at most, brightest first. A frame without stars has an empty list. |
| `stars[].x`, `stars[].y` | The position. |
| `stars[].flux` | The sum, above the background, of the pixels that stand out from it. It leaves out the faint edge of the star, so it is for the order of the stars and not for photometry. |
| `medianFWHM` | The median full width at half maximum in pixels, of the 500 stars with the most signal that aren't saturated. It is `null` when no star has a width. |

A star that is far out of focus is a ring or a disk. Its width is the
diameter of the outline around everything brighter than half of its brightest
part, so the dark center counts, and the width grows as the focus gets worse.
The detector can take a ring for several stars, so `found` and `stars` mean
little for such a frame. It misses some stars that are wider than about 12
pixels, and most that are wider than 24. So a program that focuses must not
take a `null` for a good focus: the stars can be too wide to find.

### `solve`

Where a frame points.

| Field of the question | |
|---|---|
| `width`, `height` | The size of the frame, from 16 to 100,000 pixels. |
| `stars` | Up to 10,000 objects with `x`, `y`, and `flux`, in any order. The fluxes only say which stars are brighter. Of the stars that are less than 3 pixels apart, the brightest counts. |
| `raDegrees`, `decDegrees` | The expected center of the frame, ICRS. J2000 is within 0.02 arcseconds of it. |
| `radiusDegrees` | How far from there the center can be, up to 20. A match whose center is farther away is no solution. |
| `scaleLow`, `scaleHigh` | The range of the plate scale, in arcseconds per pixel. At `scaleHigh`, the frame can be 30 degrees from corner to corner. |
| `time` | When the frame was exposed, RFC 3339, from 1960 to 2099. The solver moves each star of the catalog to where it was then. |

A solution needs 15 stars that match, however well fewer of them fit. A list
that isn't of real stars, such as the pieces of rings, can match a few stars
of any part of the sky. So a frame with a few bright stars, or with an
exposure that is too short, has no solution.

The stars that match also have to say where the center of the frame is. There
are two cases where they don't, and the `reason` says which one it is and
what to do:

- **Stars only on one side.** Clouds, a tree, or a dome can hide the rest of
  the frame. Stars in half of the frame are enough. Stars in one corner can be
  enough when their positions are good to a few tenths of a pixel.
- **Optics that distort the frame.** A solution has no terms for distortion.
  With a wide lens, only the stars of one part of the frame match, and the
  center is wrong when that part is somewhere else. In a frame of 4000 x 3000
  pixels, a lens can move the stars in the corners by about 25 pixels. When it
  moves them by 50 or 100 pixels, many frames have no solution, and frames
  with stars only on one side almost never have one. Send a smaller frame from
  the middle of the sensor, or use a field flattener.

With a strong distortion, the `reason` can also be that no stars match.

The search goes from the expected center outwards, one small circle after
another. So a wide radius costs time only when the frame is far away or
doesn't match. The limit can end a search before it reaches the
radius: see [the measurements](plans/00-design.md#time-and-memory).

| Field of the answer | |
|---|---|
| `solved` | Whether the frame has a solution. An answer with `true` has every field below it, and an answer with `false` has only the next two. |
| `reason` | Why there is no solution. |
| `limitReached` | Whether the time ran out before the search ended. The frame can still be within the radius. |
| `raDegrees`, `decDegrees` | The center of the frame, ICRS. |
| `scale` | The plate scale, in arcseconds per pixel. |
| `rotationDegrees` | The direction of the frame's y axis on the sky, from 0 up to 360: 0 is north, and 90 is east. |
| `parity` | `positive` when, with the y axis up, east is 90 degrees to the left of north, as the eye sees the sky. `negative` for a mirror image. |
| `matched` | How many stars of the frame are on a star of the catalog, 15 or more. |
| `logOdds` | The natural logarithm of how much better a real match explains the stars than chance does. The server accepts nothing under 20.7, or a billion to one. |

The rotation and the parity have the sign and the zero of astrometry.net's
"field rotation" and "field parity" for the same file.

## Development

`make test` runs the checks of the server and of the client. It downloads
the source of `celestial-solver` and patches it. For a `cargo` command of
your own, run `celestial-solver/fetch.sh` first.

MIT. See [LICENSE](LICENSE).
