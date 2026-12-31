//! How loud the last seconds were.

/// Measures each plane against its average and its spread in the last frames.
pub(crate) struct Norm {
    frames: usize,
    planes: usize,
    count: usize,
    position: usize,
    /// Rings of `frames` rows, with a number for each plane.
    means: Vec<f32>,
    squares: Vec<f32>,
    /// The sum of the means in the ring, and then of the squares.
    sums: Vec<f64>,
}

impl Norm {
    pub fn new(planes: usize, frames: usize) -> Self {
        Self {
            frames,
            planes,
            count: 0,
            position: 0,
            means: vec![0.0; planes * frames],
            squares: vec![0.0; planes * frames],
            sums: vec![0.0; 2 * planes],
        }
    }

    pub fn reset(&mut self) {
        (self.count, self.position) = (0, 0);
        self.means.fill(0.0);
        self.squares.fill(0.0);
        self.sums.fill(0.0);
    }

    /// Adds a plane of the newest frame, and returns the average and the variance.
    pub fn hear(&mut self, plane: usize, values: &[f32]) -> (f64, f64) {
        let (mut sum, mut square) = (0.0f32, 0.0f32);
        for value in values {
            sum += value;
            square += value * value;
        }
        let at = self.position * self.planes + plane;
        let (mean, spread) = (sum / values.len() as f32, square / values.len() as f32);
        self.sums[plane] += f64::from(mean) - f64::from(self.means[at]);
        self.sums[self.planes + plane] += f64::from(spread) - f64::from(self.squares[at]);
        (self.means[at], self.squares[at]) = (mean, spread);
        let frames = (self.count + 1).min(self.frames) as f64;
        let average = self.sums[plane] / frames;
        (
            average,
            (self.sums[self.planes + plane] / frames - average * average).max(0.0),
        )
    }

    /// Brings a frame to the level of the last seconds, and makes loud bins count less.
    pub fn compress(&mut self, frame: &mut [f32]) {
        let (_, variance) = self.hear(0, frame);
        self.next();
        let scale = 3.0 / (variance.sqrt() + 1e-6);
        for value in frame {
            *value = (f64::from(*value) * scale).ln_1p() as f32;
        }
    }

    pub fn next(&mut self) {
        self.count += 1;
        self.position = (self.position + 1) % self.frames;
    }
}
