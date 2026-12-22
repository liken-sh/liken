# sky

`sky` is a small server that answers questions about positions and times
in the sky. Where is this galaxy now, as my telescope sees it? When does
it clear the trees? When does tonight get dark, and where is the moon?

A program that has such questions runs `sky` beside it, in the same pod,
and asks over a Unix socket. The server computes facts. It keeps no
state, reads no clock, and reaches no network. What to do about a fact,
such as whether to open a dome, is up to the program that asked.

The calculations come from the [`celestial`](https://github.com/gaker/celestial)
crates by Greg Aker, which implement the IAU's models of the Earth's
motion. `sky` adds the questions that need a search: when something
rises, and when a night begins and ends. The tests compare its answers
with ERFA, astropy, and JPL's DE440s ephemeris, and
[the design](plans/00-design.md) has the errors that they found.

`observatory-operator` and `astrophotography-operator` are the programs
that `sky` is for. It has no manual, because nobody installs it by hand.

## Run it beside a program

The image `ghcr.io/liken-sh/sky` has one static program, and runs as the
user 65534. Declare it as a native sidecar, an init container with
`restartPolicy: Always`. The kubelet starts the program once the startup
probe passes, and restarts `sky` alone when it fails.

```yaml
spec:
  initContainers:
    - name: sky
      image: ghcr.io/liken-sh/sky:<version>
      restartPolicy: Always
      startupProbe:
        exec:
          command: ["/sky", "ready"]
        periodSeconds: 1
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: ["ALL"]
      volumeMounts:
        - name: sky
          mountPath: /run/sky
  containers:
    - name: operator
      volumeMounts:
        - name: sky
          mountPath: /run/sky
  volumes:
    - name: sky
      emptyDir: {}
```

The kubelet doesn't start the program while a native sidecar can't start,
such as when its image can't be pulled. A program that must run without
`sky`, as `observatory-operator` must to close a roof, declares `sky`
under `containers` instead, with no startup probe.

The kubelet can't send an HTTP probe to a Unix socket, so `sky ready`
asks the server and exits with 0 when it is ready. Both commands take
`--socket <path>`, and the default is `/run/sky/sky.sock`. Every user in
the pod can connect to the socket.

The server logs when it starts and when it fails, and nothing about the
questions. On SIGTERM it finishes the answers in progress, for up to 10
seconds. Its socket stays, and the next server replaces it.

It computes one answer for each CPU at once, and at least four. A question
whose client leaves before its turn is never computed. One that has
started is computed to its end, which can take seconds for the largest
`rise`.

## Ask from Go

The package `client` has a type for each question and answer:

```go
sky := client.New(client.Socket("/run/sky/sky.sock"))
night, err := sky.Night(ctx, client.NightQuestion{Time: time.Now(), Site: site})
```

An error with `client.ErrNoAnswer` in its chain means that the server
isn't there, or failed, or took longer than the context allows, or that its
answer has no value for a field. The same question can have an answer
later. A missing field means that the image and the client are of different
versions, so build an operator with the client of the `sky` release that it
runs. A `*client.RefusedError` means that the
question is wrong, and asking again doesn't help. A context that the
caller canceled gives the cause of the cancellation.

The package `client/clienttest` has a fake server for a test. It works in
a `testing/synctest` bubble, and its default answers are answers of the
real server.

## The questions

Each question is a `POST` with a JSON object to the path of its name, and
its answer is a JSON object. `GET /ready` answers `ready`.

Every question has these fields:

| Field | |
|---|---|
| `time` | An RFC 3339 time, from 1973-01-03 up to 2100-01-01. |
| `site.latitudeDegrees` | From -90 to 90, north is positive. |
| `site.longitudeDegrees` | From -180 to 180, east is positive. |
| `site.heightMeters` | From -1000 to 10000, above the WGS 84 ellipsoid. The default is 0. |

Every answer has these:

| Field | |
|---|---|
| `refractionIncluded` | Always `false`. See [Altitudes](#altitudes). |
| `earthOrientationExpired` | `true` when the time is after the end of the server's table. See [The Earth's orientation](#the-earths-orientation). |

All angles are in degrees. Every time in an answer is RFC 3339 in UTC, to
the whole second, and is the first second at which the new state is true.
A time that isn't there is `null`.

A question that is wrong gets the status 400 and one line of text that
names the field and its value, such as
`site.latitudeDegrees: 91 is not from -90 to 90`. It repeats at most 100
characters of a value. A field that the
question doesn't have is refused, so a misspelled `heightMeters` doesn't
quietly become 0. The other statuses are 404 for a question that doesn't
exist, 405 for a wrong method, 408 for a question that takes more than 5
seconds to arrive, 413 for one over 1 MiB, and 500 when the server failed,
which it also logs.

### `position`

Where a fixed position is.

| Field of the question | |
|---|---|
| `raDegrees`, `decDegrees` | The ICRS position. J2000 is within 0.02 arcseconds of it. |

| Field of the answer | |
|---|---|
| `raOfDateDegrees`, `decOfDateDegrees` | The apparent place at the true equator and equinox of the date. Divide the right ascension by 15 for INDI's `EQUATORIAL_EOD_COORD`, which is in hours. |
| `altitudeDegrees` | Above the mathematical horizon. |
| `azimuthDegrees` | From north through east. |

### `body`

Where the center of the sun, the moon, or a planet is.

| Field of the question | |
|---|---|
| `body` | `sun`, `moon`, `mercury`, `venus`, `mars`, `jupiter`, `saturn`, `uranus`, `neptune`, or `pluto`. |

The answer has the fields of `position`, and `distanceAu`, the distance
from the site in astronomical units. The place is as the site sees it, so
the moon is up to a degree from where the center of the Earth would see
it.

### `rise`

When fixed positions next rise and set against a horizon.

| Field of the question | |
|---|---|
| `positions` | From 1 to 1000 objects with `raDegrees` and `decDegrees`. |
| `spanHours` | How far ahead of `time` to look, from a second up to 48 hours. |
| `horizon` | Up to 4096 objects with `azimuthDegrees` and `altitudeDegrees`. With none, the horizon is flat at 0. |

The horizon is read as an `Observatory`'s is: straight lines between the
points in order of azimuth, around through north. Two points at one
azimuth are a wall.

| Field of the answer | |
|---|---|
| `targets[].above` | Whether the target is above the horizon at `time`. |
| `targets[].rises` | The first rise in the span. A target that is already up has to set first. |
| `targets[].sets` | The first set in the span. |

`targets` is in the order of `positions`. The server looks once a minute
and then finds the second, so it can miss a gap in the trees that a
target crosses in less than a minute.

### `night`

One night at a site. It has no fields of its own.

A day here goes from noon to noon, and noon is when the sun crosses the
site's meridian. Midnight is when the sun crosses the other half of it. So
every day has a midnight, also where the sun doesn't rise or set, and the
answer is about the hours around one midnight.

| Field of the answer | |
|---|---|
| `noonBefore`, `midnight`, `noonAfter` | The three moments. `noonAfter` is the `noonBefore` of the next night. |
| `start`, `end` | Sunset and sunrise. When the sun is still down at `noonBefore` or `noonAfter`, the night starts or ends at that noon. When the sun is up at midnight, both are `midnight`. |
| `sun` | The sun at `time`, with the fields of `body`. |
| `sun.lowest.time`, `sun.lowest.altitudeDegrees` | When the sun is lowest between the two noons, and how low. |
| `sun.horizon`, `sun.civil`, `sun.nautical`, `sun.astronomical` | The sun's center against -0.833, -6, -12, and -18 degrees. |
| `sun.<limit>.belowAtMidnight` | Whether the sun is below the limit at midnight. A night with `false` in `sun.astronomical` doesn't get astronomically dark. |
| `sun.<limit>.sets` | When the sun goes below the limit, the last time before midnight. `null` when it is below from `noonBefore`, or isn't below at midnight. |
| `sun.<limit>.rises` | When the sun comes back to the limit, the first time after midnight. `null` when it is below up to `noonAfter`, or isn't below at midnight. |
| `moon` | The moon at `time`, with the fields of `body`. |
| `moon.illuminatedFraction` | How much of the disk is lit, from 0 to 1. |
| `moon.waxing` | Whether that is growing. |
| `moon.aboveAtStart` | Whether the moon's center is above 0 degrees at `start`. |
| `moon.rises`, `moon.sets` | Its first rise and first set from `start` to `end`. |

**Sunset and sunrise** are those of an almanac: the upper edge of the sun
is on the horizon in a standard refraction, and its center is then at
-0.833 degrees. This is the one place where `sky` counts refraction. It
decides `sun.horizon`, `start`, and `end`, and so which night you get. The
altitude of the sun in the same answer has no refraction.

**Which night.** When the sun is up at `time`, the answer is the coming
night. In the evening's twilight, before or after midnight, and in the
morning's twilight, it is the night that `time` is in. At
`sun.horizon.rises` it is the next one. A night without that rise, because
the sun stays up or stays down, lasts until `noonAfter`. A client that asks
again at each `noonAfter` gets every night once.

**When does the night end?** That depends on what you do with it, so it is
your rule. For example, imaging ends at the first rise through -18
degrees, or through the darkest limit that the sun is below at midnight:

1. Take the first of `sun.astronomical.rises`, `sun.nautical.rises`,
   `sun.civil.rises`, and `sun.horizon.rises` that isn't `null`. If all of
   them are, take `noonAfter`. The sun then stays up or stays down.
2. If that moment is not after `time`, this night is over for you, though
   the sun isn't up yet. Ask again with `noonAfter` as the `time`, and do
   step 1 with that answer.

Within about a degree of a pole, the season moves the sun more in a day
than the Earth's rotation does. The sun can then come up through a limit
before midnight. That limit has `belowAtMidnight` as `false`, and
`sun.lowest.time` can be one of the noons.

## Altitudes

No altitude includes refraction, the bending of light by the air. Only the
sunset and the sunrise of a [`night`](#night) take it into account.
Refraction lifts a star by about 0.6 degrees at the horizon and by 0.02
degrees at 45. It depends on the pressure and the temperature, which `sky` doesn't
know. A mount that corrects for refraction does it itself, and would
correct twice if the position it gets had it too.

## The Earth's orientation

The Earth's rotation is slightly irregular, and the IERS publishes how far
it is from a steady clock, as UT1-UTC. The image has a table with a
forecast of about a year. The first line of the log says when it ends.

After the end, answers continue with UT1-UTC as 0, and
`earthOrientationExpired` is `true`. UTC is kept within 0.9 seconds of
UT1, so an altitude or an azimuth can then be wrong by up to 13.5
arcseconds, and a time by about a second. A newer image has a newer table.

## Development

`make test` runs the checks of the server and of the client. The design
and its measurements are in [plans](plans/README.md).

MIT. See [LICENSE](LICENSE).
