package main

// Dawn at an Observatory's spec.location: the end of a night. A SetUp
// with no --until expires at dawn, and a reservation that is still
// waiting for its requirements at dawn gives up.
//
// On most nights, dawn is astronomical dawn, when the sun rises through
// 18 degrees below the horizon. After that the sky is too bright to
// image faint targets.

import (
	"math"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// dawnAltitude is the sun's altitude at astronomical dawn, in degrees.
const dawnAltitude = -18.0

// dawnAltitudes are the altitudes that can end a night, in the order
// that nightEnd tries them: astronomical dawn, nautical dawn, civil dawn,
// and sunrise. The sun's upper edge meets the horizon when its center is
// at -0.833 degrees, because of its radius and refraction.
var dawnAltitudes = []float64{dawnAltitude, -12, -6, -0.833}

// dawnAfter returns when the current night ends, or when the next one
// ends if it is day or the current night's dawn has passed. The end of a
// night is between its solar midnight, when the sun is lowest, and the
// solar noon after it (nightEnd).
//
// dawnAfter looks at one night at a time, and never searches ahead for
// the next astronomical dawn. Near the end of a high-latitude summer,
// tonight can have none while tomorrow night has one. A SetUp that lasted
// until that one would let a reservation start tomorrow evening on a
// telescope that is covered or put away.
func dawnAfter(after time.Time, at observatory.Location) time.Time {
	const day = 24 * time.Hour
	for midnight := solarMidnight(after.Add(-day/2), at); ; midnight = solarMidnight(midnight.Add(day), at) {
		if end := nightEnd(midnight, at); end.After(after) {
			return end
		}
	}
}

// nightEnd returns when the night of the given solar midnight ends: at
// the first of dawnAltitudes that the sun rises through before solar
// noon. In a high-latitude summer the sun stays above -18 degrees all
// night, so the night ends at a brighter dawn. When the sun rises
// through none of them, as under a midnight sun or in a polar night, the
// night ends at solar noon. It does not end at solar midnight, when the
// sky is darkest, because a reservation that waits for clouds to pass
// can still use the second half of a bright night.
func nightEnd(midnight time.Time, at observatory.Location) time.Time {
	noon := midnight.Add(12 * time.Hour)
	for _, altitude := range dawnAltitudes {
		if dawn, rises := riseThrough(midnight, noon, at, altitude); rises {
			return dawn
		}
	}
	return noon.UTC().Truncate(time.Second)
}

// riseThrough returns the time between a solar midnight and the noon
// after it when the sun rises through altitude, to the second. It
// returns false when the sun is above altitude at midnight or below it
// at noon.
func riseThrough(midnight, noon time.Time, at observatory.Location, altitude float64) (time.Time, bool) {
	if sunAltitude(midnight, at) >= altitude || sunAltitude(noon, at) < altitude {
		return time.Time{}, false
	}
	return crossing(midnight, noon, at, altitude), true
}

// solarMidnight returns the solar midnight nearest to near, when the
// sun is due north or south below the pole and at its lowest. It uses
// the hour angle and not the altitude, because close to a pole the
// season moves the sun more in a day than the earth's rotation does, and
// the altitude has no lowest point in each day.
func solarMidnight(near time.Time, at observatory.Location) time.Time {
	t := near
	// The hour angle grows by 360 degrees in a solar day, which differs
	// from 24 hours by at most 30 seconds. The first step lands within
	// 15 seconds of midnight, and the second within a few milliseconds.
	for range 2 {
		hourAngle, _ := sunPosition(t, at)
		past := math.Remainder(degrees(hourAngle)-180, 360)
		t = t.Add(-time.Duration(past / 360 * float64(24*time.Hour)))
	}
	return t
}

// crossing bisects the interval from below, when the sun is under
// altitude, to above, when it is at or over altitude, until the
// interval is one second long. It returns the end at or over altitude.
func crossing(below, above time.Time, at observatory.Location, altitude float64) time.Time {
	for above.Sub(below) > time.Second {
		middle := below.Add(above.Sub(below) / 2)
		if sunAltitude(middle, at) < altitude {
			below = middle
		} else {
			above = middle
		}
	}
	return above.UTC().Truncate(time.Second)
}

// sunAltitude returns the altitude of the sun's center above the
// horizon in degrees, without atmospheric refraction.
func sunAltitude(t time.Time, at observatory.Location) float64 {
	hourAngle, declination := sunPosition(t, at)
	latitude := radians(at.Latitude)
	sine := math.Sin(latitude)*math.Sin(declination) + math.Cos(latitude)*math.Cos(declination)*math.Cos(hourAngle)
	return degrees(math.Asin(math.Max(-1, math.Min(1, sine))))
}

// sunPosition returns the sun's hour angle at the site and its
// declination, in radians. The hour angle is 0 at solar noon. It uses
// the low-precision formulas that the US Naval Observatory publishes as
// "Approximate Solar Coordinates" and "Approximate Sidereal Time". They
// are accurate to about 0.01 degrees from 1950 to 2050.
func sunPosition(t time.Time, at observatory.Location) (hourAngle, declination float64) {
	// n is the number of days since the J2000.0 epoch, 2000-01-01
	// 12:00 TT. The difference between TT and UTC moves the sun by about
	// a thousandth of a degree, so the code uses UTC.
	n := float64(t.UnixNano())/float64(24*time.Hour) + 2440587.5 - 2451545.0
	meanAnomaly := radians(357.529 + 0.98560028*n)
	meanLongitude := 280.459 + 0.98564736*n
	longitude := radians(meanLongitude + 1.915*math.Sin(meanAnomaly) + 0.020*math.Sin(2*meanAnomaly))
	obliquity := radians(23.439 - 0.00000036*n)
	rightAscension := math.Atan2(math.Cos(obliquity)*math.Sin(longitude), math.Cos(longitude))
	declination = math.Asin(math.Sin(obliquity) * math.Sin(longitude))
	// Greenwich mean sidereal time in hours, then the sun's hour angle
	// at the site.
	sidereal := 18.697374558 + 24.06570982441908*n
	return radians(sidereal*15+at.Longitude) - rightAscension, declination
}

func radians(d float64) float64 { return d * math.Pi / 180 }

func degrees(r float64) float64 { return r * 180 / math.Pi }
