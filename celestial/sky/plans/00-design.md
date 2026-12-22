# The sky design

Proposed and built on 2026-12-22, as the `sky` part of
[plan 12 of `astrophotography-operator`](../../../astrophotography-operator/plans/completed/12-the-sky-and-the-solver-come-from-celestial.md).
That plan has the alternatives that we set aside. No operator runs `sky` yet.

## The problem

`observatory-operator` and `astrophotography-operator` each compute a
little astronomy with formulas of their own. The next plans need the sun,
the moon, the planets, and forecasts, and getting those right takes a
library that is tested against the references of the field. `celestial` is
one, in Rust, and the operators are in Go.

## The design

A Rust server links the
[`celestial`](https://github.com/gaker/celestial) crates and answers
questions over HTTP with JSON on a Unix socket. It runs as a native
sidecar in the pod of the operator that asks. The [README](../README.md)
documents the questions, and a Go client and a fake for tests are in
`client/`.

- **The server keeps no state and reads no clock.** The client sends the
  time. So an answer can be saved and compared, and a client's test has
  the same sky every day.
- **`sky` has the searches that the crates don't.** The crates give the
  place of a body at a moment. `src/track.rs` samples the sun or the moon
  every hour and interpolates between the samples, because the place of
  the moon from the full series costs too much for every look of a
  search. The Earth's rotation is computed exactly at each look.
- **A day goes from noon to noon by the sun, and its night is around the
  midnight between them.** The usual definitions of a night start from a
  sunset, and at 70 degrees north there are weeks without one. The sun
  crosses the meridian every day at every latitude except the poles, and
  even there the formula gives a moment each 24 hours. So every day has
  exactly one night, and a client can walk from one to the next.
- **The answer has the facts, and the client has the rule for the end of
  a night.** `dawn.go` in `observatory-operator` ends a night at the first
  dawn after solar midnight, from the darkest one, or else at the noon.
  Each rise in an answer is therefore the first one after midnight, and
  the answer has both noons. A test applies that rule to the answers
  through a year.
- **Sunset is an almanac's**, with the sun's center at -0.833 degrees. A
  person compares it with an almanac, and `dawn.go` has the same number.
- **No altitude includes refraction.** `observatory-operator` and
  `astrophotography-operator` compare altitudes without it today, and no
  resource says what the pressure and the temperature are. The mount
  corrects for refraction, if it does.
- **The program is static, on `scratch`.** It links glibc from the `rust`
  image, so the build downloads nothing more. The image has glibc's
  notice and the version of its package.

## What the tests found

`tests/reference.rs` compares the answers with values from ERFA 2.0.1.5,
astropy 8.0.3, and DE440s, at 8 sites from -75.1 to 69.35 degrees and dates
from 2026 to 2032. The nights add sites at 66, 89.5, and -89.99 degrees.
These are the largest errors with release 0.5.0 of the crates, on
2026-12-22:

| What | Largest error |
|---|---|
| A fixed position, from -89.6 to 89.6 degrees of declination | 0.0003″ |
| The sun | 0.009″ |
| The moon, also during two solar eclipses | 0.027″ |
| Mercury, Venus, Mars, Jupiter, Saturn | 0.04″ |
| Those planets within 10 degrees of the sun | 0.20″ |
| Uranus, Neptune, Pluto | 0.54″, 0.13″, 1.5″ |
| A distance, except Pluto's | 0.8 millionths |
| The lit fraction of the moon | 0.00005 |
| A rise or a set of a star | 2 s, for a star near a pole |
| A noon, a midnight, a sunset, a sunrise, or a twilight | 1 s |
| The end of a night by the rule of `dawn.go`, through a year at 70, 80, 89.99, and -75 degrees | 0 s |
| The moment the sun is lowest | 3 s |
| A rise or a set of the moon | 1 s |

Near the sun, the crates bend the light of a planet by as much as a
star's. The light of a planet behind the sun starts closer to it and bends
less. The error is far below the pointing error of a mount, so `sky` leaves
it in.

The table of `celestial-eop-data` 0.1.40 ends at 2027-12-24T00:00Z. After
that, the error of taking UT1-UTC as 0 is at most 0.9 seconds of the
Earth's rotation, or 13.5″.

The image is 12 MB, and the program in it 9.5 MB. On a laptop that was
running many other builds, with a load average over 100, the image's
program used 54 ms of CPU to start, answer that it was ready, and stop.
Each later answer used 1 ms for a position, 5 ms for a planet, and 226 ms
for a night. It used 17 MB of memory after a `rise` of 1000 targets
against a horizon of 4096 points over 48 hours, which took 3 s of elapsed
time. The machine wasn't idle for any of these measurements.
