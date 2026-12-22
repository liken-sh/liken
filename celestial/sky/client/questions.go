package client

import (
	"context"
	"time"
)

// Site is a place on the Earth: latitude north and longitude east in
// degrees, and height above the WGS 84 ellipsoid in meters. Sea level is
// close enough to the ellipsoid.
type Site struct {
	LatitudeDegrees  float64 `json:"latitudeDegrees"`
	LongitudeDegrees float64 `json:"longitudeDegrees"`
	HeightMeters     float64 `json:"heightMeters"`
}

// Position is a direction in the ICRS, which is within 0.02 arcseconds of
// J2000, in degrees. A right ascension in hours is 15 times as many
// degrees.
type Position struct {
	RADegrees  float64 `json:"raDegrees"`
	DecDegrees float64 `json:"decDegrees"`
}

// Basis says what an answer was computed with.
type Basis struct {
	// RefractionIncluded says whether the altitudes are where the air
	// makes things appear. It is always false.
	RefractionIncluded bool `json:"refractionIncluded"`
	// EarthOrientationExpired says that the answer is about a time after
	// the end of the server's table of the Earth's orientation. The answer
	// then takes UT1-UTC as 0. An altitude, an azimuth, and an hour angle
	// can be wrong by up to 13.5 arcseconds, and a time by up to a second.
	// A newer image of sky has a newer table.
	EarthOrientationExpired bool `json:"earthOrientationExpired"`
}

// Place is where something is, as a site sees it.
type Place struct {
	// RAOfDateDegrees and DecOfDateDegrees are the apparent place at the
	// true equator and equinox of the date, which is what INDI's
	// EQUATORIAL_EOD_COORD takes.
	RAOfDateDegrees  float64 `json:"raOfDateDegrees"`
	DecOfDateDegrees float64 `json:"decOfDateDegrees"`
	// AltitudeDegrees is above the mathematical horizon.
	AltitudeDegrees float64 `json:"altitudeDegrees"`
	// AzimuthDegrees is from north through east.
	AzimuthDegrees float64 `json:"azimuthDegrees"`
}

// RAOfDateHours returns the right ascension of the date in hours, the
// unit of INDI's EQUATORIAL_EOD_COORD.
func (p Place) RAOfDateHours() float64 { return p.RAOfDateDegrees / 15 }

// PositionQuestion asks where a fixed position is.
type PositionQuestion struct {
	Time time.Time `json:"time"`
	Site Site      `json:"site"`
	Position
}

// PositionAnswer is the answer to a PositionQuestion.
type PositionAnswer struct {
	Place
	Basis
}

// Position asks where a fixed position is.
func (c *Client) Position(ctx context.Context, q PositionQuestion) (PositionAnswer, error) {
	q.Time = q.Time.UTC()
	return ask[PositionAnswer](ctx, c, "position", q)
}

// BodyQuestion asks where the sun, the moon, or a planet is.
type BodyQuestion struct {
	Time time.Time `json:"time"`
	Site Site      `json:"site"`
	// Body is an IAU name in lower case: sun, moon, mercury, venus, mars,
	// jupiter, saturn, uranus, neptune, or pluto.
	Body string `json:"body"`
}

// BodyPlace is the place of the center of a body, and its distance from
// the site.
type BodyPlace struct {
	Place
	DistanceAU float64 `json:"distanceAu"`
}

// BodyAnswer is the answer to a BodyQuestion.
type BodyAnswer struct {
	BodyPlace
	Basis
}

// Body asks where the sun, the moon, or a planet is.
func (c *Client) Body(ctx context.Context, q BodyQuestion) (BodyAnswer, error) {
	q.Time = q.Time.UTC()
	return ask[BodyAnswer](ctx, c, "body", q)
}

// HorizonPoint is one point of a horizon.
type HorizonPoint struct {
	AzimuthDegrees  float64 `json:"azimuthDegrees"`
	AltitudeDegrees float64 `json:"altitudeDegrees"`
}

// RiseQuestion asks when targets next rise and set.
type RiseQuestion struct {
	Time time.Time `json:"time"`
	Site Site      `json:"site"`
	// SpanHours is how far ahead to look, up to 48.
	SpanHours float64 `json:"spanHours"`
	// Horizon has at most 4096 points, and is read as the Profile of
	// observatory-operator is. With no points it is flat at 0 degrees.
	Horizon []HorizonPoint `json:"horizon,omitempty"`
	// Positions has from 1 to 1000 targets.
	Positions []Position `json:"positions"`
}

// RiseAnswer is the answer to a RiseQuestion.
type RiseAnswer struct {
	// Targets has one entry for each of the question's Positions, in the
	// same order.
	Targets []Target `json:"targets"`
	Basis
}

// Target is when one target of a RiseQuestion rises and sets.
type Target struct {
	// Above says whether the target is above the horizon at the question's
	// time.
	Above bool `json:"above"`
	// Rises is the first second above the horizon after a time below it,
	// and Sets the first second no longer above it. Each is zero when it
	// doesn't happen in the span.
	Rises time.Time `json:"rises" sky:"nullable"`
	Sets  time.Time `json:"sets" sky:"nullable"`
}

// Rise asks when targets next rise and set.
func (c *Client) Rise(ctx context.Context, q RiseQuestion) (RiseAnswer, error) {
	q.Time = q.Time.UTC()
	answer, err := ask[RiseAnswer](ctx, c, "rise", q)
	if err == nil && len(answer.Targets) != len(q.Positions) {
		return RiseAnswer{}, noAnswer("rise", "the answer has %d targets, want %d", len(answer.Targets), len(q.Positions))
	}
	return answer, err
}

// NightQuestion asks about the night that contains a time, or about the
// next one when the sun is up at that time.
type NightQuestion struct {
	Time time.Time `json:"time"`
	Site Site      `json:"site"`
}

// NightAnswer is the answer to a NightQuestion.
type NightAnswer struct {
	// NoonBefore, Midnight, and NoonAfter are when the sun crosses the
	// site's meridian. Every night has them, whether or not the sun sets. A
	// question at NoonAfter gets the next night.
	NoonBefore time.Time `json:"noonBefore"`
	Midnight   time.Time `json:"midnight"`
	NoonAfter  time.Time `json:"noonAfter"`
	// Start and End are sunset and sunrise. When the sun is down at the noon
	// before or after, the night starts or ends at that noon. When the sun is
	// up at midnight, both are Midnight.
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Sun   Sun       `json:"sun"`
	Moon  Moon      `json:"moon"`
	Basis
}

// Sun is the sun during a night.
type Sun struct {
	// BodyPlace is where the sun is at the question's time.
	BodyPlace
	Lowest Lowest `json:"lowest"`
	// Horizon, Civil, Nautical, and Astronomical are for the sun's center
	// at -0.833, -6, -12, and -18 degrees. At -0.833 degrees, the upper edge
	// of the sun is on the horizon in the standard refraction of an almanac.
	Horizon      Limit `json:"horizon"`
	Civil        Limit `json:"civil"`
	Nautical     Limit `json:"nautical"`
	Astronomical Limit `json:"astronomical"`
}

// Lowest is the moment at which the sun is lowest.
type Lowest struct {
	Time            time.Time `json:"time"`
	AltitudeDegrees float64   `json:"altitudeDegrees"`
}

// Limit is when the sun is below one altitude around a midnight.
type Limit struct {
	// BelowAtMidnight says whether the sun is below the altitude at
	// midnight. When it isn't, Sets and Rises are zero.
	BelowAtMidnight bool `json:"belowAtMidnight"`
	// Sets is the first second below the altitude, the last time before
	// midnight. It is zero when the sun is below from the noon before.
	Sets time.Time `json:"sets" sky:"nullable"`
	// Rises is the first second back at the altitude after midnight. It is
	// zero when the sun is below up to the noon after.
	Rises time.Time `json:"rises" sky:"nullable"`
}

// Moon is the moon during a night.
type Moon struct {
	// BodyPlace is where the moon is at the question's time.
	BodyPlace
	// IlluminatedFraction is how much of the disk is lit at the question's
	// time, from 0 to 1, and Waxing says whether that is growing.
	IlluminatedFraction float64 `json:"illuminatedFraction"`
	Waxing              bool    `json:"waxing"`
	// AboveAtStart says whether the moon's center is above 0 degrees when
	// the night starts. Rises and Sets are its first rise and first set
	// from then to the end of the night. Each is zero when it doesn't
	// happen in the night.
	AboveAtStart bool      `json:"aboveAtStart"`
	Rises        time.Time `json:"rises" sky:"nullable"`
	Sets         time.Time `json:"sets" sky:"nullable"`
}

// Night asks about the night that contains a time, or about the next one
// when the sun is up at that time.
func (c *Client) Night(ctx context.Context, q NightQuestion) (NightAnswer, error) {
	q.Time = q.Time.UTC()
	return ask[NightAnswer](ctx, c, "night", q)
}
