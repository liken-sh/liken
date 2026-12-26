//! The length of the session, counted between the lines of the stream.
//!
//! A line says how long the session was when `control` last asked the
//! recorder. The screen counts on from there, so the seconds change at an
//! even pace however the lines arrive.

/// How far the count may be ahead of a line before the line wins, in
/// seconds. A line that arrives late, or that has the length from a moment
/// ago, is behind by less than this.
const TOLERANCE: f64 = 1.0;

/// How long the count goes on after the last new length, in seconds. The
/// recorder says a new one every second. When it stops, nobody knows how
/// long the session is, so the count stands still.
const PATIENCE: f64 = 5.0;

/// The running count of one session.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Elapsed {
    /// The length in the last line that had a new one.
    heard: f64,
    /// The length of the session at second 0 of the screen's clock.
    offset: f64,
    /// When the last new length arrived.
    heard_at: f64,
}

impl Elapsed {
    pub fn new(seconds: f64, at: f64) -> Self {
        Self {
            heard: seconds,
            offset: seconds - at,
            heard_at: at,
        }
    }

    /// Takes the length from a line that arrived at second `at`.
    ///
    /// A line that repeats the length of the line before it says nothing new
    /// about the time, because `control` sends a line for each new level but
    /// learns the length less often. Every other line can only be late, so
    /// the one with the greatest offset is the most exact.
    pub fn hear(&mut self, seconds: f64, at: f64) {
        if seconds == self.heard {
            return;
        }
        let offset = seconds - at;
        if offset > self.offset || offset < self.offset - TOLERANCE {
            self.offset = offset;
        }
        self.heard = seconds;
        self.heard_at = at;
    }

    /// The first sample on the screen's clock, independent of when the
    /// digits stop advancing while we wait for another report.
    pub fn start(&self) -> f64 {
        -self.offset
    }

    /// The length of the session at second `at`.
    pub fn at(&self, at: f64) -> f64 {
        self.offset + at.min(self.heard_at + PATIENCE)
    }

    /// The second on the screen's clock at which the shown digits change, or
    /// `None` when only a new length changes them.
    pub fn next_change(&self, at: f64) -> Option<f64> {
        let shown = self.at(at).max(0.0);
        let next = at + (shown.floor() + 1.0 - shown);
        (next <= self.heard_at + PATIENCE).then_some(next)
    }
}

/// A length as `M:SS`, or as `H:MM:SS` from an hour on.
pub fn text(seconds: f64) -> String {
    // A float that rounds down to just under a whole second would show the
    // second before it, on the frame that was scheduled for the change.
    let whole = (seconds + 1e-6).max(0.0) as u64;
    let (hours, minutes, seconds) = (whole / 3600, whole / 60 % 60, whole % 60);
    if hours == 0 {
        format!("{minutes}:{seconds:02}")
    } else {
        format!("{hours}:{minutes:02}:{seconds:02}")
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_length_has_hours_only_when_it_needs_them() {
        let cases = [
            (0.0, "0:00"),
            (83.4, "1:23"),
            (3599.9, "59:59"),
            (3600.0, "1:00:00"),
            (7261.5, "2:01:01"),
            (36_000.0, "10:00:00"),
            (-1.0, "0:00"),
        ];
        for (seconds, want) in cases {
            assert_eq!(text(seconds), want);
        }
    }

    #[test]
    fn the_count_goes_on_between_lines() {
        let elapsed = Elapsed::new(83.4, 10.0);
        assert_eq!(text(elapsed.at(10.5)), "1:23");
        assert_eq!(text(elapsed.at(10.7)), "1:24");
    }

    #[test]
    fn a_repeated_length_does_not_hold_the_count_back() {
        let mut elapsed = Elapsed::new(83.0, 10.0);
        elapsed.hear(83.0, 10.9);
        assert_eq!(elapsed.at(12.0), 85.0);
    }

    #[test]
    fn a_late_line_does_not_turn_the_count_back() {
        let mut elapsed = Elapsed::new(83.0, 10.0);
        elapsed.hear(84.0, 11.3);
        assert_eq!(elapsed.at(12.0), 85.0);
    }

    #[test]
    fn a_line_that_is_ahead_moves_the_count() {
        let mut elapsed = Elapsed::new(83.0, 10.0);
        elapsed.hear(84.5, 11.0);
        assert_eq!(elapsed.at(11.0), 84.5);
    }

    #[test]
    fn a_line_that_is_far_behind_wins() {
        let mut elapsed = Elapsed::new(83.0, 10.0);
        elapsed.hear(84.0, 20.0);
        assert_eq!(elapsed.at(20.0), 84.0);
    }

    #[test]
    fn the_next_change_is_the_next_whole_second() {
        let elapsed = Elapsed::new(83.25, 10.0);
        assert_eq!(elapsed.next_change(10.0), Some(10.75));
        assert_eq!(text(elapsed.at(10.75)), "1:24");
        assert_eq!(elapsed.next_change(10.75), Some(11.75));
    }

    #[test]
    fn the_count_stands_still_five_seconds_after_the_last_new_length() {
        let mut elapsed = Elapsed::new(83.0, 10.0);
        for second in 11..60 {
            elapsed.hear(83.0, f64::from(second));
        }
        assert_eq!(elapsed.at(14.0), 87.0);
        assert_eq!(elapsed.at(60.0), 88.0);
        assert_eq!(elapsed.next_change(15.0), None);

        elapsed.hear(133.0, 60.0);
        assert_eq!(elapsed.at(61.0), 134.0);
    }
}
