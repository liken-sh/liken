package coordinates

import (
	"math"
	"testing"
)

func near(got, want, tolerance float64) bool { return math.Abs(got-want) <= tolerance }

func TestSeparation(t *testing.T) {
	const arcsecond = 1.0 / 3600
	cases := []struct {
		name string
		a, b Position
		want float64
	}{
		{"example 17.a of Meeus", Position{RA: 213.9154, Dec: 19.1825}, Position{RA: 201.2983, Dec: -11.1614}, 32.7930},
		{"the same point", Position{RA: 83.8, Dec: -5.4}, Position{RA: 83.8, Dec: -5.4}, 0},
		{"two points one arcsecond apart", Position{RA: 10, Dec: 0}, Position{RA: 10 + arcsecond, Dec: 0}, arcsecond},
		{"the two poles", Position{RA: 0, Dec: 90}, Position{RA: 180, Dec: -90}, 180},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Separation(c.a, c.b); !near(got, c.want, 0.0001) {
				t.Errorf("Separation = %.4f°, want %.4f°", got, c.want)
			}
		})
	}
}
