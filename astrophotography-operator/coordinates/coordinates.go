// Package coordinates holds a position on the sky, its text, and the
// angle between two of them.
//
// Every position is J2000, the equinox that star catalogs and plate
// solvers use. An INDI mount takes and reports EQUATORIAL_EOD_COORD at the
// equinox of the current date, which differs by about 20 arcminutes for
// M42 in 2026. sky computes that position (celestial/sky), and it is never
// a Position of this package.
package coordinates

import "math"

// Position is a point on the sky in equatorial coordinates, in
// degrees: right ascension from 0 up to 360, and declination from -90
// to 90. The outbox pod and the solver send it as JSON.
type Position struct {
	RA  float64 `json:"ra"`
	Dec float64 `json:"dec"`
}

// Separation returns the angle between two positions, in degrees. It
// takes the atan2 of the cross and dot products of the unit vectors toward
// them, because a cosine alone loses precision for points close together
// (Jean Meeus, Astronomical Algorithms, second edition, chapter 17).
func Separation(a, b Position) float64 {
	u, v := toward(a), toward(b)
	x := u[1]*v[2] - u[2]*v[1]
	y := u[2]*v[0] - u[0]*v[2]
	z := u[0]*v[1] - u[1]*v[0]
	sin := math.Sqrt(x*x + y*y + z*z)
	cos := u[0]*v[0] + u[1]*v[1] + u[2]*v[2]
	return math.Atan2(sin, cos) * 180 / math.Pi
}

// toward returns the unit vector toward a position. The x axis points at
// the equinox and the z axis at the celestial pole.
func toward(p Position) [3]float64 {
	ra, dec := p.RA*math.Pi/180, p.Dec*math.Pi/180
	return [3]float64{math.Cos(dec) * math.Cos(ra), math.Cos(dec) * math.Sin(ra), math.Sin(dec)}
}
