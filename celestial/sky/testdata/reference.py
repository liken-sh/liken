# /// script
# requires-python = ">=3.13"
# dependencies = [
#   "astropy==8.0.3",
#   "astropy-iers-data==0.2026.12.21.0.35.56",
#   "jplephem==2.24",
#   "numpy==2.5.5",
#   "pyerfa==2.0.1.5",
# ]
# ///
"""Computes the reference values that sky's tests compare with.

    uv run celestial/sky/testdata/reference.py

writes positions.csv, bodies.csv, rises.csv, nights.csv, and dawns.csv
beside this file, or only the ones that you name, as in
`reference.py nights`. The first run downloads JPL's DE440s ephemeris,
32 MB. The tests read only the files.

Nothing here comes from the celestial crates. The places come from ERFA,
the bodies from DE440s, and the nights from astropy, which finds the sun
and the moon through its own chain.

Each row has the UT1-UTC and the pole that its reference was computed with,
and the test gives sky the same ones. So a new forecast of the Earth's
orientation in either library doesn't look like an error. After the end of
the forecast that astropy-iers-data has, a row has zeros.
"""

import csv
import functools
import itertools
import pathlib
import sys
import warnings

import astropy.units as u
import erfa
import numpy as np
from astropy.coordinates import (
    AltAz,
    EarthLocation,
    get_body,
    get_body_barycentric,
    get_body_barycentric_posvel,
    solar_system_ephemeris,
)
from astropy.time import Time
from astropy.utils import iers

warnings.simplefilter("ignore")
iers.conf.auto_download = False
iers.conf.iers_degraded_accuracy = "ignore"
solar_system_ephemeris.set("de440s")

HERE = pathlib.Path(__file__).parent
ARCSECOND = np.pi / 180 / 3600
LIGHT = 173.1446326742403  # au a day

# Latitude, longitude, and height. Each is a published observatory or a
# round number. The one at 50 degrees north is on the date line.
SITES = [
    (-75.1, 123.35, 3233.0),
    (-43.99, 170.46, 1030.0),
    (-30.24, -70.74, 2700.0),
    (0.0, 37.0, 1800.0),
    (19.8207, -155.4681, 4205.0),
    (43.9317, 5.7133, 650.0),
    (50.0, 180.0, 0.0),
    (69.3493, 20.3647, 0.0),
]


def orientation(times):
    """UT1-UTC in seconds, and the pole in arcseconds."""
    table = iers.IERS_Auto.open()
    known = times.mjd < table["MJD"][-1].to_value(u.d)
    ut1, x, y = np.zeros((3, len(times)))
    ut1[known] = table.ut1_utc(times[known]).to_value(u.s)
    pole = table.pm_xy(times[known])
    x[known], y[known] = (p.to_value(u.arcsec) for p in pole)
    # sky's table has seven decimals.
    return (np.round(v, 7) for v in (ut1, x, y))


def moments(first, last, count):
    """Times spread over the years, at every hour of the day."""
    days = np.linspace(Time(first).mjd, Time(last).mjd, count)
    return Time(np.round(days * 86400) / 86400, format="mjd", scale="utc")


def star_context(times, sites, ut1, x, y):
    """ERFA's star-independent parameters for a site, with no refraction."""
    lat, lon, height = sites.T
    context, origins = erfa.apco13(
        times.jd1, times.jd2, ut1, np.radians(lon), np.radians(lat), height,
        x * ARCSECOND, y * ARCSECOND, 0, 0, 0, 0.55,
    )
    return context, origins


def degrees(*angles):
    return (np.degrees(a) for a in angles)


def write(name, header, rows):
    with open(HERE / name, "w", newline="") as file:
        out = csv.writer(file, lineterminator="\n")
        out.writerow(header)
        out.writerows(rows)
    print(name, len(rows), "rows")


GIVEN = ["time", "latitude", "longitude", "height", "ut1_utc", "pole_x", "pole_y"]


def given(times, sites, ut1, x, y):
    return zip(times.utc.isot, *sites.T, ut1, x, y)


def zulu(rows):
    return [[f"{r[0][0][:19]}Z", *map(float, r[0][1:]), *r[1:]] for r in rows]


def positions():
    ras = [0.3, 77.0, 161.0, 266.4]
    decs = [-89.6, -60.0, -29.0, -5.4, 0.0, 22.0, 45.0, 70.0, 89.6]
    times = moments("2026-01-01", "2032-12-31", 9)
    grid = np.array(list(itertools.product(range(len(times)), range(len(SITES)), ras, decs)))
    times, sites = times[grid[:, 0].astype(int)], np.array(SITES)[grid[:, 1].astype(int)]
    ra, dec = grid[:, 2], grid[:, 3]
    ut1, x, y = orientation(times)
    context, origins = star_context(times, sites, ut1, x, y)
    cirs = erfa.atciq(np.radians(ra), np.radians(dec), 0, 0, 0, 0, context)
    azimuth, zenith, *_ = erfa.atioq(*cirs, context)
    of_date = degrees(erfa.anp(cirs[0] - origins), cirs[1], np.pi / 2 - zenith, azimuth)
    answers = zip(ra.tolist(), dec.tolist(), *(a.round(8).tolist() for a in of_date))
    rows = zip(given(times, sites, ut1, x, y), answers)
    write("positions.csv", [*GIVEN, "ra", "dec", "ra_of_date", "dec_of_date", "altitude", "azimuth"],
          [[*zulu([(g,)])[0], *a] for g, a in rows])


def body_direction(name, times, context):
    """The direction and the distance of a body from a site, through ERFA's
    chain: the light time from the site, the light's bending for a source at
    a finite distance, the aberration, and the precession and nutation."""
    def barycentric(name, at):
        return get_body_barycentric(name, at).xyz.to_value(u.au).T

    observer, delay = context["eb"], np.zeros(len(times))
    for _ in range(4):
        offset = barycentric(name, times - delay * u.day) - observer
        distance = np.linalg.norm(offset, axis=1)
        delay = distance / LIGHT
    direction = offset / distance[:, None]
    if name != "sun":
        from_sun = barycentric(name, times - delay * u.day) - barycentric("sun", times)
        from_sun /= np.linalg.norm(from_sun, axis=1)[:, None]
        limit = 1e-6 / np.maximum(context["em"] ** 2, 1)
        direction = erfa.ld(1.0, direction, from_sun, context["eh"], context["em"], limit)
    direction = erfa.ab(direction, context["v"], context["em"], context["bm1"])
    ra, dec = erfa.c2s(erfa.rxp(context["bpn"], direction))
    return erfa.anp(ra), dec, distance


def with_jpl_earth(times, sites, ut1, x, y):
    """The parameters with the Earth from DE440s. eraApco13 uses ERFA's own
    series, which is off by up to 13 km, and near the moon that shows."""
    context, origins = star_context(times, sites, ut1, x, y)
    position, velocity = get_body_barycentric_posvel("earth", times)
    sun = get_body_barycentric("sun", times).xyz.to_value(u.au).T
    earth = np.empty(len(times), dtype=erfa.dt_pv)
    earth["p"] = position.xyz.to_value(u.au).T
    earth["v"] = velocity.xyz.to_value(u.au / u.d).T
    tt = times.tt.jd1, times.tt.jd2
    x_cip, y_cip = erfa.bpn2xy(erfa.pnm06a(*tt))
    lat, lon, height = sites.T
    context = erfa.apco(
        *tt, earth, earth["p"] - sun, x_cip, y_cip, erfa.s06(*tt, x_cip, y_cip),
        erfa.era00(*erfa.utcut1(times.utc.jd1, times.utc.jd2, ut1)),
        np.radians(lon), np.radians(lat), height, x * ARCSECOND, y * ARCSECOND,
        erfa.sp00(*tt), 0, 0,
    )
    return context, origins


def bodies():
    names = ["sun", "moon", "mercury", "venus", "mars", "jupiter", "saturn", "uranus", "neptune", "pluto"]
    spread = moments("2026-01-01", "2032-12-31", 15)
    # The solar eclipses of 2026-08-12 and 2027-08-02, when the moon is
    # within a degree of the sun.
    times = Time([*spread.isot, "2026-08-12T17:46:00", "2027-08-02T10:07:00"], scale="utc")
    grid = np.array(list(itertools.product(range(len(times)), range(len(SITES)))))
    times, sites = times[grid[:, 0]], np.array(SITES)[grid[:, 1]]
    ut1, x, y = orientation(times)
    context, origins = with_jpl_earth(times, sites, ut1, x, y)
    sun, moon = get_body("sun", times), get_body("moon", times)
    apart = sun.separation(moon).rad
    phase = np.arctan2(sun.distance.au * np.sin(apart), moon.distance.au - sun.distance.au * np.cos(apart))
    lit = (1 + np.cos(phase)) / 2
    ecliptic = [b.transform_to("geocentrictrueecliptic").lon.deg for b in (sun, moon)]
    waxing = (ecliptic[1] - ecliptic[0]) % 360 < 180
    rows = []
    for name in names:
        ra, dec, distance = body_direction(name, times, context)
        azimuth, zenith, *_ = erfa.atioq(ra, dec, context)
        of_date = degrees(erfa.anp(ra - origins), dec, np.pi / 2 - zenith, azimuth)
        answers = zip(*(a.round(8).tolist() for a in of_date), distance.round(11).tolist())
        extra = zip(lit.round(7).tolist(), waxing.astype(int).tolist())
        for g, a, e in zip(given(times, sites, ut1, x, y), answers, extra):
            rows.append([*zulu([(g,)])[0], name, *a, *(e if name == "moon" else ("", ""))])
    write("bodies.csv", [*GIVEN, "body", "ra_of_date", "dec_of_date", "altitude", "azimuth",
                         "distance", "illuminated", "waxing"], rows)


class Path:
    """The altitude and the hour angle of a body at a site, from astropy."""

    def __init__(self, name, site, ut1):
        self.name, self.ut1, self.site = name, ut1, site
        self.location = EarthLocation.from_geodetic(site[1], site[0], site[2])

    def seen(self, seconds):
        times = Time(np.atleast_1d(seconds).astype(float), format="unix", scale="utc")
        times.delta_ut1_utc = self.ut1
        frame = AltAz(obstime=times, location=self.location, pressure=0 * u.hPa)
        return get_body(self.name, times, self.location).transform_to(frame)

    def altitude(self, seconds):
        return self.seen(seconds).alt.deg

    def hour_angle(self, seconds):
        """How far the body is past the meridian, in radians."""
        seen, latitude = self.seen(seconds), np.radians(self.site[0])
        up, east = np.sin(seen.alt.rad), np.cos(seen.alt.rad) * np.sin(seen.az.rad)
        north = np.cos(seen.alt.rad) * np.cos(seen.az.rad)
        return np.arctan2(-east, up * np.cos(latitude) - north * np.sin(latitude))

    @functools.cache
    def noon(self, day):
        """The second closest to where the hour angle goes through zero, on
        a day by the site's clock."""
        return self.meridian(day * 86400 + 43200, 0)

    @functools.cache
    def midnight(self, day):
        """The same for half a turn, in the night after that noon."""
        return self.meridian(day * 86400 + 86400, np.pi)

    def meridian(self, clock, angle):
        around, step = clock - int(self.site[1] * 240), 1200
        for finer in (40, 1):
            seconds = np.arange(around - step, around + step + 1, finer)
            past = np.angle(np.exp(1j * (self.hour_angle(seconds) - angle)))
            around, step = int(seconds[np.abs(past).argmin()]), finer
        return around


def looks_at(altitude, start, end, step=240):
    """The altitude at every few minutes from the start to the end."""
    looks = np.append(np.arange(start, end, step), end)
    return looks, altitude(looks)


def flips(altitude, looks, altitudes, limit):
    """Each second at which an altitude goes to a limit or over it, or back
    under it, as (second, up)."""
    up = altitudes >= limit
    found = []
    for i in np.flatnonzero(up[1:] != up[:-1]):
        fine = np.arange(looks[i], looks[i + 1] + 1)
        over = altitude(fine) >= limit
        found.append((int(fine[np.flatnonzero(over != up[i])[0]]), bool(up[i + 1])))
    return bool(up[0]), found


# The center of the sun is at -0.833 degrees when its upper edge is on the
# horizon in the standard refraction of an almanac.
LIMITS = (-0.833, -6, -12, -18)


def night_of(day, sun):
    before, after = sun.noon(day), sun.noon(day + 1)
    midnight = sun.midnight(day)
    looks = looks_at(sun.altitude, before, after)
    around = looks[0][looks[1].argmin()]
    fine = np.arange(max(before, around - 240), min(after, around + 240) + 1)
    altitudes = sun.altitude(fine)
    lowest, depth = int(fine[altitudes.argmin()]), altitudes.min()
    crossings = []
    for limit in LIMITS:
        found = flips(sun.altitude, *looks, limit)[1] if sun.altitude(midnight)[0] < limit else []
        sets = [s for s, up in found if not up and s <= midnight]
        rises = [s for s, up in found if up and s > midnight]
        crossings += [sets[-1] if sets else None, rises[0] if rises else None]
    if sun.altitude(midnight)[0] < LIMITS[0]:
        start, end = crossings[0] or before, crossings[1] or after
    else:
        start = end = midnight
    # Until this second, a question gets this night and not the next one.
    until = crossings[1] or after
    return until, (before, midnight, after, start, end, lowest), depth, crossings


def text(second):
    return "" if second is None else Time(second, format="unix").isot[:19] + "Z"


def nights():
    """The sites and the poles, through the seasons, at moments in the day,
    in both twilights, and on both sides of midnight."""
    sites = [*SITES, (89.5, 0.0, 0.0), (-89.99, 0.0, 2835.0), (66.0, 0.0, 0.0)]
    rows = []
    hours = itertools.cycle([0, 5, 9, 14, 17, 20, 23])
    days = [Time(d) for d in ("2026-03-20", "2026-06-21", "2026-08-05", "2026-09-23", "2026-12-21",
                              "2028-02-29", "2030-11-19", "2032-05-14")]
    for site, date in itertools.product(sites, days):
        asked = int(date.unix) + next(hours) * 3600 + 1234
        times = Time([asked], format="unix", scale="utc")
        ut1, x, y = (float(v[0]) for v in orientation(times))
        sun, moon = Path("sun", site, ut1), Path("moon", site, ut1)
        day = (asked - 43200 + int(site[1] * 240)) // 86400
        while asked < sun.noon(day):
            day -= 1
        while asked >= sun.noon(day + 1):
            day += 1
        found = night_of(day, sun)
        if asked >= found[0]:
            found = night_of(day + 1, sun)
        _, moments, depth, limits = found
        start, end = moments[3:5]
        above, crossings = flips(moon.altitude, *looks_at(moon.altitude, start, end), 0)
        rises = next((s for s, up in crossings if up), None)
        sets = next((s for s, up in crossings if not up), None)
        rows.append([text(asked), *site, ut1, x, y, *map(text, moments),
                     round(float(depth), 7), *map(text, limits), int(above), text(rises), text(sets)])
    header = ["noon_before", "midnight", "noon_after", "start", "end", "lowest", "lowest_altitude"]
    header += [f"{n}_{w}" for n in ("horizon", "civil", "nautical", "astronomical") for w in ("sets", "rises")]
    write("nights.csv", [*GIVEN, *header, "moon_above", "moon_rises", "moon_sets"], rows)


def dawn_of_each_night(site, first, count):
    """When each night ends by the rule of observatory-operator/dawn.go: at
    the first of the limits, from the darkest one, that the sun is under at
    solar midnight and over at the noon after, or else at that noon. Every
    night is computed at once, with the UT1-UTC of its own day."""
    clock = first + np.arange(count) * 86400 + 86400 - int(site[1] * 240)
    ut1, x, y = orientation(Time(clock.astype(float), format="unix", scale="utc"))
    sun = Path("sun", site, ut1)

    def meridian(seconds, angle):
        for _ in range(3):
            past = np.angle(np.exp(1j * (sun.hour_angle(seconds) - angle)))
            seconds = seconds - past / (2 * np.pi) * 86400
        return np.round(seconds).astype(int)

    midnight, noon = meridian(clock, np.pi), meridian(clock + 43200, 0)
    ends, found = noon.copy(), np.zeros(count, bool)
    at_midnight, at_noon = sun.altitude(midnight), sun.altitude(noon)
    for limit in reversed(LIMITS):
        rises = (at_midnight < limit) & (at_noon >= limit) & ~found
        below, above = midnight.copy(), noon.copy()
        while (above - below).max() > 1:
            middle = (below + above) // 2
            over = sun.altitude(middle) >= limit
            below, above = np.where(over, below, middle), np.where(over, middle, above)
        ends[rises] = above[rises]
        found |= rises
    return ends, ut1, x, y


def dawns():
    """The end of the night after moments through a year. Near the pole, the
    days on which the sun comes up through each limit are all there."""
    first, rows = int(Time("2026-12-01").unix), []
    for site in [(70.0, 25.0, 0.0), (80.0, -60.0, 0.0), (89.99, 100.0, 0.0), (-75.0, 0.0, 30.0)]:
        ends, ut1, x, y = dawn_of_each_night(site, first, 370)
        spring = range(50, 112) if site[0] > 89 else ()
        for n, day in enumerate(sorted({*range(1, 366, 5), *spring})):
            asked = first + day * 86400 + (n * 5 % 24) * 3600 + 1234
            night = int(np.flatnonzero(ends > asked)[0])
            rows.append([text(asked), *site, *(float(v[night]) for v in (ut1, x, y)), text(ends[night])])
    write("dawns.csv", [*GIVEN, "dawn"], rows)


# A treeline with a wall and a gap, as azimuth and altitude. rises.csv names
# it "trees", and the test has the same points.
TREES = [(0, 12), (60, 25), (110, 8), (110, 40), (150, 40), (150, 5), (200, 15), (290, 30), (330, 10)]


def treeline(azimuth):
    azimuths, altitudes = np.array(TREES, dtype=float).T
    ends = np.concatenate([[azimuths[-1] - 360], azimuths, [azimuths[0] + 360]])
    return np.interp(azimuth, ends, np.concatenate([[altitudes[-1]], altitudes, [altitudes[0]]]))


def rises():
    rows = []
    stars = [(10.0, -89.6), (83.8, -5.4), (161.0, 35.0), (266.4, -29.0), (314.7, 44.3), (200.0, 70.0), (120.0, 89.6)]
    for (i, site), star, horizon in itertools.product(enumerate(SITES), enumerate(stars), ("flat", "trees")):
        date = moments("2026-01-01", "2032-12-31", len(SITES) * len(stars))[i * len(stars) + star[0]]
        start = int(date.unix)
        ut1, x, y = (float(v[0]) for v in orientation(Time([start], format="unix", scale="utc")))

        def clearance(seconds):
            times = Time(np.atleast_1d(seconds).astype(float), format="unix", scale="utc")
            context, _ = star_context(times, np.array([site]), ut1, x, y)
            cirs = erfa.atciq(np.radians(star[1][0]), np.radians(star[1][1]), 0, 0, 0, 0, context)
            azimuth, zenith, *_ = erfa.atioq(*cirs, context)
            limit = treeline(np.degrees(azimuth)) if horizon == "trees" else 0
            return 90 - np.degrees(zenith) - limit

        above, crossings = flips(clearance, *looks_at(clearance, start, start + 86400, 60), 0)
        first = next((s for s, up in crossings if up), None)
        last = next((s for s, up in crossings if not up), None)
        rows.append([text(start), *site, ut1, x, y, *star[1], horizon, int(above), text(first), text(last)])
    write("rises.csv", [*GIVEN, "ra", "dec", "horizon", "above", "rises", "sets"], rows)


if __name__ == "__main__":
    files = {"positions": positions, "bodies": bodies, "rises": rises, "nights": nights, "dawns": dawns}
    for name in sys.argv[1:] or files:
        files[name]()
