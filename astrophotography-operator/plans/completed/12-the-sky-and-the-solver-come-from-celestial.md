# 12, The sky and the solver come from celestial

Proposed on 2026-11-24, and revised on 2026-12-22 after a review
measured release 0.5.0 of `celestial`. Built on 2026-12-22: the three
components, `sky` in both operators, `plate-solver` in the worker's and
the solver's pods, and the `astrometry` component's removal. The two
drills under [Proof](#proof) have not run. What [plan
11](../11-the-scheduler-chooses-by-the-sun-the-moon-and-the-work-left.md)
and [plan 10](../10-planetary-and-solar-imaging.md) need of `sky` stays in
those plans.

On 2027-01-02, [plan 15](15-the-solver-and-the-outbox-in-rust.md)
reversed one decision of this plan: the worker and the solver moved from
the Go binary to a Rust program, and the worker became `outbox`. The Go
client of `plate-solver` is now a Rust one.

## The problem

The operator's astronomy is code of its own, and the plans that are
not built yet need more of it than `sky/` has.

- **`sky/` knows only the stars.** It converts J2000 to the equator and
  equinox of date, and finds altitude, azimuth, and the next rise. On
  2026-12-22 it was within 22 arcseconds of ERFA, the IAU's reference
  library, at 81,000 points before refraction. Most of that is
  aberration, which cancels in centering. That is enough for a slew
  and for a horizon.
- **The plans need the sun, the moon, and the planets.** [Plan
  11](../11-the-scheduler-chooses-by-the-sun-the-moon-and-the-work-left.md)
  needs darkness, the moon's position and phase, and forecasts of rise
  and set. [Plan 09](../09-a-targets-position-by-name.md) resolves names
  such as `moon` and `jupiter`, and [plan
  10](../10-planetary-and-solar-imaging.md) images them.
- **Each operator computes its own sun.** `observatory-operator` finds
  dawn in `dawn.go`, with a formula of its own.
- **A solver needs index files that a person chooses and copies.**
  astrometry.net's index files each cover one range of quad sizes. So
  the [solver guide](../../docs/content/docs/guides/set-up-a-solver.md)
  has the reader work out the plate scale, choose a series, download
  its files, and copy them into a `PersistentVolumeClaim` by hand.

## The design

[`celestial`](https://github.com/gaker/celestial) is a set of Rust
crates by Greg Aker, licensed MIT OR Apache-2.0. The time, coordinate,
and ephemeris crates answer questions about the sky.
`celestial-solver` finds the stars of a frame and plate-solves them
against a catalog of Gaia stars.

### Three components

The calculations are small and the solver needs gigabytes of stars, so
they are separate components, and the stars are a third. The three are
in one directory, `celestial/`, because all of them wrap the same
crates and move to a new release together:

- **`celestial/sky/`** is a Rust server that answers questions about
  positions and time. It has no data beyond the tables of its crates.
  In a trial on a laptop on 2026-12-22, a server like it answered its
  first question 11 to 13 ms after it started, answered each later one
  in 0.2 ms, and used 12 MB of memory.
- **`celestial/plate-solver/`** is a Rust server that finds the stars of
  a frame, and solves a list of stars against a catalog that it maps
  into memory.
- **`celestial/star-catalog/`** builds images that contain a catalog and
  no program.

Both servers speak HTTP with JSON on a Unix socket, and on nothing
else. A pod that has a question runs the server as a native sidecar, an
init container with `restartPolicy: Always`, and shares the socket's
directory with it in an `emptyDir`:

| Pod | Sidecar | What it asks |
|---|---|---|
| `observatory-operator` | `sky` | When does this night end? |
| `astrophotography-operator` | `sky` | Where is this target now, when does it rise, how dark is it, where is the moon? |
| The worker beside an outbox | `plate-solver` | Which stars are in this frame, and how wide are they? |
| The solver of a `Solver` | `plate-solver`, with the catalog | Where does this list of stars point? |

The kubelet starts a native sidecar before the pod's other containers,
and restarts it alone when it fails. A socket in an `emptyDir` needs no
`Service`, no `NetworkPolicy`, and no certificate.

The Go programs stay the ones that decide. The servers compute facts
and keep no state. The Go operators keep the reservations, INDI, PHD2,
the conditions, and the choice of a target. The worker and the solver
stay modes of the Go binary, with the HTTP API that the operator calls
today. Each asks its sidecar in place of running `solve-field` and
`astrometry-engine`.

Each server's component has a Go package, `client/`, with the types of
the requests and the client, and a fake for tests beside it. The fake
is served over an in-memory connection, because a real socket stops the
clock of a `synctest` bubble. The Rust tests write the answers that the
fake gives, so the fake can't disagree with the server.

### The questions

`sky` answers these:

- **`position`**: an ICRS position, a site, and a time. The answer has
  the position of date for INDI's `EQUATORIAL_EOD_COORD`, and the
  altitude and azimuth, without refraction. A mount that corrects for
  refraction does it itself.
- **`rise`**: a set of positions, a site, a horizon profile, and a
  span. The answer has each target's next rise and set against the
  profile.
- **`night`**: a site and a time. The answer has the noon before, the
  noon after, the sun's crossings of the horizon and of 6, 12, and 18
  degrees below it, the moment the sun is lowest, and the moon's rise, set, position, and phase. A night at
  a high latitude that never gets astronomically dark says so.
- **`body`**: a body's IAU name, a site, and a time. The answer is the
  same as for `position`, with the distance.

`plate-solver` answers these:

- **`stars`**: the path of a frame. The answer is the list of stars,
  their fluxes, the frame's size, and the median FWHM.
- **`solve`**: a list of stars, a position hint, a range of plate
  scales, and the time of the exposure. The answer is the center, the
  scale, the rotation, and the parity, or that nothing matched.

`observatory-operator`'s `dawn.go` keeps its rule for which moment ends
a night, and takes the sun's crossings from `night`.

When `sky` doesn't answer, `astrophotography-operator` doesn't slew, and
says so in the target's condition. `observatory-operator` treats dawn
as unknown: it keeps a `SetUp` that hasn't expired, and never opens or
closes anything for that reason alone.

### The catalog is a data-only image

`celestial-solver` matches stars against a memory-mapped catalog. The
component `celestial/star-catalog/` publishes that catalog as images
that contain the catalog file and its license, and no program. They are
a separate distribution from the software, with their own versions:

| Image | Size on 2026-12-22 | For |
|---|---|---|
| `star-catalog-small` | 276 MB | A field of a degree or more |
| `star-catalog-standard` | 2.2 GB | A field of 20 arcminutes or more |
| `star-catalog-full` | 6.2 GB | Upstream recommends it for narrower and crowded fields. It solved no more of the test fields, which had few of those |

- A `Solver` names one in `spec.catalog.image`, and the solver's pod
  mounts it as an image volume. The kubelet pulls it once for each node
  and garbage-collects it like any other image. `spec.indexFiles`,
  `status.indexes`, and `status.series` go.
- **The license is CC BY-NC 3.0 IGO.** ESA publishes Gaia's data under
  it, so the catalog can't be used commercially without ESA's
  permission, unlike the software. Each image has the
  `org.opencontainers.image.licenses` label, the license's URI, the
  credit lines `Credit: ESA, Gaia DPAC` and `Credit: ESA`, and a note
  that the data was reduced and reformatted. The manual says the same
  where a person chooses a catalog. No image of the software contains
  the catalog.
- **The manual says how to build one**, so a person never depends on
  the images that we publish. If ESA asks us to stop, the instructions
  remain.
- The images are built from the files that Greg Aker publishes. The
  build pins the SHA-256 of each one. A build from Gaia's own files
  downloads 609 GB, by upstream's figures.

### A blind solve goes away

`celestial-solver` needs a position to start from. So
`spec.search.blind` goes, and the last radius of `spec.search.radii`
is the widest search. A mount that is lost by more than that needs a
person. The hint is the target's own position after a slew, so in
practice a blind solve covers only a mount that was never aligned.

### astrometry.net retires when celestial solves as many frames

On real survey plates on 2026-12-22, with a hint 1 degree off:

| Field | `celestial-solver` | astrometry.net |
|---|---|---|
| 20 arcminutes, 18 plates | 14 solved, 0.45 s median | 17 solved, 1.4 to 2.8 s |
| 100 arcminutes, 6 plates | 6 solved, 0.15 s | 5 solved, 1.9 s |
| Later on 2026-12-22, `plate-solver` on 44 plates | 42 solved | 39 solved |

It gave no wrong answer. It failed on M42 and on three crowded fields
in the Milky Way, which are fields that people image. `plate-solver/`
has these plates' star lists as a test, and the `astrometry` component and its
image are deleted in the commit after the one in which
`celestial-solver` solves at least as many of them.

## Work with upstream

One person writes `celestial`, and this work has to stay pleasant for
him. Each gap goes upstream as a small pull request with tests that
follow the repository's `CLAUDE.md`, one at a time, and we open no
issue that asks him to build something. Until he merges one, the code
is in our own components, or in a patch that the build applies to the
pinned crate, so the work here never waits on a review there.

| Gap of 2026-11-24 or later | On 2026-12-22 |
|---|---|
| Pinnable releases | Closed: 0.2.0 to 0.5.0 are on crates.io |
| ICRS to observed altitude and azimuth | Closed in 0.2.0, within 0.0007 arcseconds of ERFA |
| The equator and equinox of date | Ours: the crates have the equation of the origins, and it takes ten lines |
| The apparent place of a body | Ours: about thirty lines, with the light time from the site |
| Rise, set, twilight, and phase | Ours |
| Positions after the Earth orientation data ends, 2027-12-24T00:00Z in 0.1.40 | Ours: UT1-UTC of 0, at most 13.5 arcseconds of error, and the answer says so |
| Solving from a list of stars | Upstream first: `match_field` is private to the crate |
| Crowded fields and bright nebulae | Upstream |
| The width of a star (FWHM) | Upstream, for autofocus and grading too |

## Set aside

- **Port more of Meeus.** Plans 09 to 11 would add the sun, the moon,
  and the planets to `sky/`, and we would own that code. Somebody else
  has written and tested it.
- **WebAssembly in the Go process.** The review compiled the crates to
  WebAssembly and ran them through wazero, with results identical to
  native code. The maintainer prefers a process with a socket between
  them, and the solver needs a native process in any case.
- **`astrophotography-operator` in Rust.** It would also need Rust
  versions of the INDI and PHD2 clients, their fakes, the API types,
  and the guards of every watch.
- **The sky as its own `Deployment` and `Service`.** It adds a network
  hop and a `NetworkPolicy` for answers that a process in the pod can
  give, and one more thing that can be down on a clear night.
- **One component for the calculations and the solver.** The first
  draft of this revision had one server and one image. The two change
  for different reasons, and `observatory-operator` has no use for a
  solver.
- **The solver in the worker's pod.** The frame would never leave the
  node and no star list would be needed. But each machine at a pier
  would have to store the catalog, and those are often the smallest
  machines.

## Proof

- **Positions against ERFA and astropy.** The Rust tests compare each
  answer with values that `pyerfa` and `astropy` computed, saved in
  `testdata/`, over a grid of sites, dates, and declinations. The same
  tests gate each new release of the crates.
- **The solver**, on star lists from the survey plates above, and on
  synthetic fields with false and missing stars.
- **A drill on the `lab` fleet** runs a whole session on the simulators
  with the `small` catalog as an image volume.
- **A drill on `liken-1`** mounts the `standard` catalog and solves real
  centering frames. On 2026-11-24, a pod there, at k3s `v1.37.2+k3s1`,
  mounted `quay.io/crio/artifact:v2` as an image volume. A layer of
  gigabytes is not proved.
