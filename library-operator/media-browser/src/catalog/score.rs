// The one number a wall in a rating order sorts by and shows: a title's
// rating out of ten. The scan writes it to the catalog's rating column, from
// the IMDb rating, or the TMDb rating of a title IMDb never scored.

use std::fmt;

/// A rating out of ten, in tenths, because one decimal is what a screen
/// shows. Two titles that show the same number are then a tie, and the sort
/// key orders them.
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub struct Score(u8);

impl Score {
    /// The score of one catalog number, and nothing for a number a site
    /// never gives: zero, or less.
    pub fn of(value: f64) -> Option<Self> {
        let tenths = (value * 10.0).round();
        (tenths >= 1.0).then(|| Self(tenths.min(100.0) as u8))
    }

    /// The whole point the score falls in: 7 for a 7.8.
    pub fn point(self) -> u8 {
        self.0 / 10
    }

    /// Whether the score is in the upper half of its point, as a 7.8 is and
    /// a 7.4 is not.
    pub fn upper(self) -> bool {
        self.0 % 10 >= 5
    }
}

impl fmt::Display for Score {
    fn fmt(&self, to: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(to, "{}.{}", self.0 / 10, self.0 % 10)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_score_reads_at_one_decimal() {
        for (value, want) in [(6.4, "6.4"), (7.348, "7.3"), (7.0, "7.0"), (10.0, "10.0")] {
            let score = Score::of(value).expect("a site gives this score");
            assert_eq!(score.to_string(), want, "{value}");
        }
    }

    #[test]
    fn a_number_no_site_gives_is_no_score() {
        for value in [0.0, -1.0, f64::NAN] {
            assert_eq!(Score::of(value), None, "{value}");
        }
    }

    #[test]
    fn a_score_falls_in_a_point_and_in_one_half_of_it() {
        for (value, point, upper) in [
            (7.0, 7, false),
            (7.4, 7, false),
            (7.5, 7, true),
            (9.9, 9, true),
        ] {
            let score = Score::of(value).expect("a site gives this score");
            assert_eq!((score.point(), score.upper()), (point, upper), "{value}");
        }
    }
}
