//! The levels of the tracks between two lines of the screen. A source sends one about every
//! 50 ms, and a line can cover several of them. A person must see the highest one, because a
//! clip is often one hit of a drum.

use crate::numbers::real;

/// The level of a track without any signal. JSON has no number for the true one.
pub const SILENCE: f64 = -144.5;

/// What arrived since the last line of the screen.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Loudness {
    /// Absent until something arrived.
    pub peaks: Option<Vec<f64>>,
    /// The sum of the mean squares. An interface that measures itself gives none.
    squares: Vec<f64>,
    /// How many there are.
    count: i64,
    /// A line had these levels. The next ones replace them. Until then they stay, because a
    /// line can come between two levels.
    pub shown: bool,
}

impl Loudness {
    /// Returns the loudness of one line of a source. `rms` is in dBFS, and can be empty.
    pub fn measured(peaks: &[f64], rms: &[f64]) -> Self {
        let squares = if rms.len() == peaks.len() { rms } else { &[] };
        Self {
            peaks: Some(peaks.into()),
            squares: squares
                .iter()
                .map(|level| 10_f64.powf(level / 10.0))
                .collect(),
            count: 1,
            shown: false,
        }
    }

    pub fn peaks(&self) -> &[f64] {
        self.peaks.as_deref().unwrap_or_default()
    }

    /// Adds what arrived later.
    pub fn add(&mut self, later: &Self) {
        let Some(news) = &later.peaks else {
            return;
        };
        match &mut self.peaks {
            Some(peaks)
                if !self.shown
                    && peaks.len() == news.len()
                    && self.squares.len() == later.squares.len() =>
            {
                for (peak, news) in peaks.iter_mut().zip(news) {
                    *peak = peak.max(*news);
                }
                for (square, news) in self.squares.iter_mut().zip(&later.squares) {
                    *square += news;
                }
                self.count += later.count;
            }
            _ => {
                *self = Self {
                    shown: false,
                    ..later.clone()
                }
            }
        }
    }

    /// Returns the mean of a track in dBFS, and nothing when the source gives none.
    pub fn rms(&self, track: usize) -> Option<f64> {
        let square = self.squares.get(track).filter(|_| self.count > 0)?;
        Some(tenth(
            (10.0 * (square / real(self.count)).log10()).max(SILENCE),
        ))
    }
}

/// Rounds to what a person can see. A smaller change needs no line.
pub fn tenth(level: f64) -> f64 {
    (level * 10.0).round() / 10.0
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_line_has_the_highest_peak_since_the_last() {
        let mut levels = Loudness::default();
        for peaks in [[-20.0, -30.0], [-0.05, -40.0], [-25.0, -35.0]] {
            levels.add(&Loudness::measured(&peaks, &[-10.0, -20.0]));
        }
        assert_eq!(levels.peaks(), [-0.05, -30.0]);
        assert_eq!(levels.rms(1), Some(-20.0));

        // They stay after the line, until others come.
        levels.shown = true;
        assert_eq!(levels.peaks(), [-0.05, -30.0]);
        levels.add(&Loudness::measured(&[-50.0, -60.0], &[]));
        assert_eq!((levels.peaks(), levels.rms(0)), (&[-50.0, -60.0][..], None));
    }
}
