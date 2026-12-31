package chordnet

import "math"

// memory is one direction of an LSTM. It has four rows of weights for each cell: what comes in,
// what stays, what's new, and what goes out.
type memory struct {
	inputs, cells int
	fromInput     []float32 // 4*cells rows of inputs numbers
	fromLast      []float32 // 4*cells rows of cells numbers
	constant      []float32
}

// recall is what a memory has at one frame.
type recall struct{ out, cell, input, gates []float32 }

func (m *memory) empty() recall {
	return recall{make([]float32, m.cells), make([]float32, m.cells), make([]float32, 4*m.cells), make([]float32, 4*m.cells)}
}

func (r *recall) reset() {
	clear(r.out)
	clear(r.cell)
}

// hear takes the next frame.
func (m *memory) hear(input []float32, r *recall) {
	m.listen(input, r.input)
	m.step(r.input, r)
}

// listen writes the part of the gates that comes from the frame alone.
func (m *memory) listen(input, gates []float32) {
	copy(gates, m.constant)
	multiply(gates, m.fromInput, input)
}

// step goes on by one frame, with what listen wrote for it.
func (m *memory) step(input []float32, r *recall) {
	copy(r.gates, input)
	multiply(r.gates, m.fromLast, r.out)
	in, stay, fresh, out := r.gates[:m.cells], r.gates[m.cells:], r.gates[2*m.cells:], r.gates[3*m.cells:]
	for i := range r.cell {
		r.cell[i] = open(stay[i])*r.cell[i] + open(in[i])*tanh(fresh[i])
		r.out[i] = open(out[i]) * tanh(r.cell[i])
	}
}

func open(x float32) float32 { return float32(1 / (1 + math.Exp(-float64(x)))) }

func tanh(x float32) float32 { return float32(math.Tanh(float64(x))) }

// multiply adds to each number of out the product of a row and x. Four rows at once load the
// numbers of x once for all of them.
func multiply(out, rows, x []float32) {
	n := len(x)
	for ; len(out) >= 4; out, rows = out[4:], rows[4*n:] {
		r0, r1, r2, r3 := rows[:n], rows[n:][:n], rows[2*n:][:n], rows[3*n:][:n]
		s0, s1, s2, s3 := out[0], out[1], out[2], out[3]
		for i, value := range x {
			s0 += r0[i] * value
			s1 += r1[i] * value
			s2 += r2[i] * value
			s3 += r3[i] * value
		}
		out[0], out[1], out[2], out[3] = s0, s1, s2, s3
	}
	for i := range out {
		out[i] += dot(rows[i*n:][:n], x)
	}
}

// dot has four sums, because one alone would wait for each addition before the next.
func dot(a, b []float32) float32 {
	b = b[:len(a)]
	var s0, s1, s2, s3 float32
	for len(a) >= 4 && len(b) >= 4 {
		s0 += a[0] * b[0]
		s1 += a[1] * b[1]
		s2 += a[2] * b[2]
		s3 += a[3] * b[3]
		a, b = a[4:], b[4:]
	}
	for i := range min(len(a), len(b)) {
		s0 += a[i] * b[i]
	}
	return s0 + s1 + s2 + s3
}
