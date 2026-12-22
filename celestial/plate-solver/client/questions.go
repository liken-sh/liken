package client

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// ReadyAnswer says what the server answers from.
type ReadyAnswer struct {
	// Frames is false for a server that runs without a directory of
	// frames. It refuses every Stars.
	Frames bool `json:"frames"`
	// Catalog is nil for a server that runs without a catalog. It refuses
	// every Solve.
	Catalog *Catalog `json:"catalog" solver:"nullable"`
}

// Catalog describes the star catalog that a server has open.
type Catalog struct {
	// Release is the release of Gaia that the stars come from, such as DR4,
	// or empty when the server doesn't know the release of the epoch.
	Release string `json:"release"`
	// Epoch is the year for which the catalog lists the stars' positions.
	Epoch float64 `json:"epoch"`
	// LimitingMagnitude is the magnitude of the faintest stars.
	LimitingMagnitude float64 `json:"limitingMagnitude"`
	Stars             uint64  `json:"stars"`
}

// Ready asks the server what it answers from. A server that listens is
// ready.
func (c *Client) Ready(ctx context.Context) (ReadyAnswer, error) {
	return send[ReadyAnswer](ctx, c, http.MethodGet, "ready", nil)
}

// StarsQuestion asks for the stars of a frame.
type StarsQuestion struct {
	// Frame is the path of a FITS file, relative to the server's directory
	// of frames.
	Frame string `json:"frame"`
}

// StarsAnswer has the stars of a frame. A frame without stars is an answer
// too.
type StarsAnswer struct {
	// Width and Height are the size of the frame, in pixels.
	Width  int `json:"width"`
	Height int `json:"height"`
	// Found is how many stars the frame has, which can be more than Stars
	// lists.
	Found int `json:"found"`
	// Stars has the 5,000 brightest stars at most, brightest first.
	Stars []Star `json:"stars"`
	// MedianFWHM is the median full width at half maximum of the stars, in
	// pixels. It is nil when no star has a width, which says nothing about
	// the focus. The width of a star out of focus includes its dark center.
	MedianFWHM *float64 `json:"medianFWHM" solver:"nullable"`
}

// Star is a star in a frame. The center of the first pixel of the file is
// (0, 0), X is along NAXIS1, and Y is along NAXIS2.
type Star struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	// Flux is the sum, above the background, of the pixels that stand out
	// from it, in the units of the frame. It leaves out the faint edge of
	// the star, so it puts stars in order of brightness and measures none.
	Flux float64 `json:"flux"`
}

// Stars finds the stars of a frame.
func (c *Client) Stars(ctx context.Context, question StarsQuestion) (StarsAnswer, error) {
	return ask[StarsAnswer](ctx, c, "stars", question)
}

// SolveQuestion asks where a frame points.
type SolveQuestion struct {
	// Width and Height are the size of the frame that the stars are from,
	// in pixels.
	Width  int `json:"width"`
	Height int `json:"height"`
	// Stars can be in any order. The server refuses more than 10,000.
	Stars []Star `json:"stars"`
	// RADegrees and DecDegrees are the expected center of the frame, ICRS.
	RADegrees  float64 `json:"raDegrees"`
	DecDegrees float64 `json:"decDegrees"`
	// RadiusDegrees is how far from there the center can be. The server
	// accepts no center farther away. The search goes outwards, so a wide
	// radius costs time only when the frame is far from the expected center,
	// or doesn't match.
	RadiusDegrees float64 `json:"radiusDegrees"`
	// ScaleLow and ScaleHigh are the range of the plate scale, in
	// arcseconds per pixel.
	ScaleLow  float64 `json:"scaleLow"`
	ScaleHigh float64 `json:"scaleHigh"`
	// Time is when the frame was exposed. The solver moves each star of the
	// catalog to where it was then.
	Time time.Time `json:"time"`
}

// SolveAnswer says where a frame points, or why its stars match nothing.
type SolveAnswer struct {
	Solved bool `json:"solved"`
	// Solution is nil when the frame isn't solved.
	*Solution `when:"solved=true"`
	// Reason says why the frame isn't solved.
	Reason string `json:"reason" when:"solved=false"`
	// LimitReached is true when the server's time for a question ran out
	// before the search ended. The frame can still be within the radius.
	LimitReached bool `json:"limitReached" when:"solved=false"`
}

// MarshalJSON writes the fields that the server writes. A solved answer has
// no reason, and an unsolved one always says whether the time ran out.
func (a SolveAnswer) MarshalJSON() ([]byte, error) {
	if a.Solved {
		return json.Marshal(struct {
			Solved bool `json:"solved"`
			*Solution
		}{true, a.Solution})
	}
	return json.Marshal(struct {
		Solved       bool   `json:"solved"`
		Reason       string `json:"reason"`
		LimitReached bool   `json:"limitReached"`
	}{false, a.Reason, a.LimitReached})
}

// UnmarshalJSON drops the fields of a solution that an unsolved answer has.
// encoding/json makes a Solution for any one of them.
func (a *SolveAnswer) UnmarshalJSON(text []byte) error {
	type fields SolveAnswer
	var answer fields
	if err := json.Unmarshal(text, &answer); err != nil {
		return err
	}
	if !answer.Solved {
		answer.Solution = nil
	}
	*a = SolveAnswer(answer)
	return nil
}

// Solution is where a frame points.
type Solution struct {
	// RADegrees and DecDegrees are the center of the frame, ICRS.
	RADegrees  float64 `json:"raDegrees"`
	DecDegrees float64 `json:"decDegrees"`
	// Scale is the plate scale, in arcseconds per pixel.
	Scale float64 `json:"scale"`
	// RotationDegrees is the direction of the frame's y axis on the sky,
	// from 0 up to 360: 0 is north, and 90 is east.
	RotationDegrees float64 `json:"rotationDegrees"`
	Parity          Parity  `json:"parity"`
	// Matched is how many of the stars are on a star of the catalog. The
	// README of the component has the least number.
	Matched int `json:"matched"`
	// LogOdds is the natural logarithm of how much better a real match
	// explains the stars than chance does. The server accepts no match
	// under 20.7, which is a billion to one.
	LogOdds float64 `json:"logOdds"`
}

// Parity is which way around a frame shows the sky, by the names of
// astrometry.net. The x axis is along a row of the file, and the y axis
// goes from the first row to the last.
type Parity string

const (
	// Positive is a frame that shows the sky as the eye does: with the y
	// axis up, east is 90 degrees to the left of north.
	Positive Parity = "positive"
	// Negative is a mirror image of the sky.
	Negative Parity = "negative"
)

// Solve finds where a list of stars points. An answer that isn't solved is
// no error.
func (c *Client) Solve(ctx context.Context, question SolveQuestion) (SolveAnswer, error) {
	question.Time = question.Time.UTC()
	if question.Stars == nil {
		// The server takes a list and no null.
		question.Stars = []Star{}
	}
	return ask[SolveAnswer](ctx, c, "solve", question)
}
