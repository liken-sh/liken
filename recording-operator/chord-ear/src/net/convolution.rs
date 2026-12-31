//! A convolution makes each number of a frame from the 3 by 3 numbers around it, in all planes of
//! the frame below. A plane is one row of bins, and a frame has its planes one after the other.
//! Each plane has an empty bin at both ends, so that no loop asks where the end is.

pub(crate) struct Convolution {
    /// How many planes come in, and how many go out.
    pub from: usize,
    pub to: usize,
    pub weights: Vec<[f32; 9]>,
    pub constant: Vec<f32>,
}

impl Convolution {
    /// Writes a frame from the frames before, at, and after it. Planes of `out` are as wide as
    /// those of the others, or two bins narrower when the convolution doesn't go over the ends.
    pub fn run(&self, out: &mut [f32], before: &[f32], at: &[f32], after: &[f32]) {
        let (wide, narrow) = (at.len() / self.from, out.len() / self.to);
        let over = (wide - narrow) / 2;
        let planes = out.chunks_exact_mut(narrow);
        for ((row, weights), &constant) in planes
            .zip(self.weights.chunks_exact(self.from))
            .zip(&self.constant)
        {
            let row = &mut row[1..narrow - 1];
            row.fill(constant);
            for (from, weights) in weights.iter().enumerate() {
                let plane = from * wide + over;
                add(
                    row,
                    &before[plane..],
                    &at[plane..],
                    &after[plane..],
                    weights,
                );
            }
        }
    }
}

/// This is where nearly all the time goes. Each slice has the length of `out`, so the loop has no
/// checks of the bounds, and the compiler does several bins at once.
fn add(out: &mut [f32], before: &[f32], at: &[f32], after: &[f32], w: &[f32; 9]) {
    let n = out.len();
    let (a0, a1, a2) = (&before[..n], &before[1..][..n], &before[2..][..n]);
    let (b0, b1, b2) = (&at[..n], &at[1..][..n], &at[2..][..n]);
    let (c0, c1, c2) = (&after[..n], &after[1..][..n], &after[2..][..n]);
    for i in 0..n {
        out[i] += (a0[i] * w[0] + a1[i] * w[1] + a2[i] * w[2])
            + (b0[i] * w[3] + b1[i] * w[4] + b2[i] * w[5])
            + (c0[i] * w[6] + c1[i] * w[7] + c2[i] * w[8]);
    }
}

const SELU_SLOPE: f32 = 1.0507009873554805_f64 as f32;
const SELU_DEPTH: f32 = (1.0507009873554805_f64 * 1.6732632423543772) as f32;

/// The SELU function.
pub(crate) fn bend(x: f32) -> f32 {
    if x > 0.0 {
        SELU_SLOPE * x
    } else {
        SELU_DEPTH * (exp(x) - 1.0)
    }
}

/// e to the power of a number that isn't above 0. A power of two comes from the bits of the
/// result, and the rest from a series. It's off by less than a millionth, and faster than
/// `f32::exp`.
pub(crate) fn exp(x: f32) -> f32 {
    if x < -80.0 {
        return 0.0;
    }
    // Together the logarithm of 2.
    const HIGH: f32 = 0.693359375_f64 as f32;
    const LOW: f32 = -2.12194440e-4_f64 as f32;
    let twos = (x * std::f32::consts::LOG2_E - 0.5) as i32;
    let whole = twos as f32;
    let rest = x - whole * HIGH - whole * LOW;
    let series = 1.0
        + rest
            * (1.0
                + rest
                    * (1.0 / 2.0
                        + rest
                            * (1.0 / 6.0
                                + rest
                                    * (1.0 / 24.0 + rest * (1.0 / 120.0 + rest * (1.0 / 720.0))))));
    series * f32::from_bits(((twos + 127) as u32) << 23)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_quick_exponential_is_right_to_a_millionth() {
        for step in 0..=8000 {
            let x = step as f32 / -100.0;
            let want = f64::from(x).exp();
            assert!(
                (f64::from(exp(x)) - want).abs() <= want * 1e-6,
                "{x}: {} and not {want}",
                exp(x)
            );
        }
        assert_eq!(exp(-81.0), 0.0);
    }

    #[test]
    fn a_convolution_sums_its_neighborhood() {
        // Two planes of three bins come in, and one goes out.
        let convolution = Convolution {
            from: 2,
            to: 1,
            weights: vec![
                [1.0, 2.0, 3.0, 4.0, 5.0, 6.0, 7.0, 8.0, 9.0],
                [0.0, 0.0, 0.0, 0.0, 10.0, 0.0, 0.0, 0.0, 0.0],
            ],
            constant: vec![0.5],
        };
        let mut out = [0.0; 5];
        let before = [0.0, 1.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0];
        let at = [0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 1.0, 1.0, 1.0, 0.0];
        let after = [0.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0];
        convolution.run(&mut out, &before, &at, &after);
        assert_eq!(
            out,
            [
                0.0,
                0.5 + 2.0 + 6.0 + 10.0,
                0.5 + 1.0 + 5.0 + 9.0 + 10.0,
                0.5 + 4.0 + 8.0 + 10.0,
                0.0
            ]
        );
    }
}
