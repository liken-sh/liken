package chordnet

import "math"

// convolution makes each number of a frame from the 3 by 3 numbers around it, in all planes of
// the frame below. A plane is one row of bins, and a frame has its planes one after the other.
// Each plane has an empty bin at both ends, so that no loop asks where the end is.
type convolution struct {
	from, to int // planes
	weights  [][9]float32
	constant []float32
}

// run writes a frame from the frames before, at, and after it. Planes of out are as wide as those
// of the others, or two bins narrower when the convolution doesn't go over the ends.
func (c *convolution) run(out, before, at, after []float32) {
	wide, narrow := len(at)/c.from, len(out)/c.to
	over := (wide - narrow) / 2
	for to := range c.to {
		row := out[to*narrow:][1 : narrow-1]
		for i := range row {
			row[i] = c.constant[to]
		}
		weights := c.weights[to*c.from:][:c.from]
		for from := range weights {
			plane := from*wide + over
			add(row, before[plane:], at[plane:], after[plane:], &weights[from])
		}
	}
}

// add is where nearly all the time goes. Each slice has the length of out, so the loop has no
// checks of the bounds. Numbers from memory are cheaper here than numbers kept from the last
// round, because there are too few registers for the weights and them.
func add(out, before, at, after []float32, w *[9]float32) {
	n := len(out)
	a0, a1, a2 := before[:n], before[1:][:n], before[2:][:n]
	b0, b1, b2 := at[:n], at[1:][:n], at[2:][:n]
	c0, c1, c2 := after[:n], after[1:][:n], after[2:][:n]
	w0, w1, w2, w3, w4, w5, w6, w7, w8 := w[0], w[1], w[2], w[3], w[4], w[5], w[6], w[7], w[8]
	for i := range out {
		out[i] += (a0[i]*w0 + a1[i]*w1 + a2[i]*w2) + (b0[i]*w3 + b1[i]*w4 + b2[i]*w5) + (c0[i]*w6 + c1[i]*w7 + c2[i]*w8)
	}
}

const (
	seluSlope = 1.0507009873554805
	seluDepth = seluSlope * 1.6732632423543772
)

// bend is the SELU function.
func bend(x float32) float32 {
	if x > 0 {
		return seluSlope * x
	}
	return seluDepth * (exp(x) - 1)
}

// exp is e to the power of a number that isn't above 0. A power of two comes from the bits of
// the result, and the rest from a series. It's off by less than a millionth, and three times as
// fast as math.Exp.
func exp(x float32) float32 {
	if x < -80 {
		return 0
	}
	const high, low = 0.693359375, -2.12194440e-4 // together the logarithm of 2
	twos := float32(int32(x*(1/math.Ln2) - 0.5))
	rest := x - twos*high - twos*low
	series := 1 + rest*(1+rest*(1./2+rest*(1./6+rest*(1./24+rest*(1./120+rest*(1./720))))))
	return series * math.Float32frombits(uint32(int32(twos)+127)<<23)
}
