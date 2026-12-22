//! A part of a frame, in memory.

/// Pixels of a frame, row by row.
pub struct Pixels<'a> {
    pub values: &'a [f32],
    pub width: usize,
}

impl Pixels<'_> {
    /// The value of a pixel, or nothing outside of the part and for a pixel
    /// with no value.
    pub fn at(&self, x: i64, y: i64) -> Option<f64> {
        let column = usize::try_from(x).ok().filter(|x| *x < self.width)?;
        let row = usize::try_from(y).ok()?;
        let value = *self.values.get(row * self.width + column)?;
        value.is_finite().then_some(f64::from(value))
    }

    /// The standard deviation of the noise, from the differences between
    /// neighbors. The light of the sky and of nebulae changes little from
    /// one pixel to the next, and few pixels have stars.
    pub fn noise(&self) -> f64 {
        // Every seventh pair is enough for a median. Seven divides no common
        // width of a frame's pattern, so the pairs are from every column.
        let mut differences: Vec<f32> = self
            .values
            .windows(2)
            .step_by(7)
            .map(|pair| (pair[0] - pair[1]).abs())
            .filter(|difference| difference.is_finite())
            .collect();
        if differences.is_empty() {
            return 0.0;
        }
        let middle = differences.len() / 2;
        let (_, median, _) = differences.select_nth_unstable_by(middle, f32::total_cmp);
        // Half of the values of a normal distribution are within 0.6745
        // standard deviations, and a difference has √2 times the deviation.
        f64::from(*median) / (0.6745 * std::f64::consts::SQRT_2)
    }
}
