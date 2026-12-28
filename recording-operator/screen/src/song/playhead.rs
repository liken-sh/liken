//! Where a song is between two lines.

use crate::contract::Chart;

/// How far the count may be from a line before the line wins, in seconds. A
/// line can be late, and a jump back would be visible.
const TOLERANCE: f64 = 0.05;

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Playhead {
    /// The place at second `since` of control's clock.
    place: f64,
    since: f64,
    runs: bool,
}

impl Playhead {
    pub fn hear(old: Option<Self>, chart: &Chart, now: f64) -> Self {
        let new = Self {
            place: chart.position,
            since: now,
            runs: chart.runs,
        };
        old.filter(|old| old.runs && new.runs && (old.at(now) - new.place).abs() <= TOLERANCE)
            .unwrap_or(new)
    }

    pub fn at(&self, now: f64) -> f64 {
        if self.runs {
            self.place + (now - self.since)
        } else {
            self.place
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn chart(position: f64, runs: bool) -> Chart {
        let chart = serde_json::json!({
            "from": 0, "to": 60, "position": position, "place": 0, "runs": runs,
            "sampleRate": 48000,
        });
        serde_json::from_value(chart).unwrap()
    }

    #[test]
    fn the_place_moves_on_evenly_between_lines_that_are_not() {
        let mut head = Playhead::hear(None, &chart(10., true), 100.);
        assert_eq!(head.at(100.5), 10.5);
        head = Playhead::hear(Some(head), &chart(10.98, true), 101.);
        assert_eq!(head.at(101.), 11., "a late line");
        head = Playhead::hear(Some(head), &chart(3., true), 102.);
        assert_eq!(head.at(102.5), 3.5, "somebody moved");
    }

    #[test]
    fn a_song_that_stops_stands_at_its_place() {
        let head = Playhead::hear(None, &chart(10., true), 100.);
        let head = Playhead::hear(Some(head), &chart(0., false), 101.);
        assert_eq!(head.at(109.), 0.);
    }
}
