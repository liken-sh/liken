//! One direction of an LSTM.

/// The weights from some numbers to others. All weights of one number that comes in lie together,
/// so that the compiler can work on several numbers that go out at once.
pub(crate) struct Matrix {
    out: usize,
    weights: Vec<f32>,
}

impl Matrix {
    /// Takes the weights as PyTorch has them: all of one number that goes out lie together.
    pub fn new(out: usize, rows: &[f32]) -> Self {
        let from = rows.len() / out;
        let weights = (0..from)
            .flat_map(|x| (0..out).map(move |y| rows[y * from + x]))
            .collect();
        Self { out, weights }
    }

    /// Adds to each number of `out` the product of its weights and `x`.
    pub fn add_product(&self, out: &mut [f32], x: &[f32]) {
        let out = &mut out[..self.out];
        let mut fours = self.weights.chunks_exact(4 * self.out);
        let (values, left) = x.as_chunks::<4>();
        for (weights, values) in (&mut fours).zip(values) {
            let (w0, rest) = weights.split_at(self.out);
            let (w1, rest) = rest.split_at(self.out);
            let (w2, w3) = rest.split_at(self.out);
            let w3 = &w3[..self.out];
            for i in 0..out.len() {
                out[i] = out[i]
                    + w0[i] * values[0]
                    + w1[i] * values[1]
                    + w2[i] * values[2]
                    + w3[i] * values[3];
            }
        }
        for (weights, value) in fours.remainder().chunks_exact(self.out).zip(left) {
            for (out, weight) in out.iter_mut().zip(weights) {
                *out += weight * value;
            }
        }
    }
}

/// It has four rows of weights for each cell: what comes in, what stays, what's new, and what goes
/// out.
pub(crate) struct Memory {
    pub inputs: usize,
    pub cells: usize,
    pub from_input: Matrix,
    pub from_last: Matrix,
    pub constant: Vec<f32>,
}

/// What a memory has at one frame.
pub(crate) struct Recall {
    pub out: Vec<f32>,
    cell: Vec<f32>,
    input: Vec<f32>,
    gates: Vec<f32>,
}

impl Recall {
    pub fn reset(&mut self) {
        self.out.fill(0.0);
        self.cell.fill(0.0);
    }
}

impl Memory {
    pub fn empty(&self) -> Recall {
        let zeros = |count| vec![0.0; count];
        Recall {
            out: zeros(self.cells),
            cell: zeros(self.cells),
            input: zeros(4 * self.cells),
            gates: zeros(4 * self.cells),
        }
    }

    /// Takes the next frame.
    pub fn hear(&self, input: &[f32], recall: &mut Recall) {
        self.listen(input, &mut recall.input);
        recall.gates.copy_from_slice(&recall.input);
        self.step(recall);
    }

    /// Writes the part of the gates that comes from the frame alone.
    pub fn listen(&self, input: &[f32], gates: &mut [f32]) {
        gates.copy_from_slice(&self.constant);
        self.from_input.add_product(gates, input);
    }

    /// Goes on by one frame, with what `listen` wrote for it.
    pub fn go_on(&self, heard: &[f32], recall: &mut Recall) {
        recall.gates.copy_from_slice(heard);
        self.step(recall);
    }

    fn step(&self, recall: &mut Recall) {
        let Recall {
            out, cell, gates, ..
        } = recall;
        self.from_last.add_product(gates, out);
        let (come, rest) = gates.split_at(self.cells);
        let (stay, rest) = rest.split_at(self.cells);
        let (fresh, leave) = rest.split_at(self.cells);
        for i in 0..self.cells {
            cell[i] = open(stay[i]) * cell[i] + open(come[i]) * tanh(fresh[i]);
            out[i] = open(leave[i]) * tanh(cell[i]);
        }
    }
}

fn open(x: f32) -> f32 {
    (1.0 / (1.0 + (-f64::from(x)).exp())) as f32
}

fn tanh(x: f32) -> f32 {
    f64::from(x).tanh() as f32
}

/// The product of two rows of numbers. It has four sums, because one alone would wait for each
/// addition before the next.
pub(crate) fn dot(a: &[f32], b: &[f32]) -> f32 {
    let mut sums = [0.0f32; 4];
    let ((a, a_left), (b, b_left)) = (a.as_chunks::<4>(), b.as_chunks::<4>());
    let left = a_left.iter().zip(b_left);
    for (a, b) in a.iter().zip(b) {
        for i in 0..4 {
            sums[i] += a[i] * b[i];
        }
    }
    left.fold(sums[0], |sum, (a, b)| sum + a * b) + sums[1] + sums[2] + sums[3]
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_matrix_has_a_row_for_each_number_that_goes_out() {
        let rows: Vec<f32> = (1..=12).map(|value| value as f32).collect();
        let mut out = [100.0, 200.0];
        // Six numbers come in, so that four go together and two are left.
        Matrix::new(2, &rows).add_product(&mut out, &[1.0, 10.0, 100.0, 1.0, 0.0, 2.0]);
        assert_eq!(
            out,
            [
                100.0 + 1.0 + 20.0 + 300.0 + 4.0 + 12.0,
                200.0 + 7.0 + 80.0 + 900.0 + 10.0 + 24.0
            ]
        );
    }

    #[test]
    fn a_product_counts_all_numbers() {
        let a: Vec<f32> = (1..=7).map(|value| value as f32).collect();
        assert_eq!(dot(&a, &a), 140.0);
    }
}
