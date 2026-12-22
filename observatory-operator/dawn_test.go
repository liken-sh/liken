package main

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// spencerAltitude is a second formulation of the sun's altitude, from
// the Fourier series of J. W. Spencer (1971) for the declination and
// the equation of time, as NOAA's solar calculator uses them. It
// shares no formula with sunAltitude, so a wrong sign or a wrong
// longitude in either one shows as a difference of degrees. Its
// declination is a fit over many years and can be half a degree off, so
// the next test checks sunAltitude against the almanac's equinoxes
// instead.
func spencerAltitude(t time.Time, at observatory.Location) float64 {
	t = t.UTC()
	hours := float64(t.Hour()) + float64(t.Minute())/60 + float64(t.Second())/3600
	gamma := 2 * math.Pi / 365 * (float64(t.YearDay()-1) + (hours-12)/24)
	equation := 229.18 * (0.000075 + 0.001868*math.Cos(gamma) - 0.032077*math.Sin(gamma) -
		0.014615*math.Cos(2*gamma) - 0.040849*math.Sin(2*gamma))
	declination := 0.006918 - 0.399912*math.Cos(gamma) + 0.070257*math.Sin(gamma) -
		0.006758*math.Cos(2*gamma) + 0.000907*math.Sin(2*gamma) -
		0.002697*math.Cos(3*gamma) + 0.00148*math.Sin(3*gamma)
	solarMinutes := hours*60 + equation + 4*at.Longitude
	hourAngle := radians(solarMinutes/4 - 180)
	latitude := radians(at.Latitude)
	return degrees(math.Asin(math.Sin(latitude)*math.Sin(declination) + math.Cos(latitude)*math.Cos(declination)*math.Cos(hourAngle)))
}

var (
	greenwich   = observatory.Location{Latitude: 51.4769, Longitude: -0.0005}
	equator     = observatory.Location{Latitude: 0, Longitude: 0}
	cerroTololo = observatory.Location{Latitude: -30.169, Longitude: -70.806, Elevation: 2207}
)

// The two formulations agree to half a degree at every hour of a year,
// at three latitudes.
func TestTheSunAgreesWithASecondFormulation(t *testing.T) {
	for _, at := range []observatory.Location{greenwich, equator, cerroTololo} {
		worst := 0.0
		for when := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC); when.Year() == 2026; when = when.Add(time.Hour) {
			worst = math.Max(worst, math.Abs(sunAltitude(when, at)-spencerAltitude(when, at)))
		}
		if worst > 0.5 {
			t.Errorf("at %+v the two formulations of the sun's altitude differ by up to %.3f degrees, want at most 0.5", at, worst)
		}
	}
}

// At the north pole the sun's altitude is its declination: zero at an
// equinox, and the obliquity of the ecliptic, 23.44 degrees, at the
// June solstice. The instants are the US Naval Observatory's for 2026.
func TestTheSunCrossesTheEquatorAtTheEquinoxes(t *testing.T) {
	pole := observatory.Location{Latitude: 90}
	cases := []struct {
		name string
		at   time.Time
		want float64
	}{
		{"the March equinox", time.Date(2026, 3, 20, 14, 46, 0, 0, time.UTC), 0},
		{"the June solstice", time.Date(2026, 6, 21, 8, 24, 0, 0, time.UTC), 23.44},
		{"the September equinox", time.Date(2026, 9, 23, 0, 5, 0, 0, time.UTC), 0},
		{"the December solstice", time.Date(2026, 12, 21, 20, 50, 0, 0, time.UTC), -23.44},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sunAltitude(c.at, pole); math.Abs(got-c.want) > 0.02 {
				t.Errorf("the sun's declination is %.4f degrees, want %.2f", got, c.want)
			}
		})
	}
}

// Each case follows from geometry or from a published almanac. On the
// equator at an equinox the sun climbs straight up at 15 degrees an
// hour, so it passes -18 degrees 7 hours 12 minutes before local noon.
// Local noon at Greenwich on 20 March is 12:07 UTC. Sunrise in London is
// 04:43 BST on the June solstice and 08:04 GMT on the December solstice.
// An almanac's sunrise is when the sun's upper edge meets the horizon
// after refraction, which puts the sun's center at -0.833 degrees.
func TestTheSunRisesWhenTheAlmanacsSay(t *testing.T) {
	cases := []struct {
		name     string
		after    time.Time
		at       observatory.Location
		altitude float64
		want     time.Time
	}{
		{"astronomical dawn on the equator at the March equinox",
			time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC), equator, dawnAltitude,
			time.Date(2026, 3, 20, 4, 55, 20, 0, time.UTC)},
		{"sunrise in London at the June solstice",
			time.Date(2026, 6, 21, 0, 0, 0, 0, time.UTC), greenwich, -0.833,
			time.Date(2026, 6, 21, 3, 43, 0, 0, time.UTC)},
		{"sunrise in London at the December solstice",
			time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), greenwich, -0.833,
			time.Date(2026, 12, 21, 8, 4, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			midnight := solarMidnight(c.after, c.at)
			got, rises := riseThrough(midnight, midnight.Add(12*time.Hour), c.at, c.altitude)
			if !rises {
				t.Fatalf("the sun does not rise through %g degrees", c.altitude)
			}
			if off := got.Sub(c.want); off < -2*time.Minute || off > 2*time.Minute {
				t.Errorf("riseThrough returned %s, want %s within two minutes", got.Format(time.RFC3339), c.want.Format(time.RFC3339))
			}
		})
	}
}

// dawnAfter returns a time after the one it is given, and the next dawn
// comes about a day later.
func TestDawnIsTheNextOne(t *testing.T) {
	first := dawnAfter(time.Date(2026, 10, 12, 20, 0, 0, 0, time.UTC), cerroTololo)
	second := dawnAfter(first.Add(time.Second), cerroTololo)
	if !first.After(time.Date(2026, 10, 12, 20, 0, 0, 0, time.UTC)) {
		t.Errorf("dawnAfter returned %s, want a time after the time given", first)
	}
	if gap := second.Sub(first); gap < 23*time.Hour || gap > 25*time.Hour {
		t.Errorf("dawns %s and %s are %s apart, want about a day", first, second, gap)
	}
	if got := sunAltitude(first, cerroTololo); math.Abs(got-dawnAltitude) > 0.01 {
		t.Errorf("the sun is at %.3f degrees at dawn, want %.3f", got, dawnAltitude)
	}
}

// Every night of a year has one end. dawnAfter gives the same end for
// each time in the night, even one minute before it. The end is after
// solar midnight, which the equation of time puts within 17 minutes of
// 00:00 UTC at longitude 0, and by the next solar noon.
func TestEachNightEndsBeforeItsNoon(t *testing.T) {
	for _, latitude := range []float64{0, 45, 50, 51.5, 55, 60, 70, -60} {
		t.Run(strconv.FormatFloat(latitude, 'g', -1, 64), func(t *testing.T) {
			at := observatory.Location{Latitude: latitude}
			for midnight := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC); midnight.Year() == 2026; midnight = midnight.AddDate(0, 0, 1) {
				evening := midnight.Add(-3 * time.Hour)
				dawn := dawnAfter(evening, at)
				if dawn.Before(midnight.Add(-17*time.Minute)) || dawn.After(midnight.Add(12*time.Hour+17*time.Minute)) {
					t.Errorf("asked at %s, dawn is %s, want it between the next midnight and the noon after it", evening, dawn)
				}
				if again := dawnAfter(dawn.Add(-time.Minute), at); again.Sub(dawn).Abs() > time.Second {
					t.Errorf("asked a minute before %s, dawn is %s, want the same dawn to the second", dawn, again)
				}
				late := midnight.Add(10 * time.Minute)
				if dawn := dawnAfter(late, at); !dawn.After(late) {
					t.Errorf("asked at %s, dawn is %s, want a later time", late, dawn)
				}
			}
		})
	}
}

// A night in which the sun does not rise through -18 degrees ends at
// the next brighter twilight that the sun does rise through, and at
// solar noon when it rises through none. At longitude 0, solar midnight
// on 22 June is 00:02 UTC. The sun's altitude there is the latitude plus
// its declination of 23.44 degrees, less 90, and the wanted times follow
// from the hour angle at each altitude.
func TestANightWithNoAstronomicalDawnEnds(t *testing.T) {
	june, december := time.Date(2026, 6, 21, 21, 0, 0, 0, time.UTC), time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		after    time.Time
		latitude float64
		want     time.Time
	}{
		{"nautical dawn", june, 51.5, time.Date(2026, 6, 22, 1, 40, 0, 0, time.UTC)},
		{"civil dawn", june, 60, time.Date(2026, 6, 22, 0, 49, 0, 0, time.UTC)},
		{"sunrise", june, 64, time.Date(2026, 6, 22, 1, 31, 0, 0, time.UTC)},
		{"noon under a midnight sun", june, 70, time.Date(2026, 6, 22, 12, 2, 0, 0, time.UTC)},
		{"noon in a polar night", december, 89, time.Date(2026, 12, 21, 11, 58, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := dawnAfter(c.after, observatory.Location{Latitude: c.latitude})
			if off := got.Sub(c.want); off < -2*time.Minute || off > 2*time.Minute {
				t.Errorf("dawnAfter returned %s, want %s within two minutes", got.Format(time.RFC3339), c.want.Format(time.RFC3339))
			}
		})
	}
}
