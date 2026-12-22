package main

// The fake sky of the runner's tests turns the stars around lab once every
// sidereal day, and moves each position by a fixed amount between J2000 and
// the equinox of the date. The tests of celestial/sky check the real
// calculation.

import (
	"math"
	"testing"
	"time"

	sky "github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/celestial/sky/client/clienttest"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// ofDateRA and ofDateDec are what the fake adds to a J2000 position for
// the equinox of the date, in degrees.
const ofDateRA, ofDateDec = 0.33, 0.02

// siderealTime is the right ascension that crosses the meridian of
// Greenwich, in degrees.
func siderealTime(at time.Time) float64 {
	epoch := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	return math.Mod(99.968+360.98564737*at.Sub(epoch).Hours()/24, 360)
}

func placeAt(p sky.Position, site sky.Site, at time.Time) sky.Place {
	const degree = math.Pi / 180
	hourAngle := (siderealTime(at) + site.LongitudeDegrees - p.RADegrees) * degree
	sinDec, cosDec := math.Sincos(p.DecDegrees * degree)
	sinLatitude, cosLatitude := math.Sincos(site.LatitudeDegrees * degree)
	north := sinDec*cosLatitude - cosDec*math.Cos(hourAngle)*sinLatitude
	east := -cosDec * math.Sin(hourAngle)
	return sky.Place{
		RAOfDateDegrees: p.RADegrees + ofDateRA, DecOfDateDegrees: p.DecDegrees + ofDateDec,
		AltitudeDegrees: math.Asin(sinDec*sinLatitude+cosDec*math.Cos(hourAngle)*cosLatitude) / degree,
		AzimuthDegrees:  math.Mod(math.Atan2(east, north)/degree+360, 360),
	}
}

// startSky starts the fake.
func startSky(t *testing.T) *clienttest.Server {
	server := clienttest.Start(t)
	server.OnPosition(func(q sky.PositionQuestion) (sky.PositionAnswer, error) {
		return sky.PositionAnswer{Place: placeAt(q.Position, q.Site, q.Time)}, nil
	})
	server.OnRise(func(q sky.RiseQuestion) (sky.RiseAnswer, error) {
		var answer sky.RiseAnswer
		for _, p := range q.Positions {
			answer.Targets = append(answer.Targets, crossings(q, p))
		}
		return answer, nil
	})
	return server
}

// crossings finds the first rise and the first set, to the second.
func crossings(q sky.RiseQuestion, p sky.Position) sky.Target {
	var profile observatory.Profile
	for _, point := range q.Horizon {
		profile = append(profile, observatory.Point{Azimuth: point.AzimuthDegrees, Altitude: point.AltitudeDegrees})
	}
	above := func(at time.Time) bool {
		place := placeAt(p, q.Site, at)
		return place.AltitudeDegrees > profile.Altitude(place.AzimuthDegrees)
	}
	out := sky.Target{Above: above(q.Time)}
	was := out.Above
	for at := q.Time.Truncate(time.Second); at.Before(q.Time.Add(time.Duration(q.SpanHours * float64(time.Hour)))); at = at.Add(time.Minute) {
		if above(at.Add(time.Minute)) == was {
			continue
		}
		second := at
		for above(second) == was {
			second = second.Add(time.Second)
		}
		was = !was
		if was && out.Rises.IsZero() {
			out.Rises = second
		}
		if !was && out.Sets.IsZero() {
			out.Sets = second
		}
	}
	return out
}
