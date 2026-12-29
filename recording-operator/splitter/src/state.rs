//! What `GET /state` says: a line for each moment, with the peaks since the
//! line before.

use std::collections::VecDeque;
use std::sync::{Arc, Condvar, Mutex, PoisonError};
use std::time::Duration;

use serde::Serialize;

/// The lines that wait for a slow client. It gets the peaks of all of them
/// in one line. That's 10 seconds of the most frequent ones.
const LINES: usize = 200;

/// The lowest peak that the state has: -80 dBFS.
const LOWEST: f32 = 1e-4;

#[derive(Clone, Copy, Debug, PartialEq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Condition {
    Loading,
    /// People hear the phone itself, and the splitter rests.
    Direct,
    Silent,
    Starting,
    Playing,
    Late,
    Failed,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Line {
    /// `CLOCK_MONOTONIC`, in milliseconds.
    pub now: u64,
    pub state: Condition,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
    /// Seconds.
    pub delay: Option<f64>,
    pub model: Option<String>,
    pub parts: Vec<Part>,
    pub song: Sides,
    pub heard: Sides,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Part {
    pub name: String,
    pub key: String,
    pub peak: Option<f64>,
    pub out: bool,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Serialize)]
pub struct Sides {
    pub left: Option<f64>,
    pub right: Option<f64>,
}

/// A peak in dBFS with one decimal, or `None` when it's too low to show.
pub fn to_dbfs(peak: f32) -> Option<f64> {
    // Adding zero turns -0.0 into 0.0.
    (peak > LOWEST)
        .then(|| (20.0 * f64::from(peak.min(f32::MAX)).log10() * 10.0).round() / 10.0 + 0.0)
}

fn louder(a: Option<f64>, b: Option<f64>) -> Option<f64> {
    match (a, b) {
        (Some(a), Some(b)) => Some(a.max(b)),
        (a, b) => a.or(b),
    }
}

impl Line {
    /// A line of a splitter that plays nothing.
    pub fn quiet(state: Condition, message: Option<String>) -> Self {
        Self {
            now: 0,
            state,
            message,
            delay: None,
            model: None,
            parts: Vec::new(),
            song: Sides::default(),
            heard: Sides::default(),
        }
    }

    /// Whether nothing but the time is different, and nothing sounds. Such a
    /// line isn't worth sending 20 times a second.
    pub fn says_no_more_than(&self, last: &Self) -> bool {
        let is_quiet = self.song == Sides::default() && self.heard == Sides::default();
        is_quiet
            && Self {
                now: last.now,
                ..self.clone()
            } == *last
    }

    /// Adds the peaks of an earlier line.
    fn add(&mut self, earlier: &Self) {
        let sides = |now: &mut Sides, earlier: &Sides| {
            now.left = louder(now.left, earlier.left);
            now.right = louder(now.right, earlier.right);
        };
        sides(&mut self.song, &earlier.song);
        sides(&mut self.heard, &earlier.heard);
        for (part, earlier) in self.parts.iter_mut().zip(&earlier.parts) {
            part.peak = louder(part.peak, earlier.peak);
        }
    }
}

/// The newest lines, for every client.
#[derive(Clone, Default)]
pub struct Board(Arc<(Mutex<Lines>, Condvar)>);

#[derive(Default)]
struct Lines {
    /// How many lines there have been.
    count: u64,
    newest: VecDeque<Line>,
    is_closed: bool,
}

impl Board {
    pub fn publish(&self, line: Line) {
        let (lines, changed) = &*self.0;
        let mut lines = lines.lock().unwrap_or_else(PoisonError::into_inner);
        lines.count += 1;
        lines.newest.push_back(line);
        if lines.newest.len() > LINES {
            lines.newest.pop_front();
        }
        changed.notify_all();
    }

    /// Ends every client's stream.
    pub fn close(&self) {
        let (lines, changed) = &*self.0;
        lines
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .is_closed = true;
        changed.notify_all();
    }

    /// Returns the newest line, with the peaks of every line that the client
    /// missed, once there is one after the first `seen`. Returns `None` when
    /// the splitter ends, or when no line comes within `limit`.
    pub fn next(&self, seen: &mut u64, limit: Duration) -> Option<Line> {
        let (lines, changed) = &*self.0;
        let lines = lines.lock().unwrap_or_else(PoisonError::into_inner);
        let (lines, _) = changed
            .wait_timeout_while(lines, limit, |lines| {
                lines.count <= *seen && !lines.is_closed
            })
            .unwrap_or_else(PoisonError::into_inner);
        if lines.is_closed || lines.count <= *seen {
            return None;
        }
        // A new client hasn't missed anything.
        let missed = if *seen == 0 { 1 } else { lines.count - *seen };
        *seen = lines.count;
        let mut newest = lines.newest.iter().rev();
        let mut line = newest.next()?.clone();
        // The peaks of the phone itself aren't those of the song that is split.
        let is_direct = |line: &Line| line.state == Condition::Direct;
        let mode = is_direct(&line);
        let missed = newest.take(missed as usize - 1);
        for earlier in missed.take_while(|earlier| is_direct(earlier) == mode) {
            line.add(earlier);
        }
        Some(line)
    }
}

#[cfg(test)]
pub mod tests {
    use super::*;
    use crate::model;

    pub fn line(state: Condition, peak: Option<f64>) -> Line {
        let part = |part: &model::Part| Part {
            name: part.name.clone(),
            key: part.key.clone(),
            peak,
            out: false,
        };
        let sides = Sides {
            left: peak,
            right: None,
        };
        Line {
            now: 81_234_000,
            model: Some("htdemucs_6s".into()),
            parts: model::tests::example().parts.iter().map(part).collect(),
            song: sides,
            heard: sides,
            ..Line::quiet(state, None)
        }
    }

    #[test]
    fn a_line_has_the_form_of_the_examples() {
        let examples: Vec<&str> = include_str!("../testdata/state.jsonl").lines().collect();
        let mut loading = line(Condition::Loading, None);
        loading.message = Some("The model is loading".into());
        assert_eq!(serde_json::to_string(&loading).unwrap(), examples[0]);

        let peaks = [-14.2, -15.8, -24.9, -17.2, -19.6];
        let mut playing = line(Condition::Playing, None);
        playing.now = 81_258_900;
        playing.delay = Some(6.5);
        for (part, peak) in playing.parts.iter_mut().zip(peaks) {
            part.peak = Some(peak);
            part.out = ["vocals", "guitar"].contains(&part.name.as_str());
        }
        (playing.song.left, playing.song.right) = (Some(-8.1), Some(-8.4));
        (playing.heard.left, playing.heard.right) = (Some(-10.2), Some(-10.0));
        assert_eq!(serde_json::to_string(&playing).unwrap(), examples[3]);

        let mut direct = line(Condition::Direct, None);
        direct.now = 81_332_000;
        for part in &mut direct.parts {
            part.out = ["vocals", "guitar"].contains(&part.name.as_str());
        }
        (direct.song.left, direct.song.right) = (Some(-8.1), Some(-8.4));
        assert_eq!(serde_json::to_string(&direct).unwrap(), examples[8]);
    }

    #[test]
    fn a_peak_is_in_decibels_and_silence_is_null() {
        for (peak, want) in [
            (1.0, Some(0.0)),
            (0.5, Some(-6.0)),
            (2.0, Some(6.0)),
            (0.0001, None),
            (0.0, None),
            (f32::NAN, None),
        ] {
            assert_eq!(to_dbfs(peak), want, "of {peak}");
        }
        assert!(to_dbfs(f32::INFINITY).unwrap().is_finite());
    }

    #[test]
    fn a_client_that_missed_lines_gets_their_highest_peaks() {
        let board = Board::default();
        for peak in [Some(-1.0), None, Some(-20.0)] {
            board.publish(line(Condition::Playing, peak));
        }
        let mut seen = 0;
        let next = |seen: &mut u64| board.next(seen, Duration::ZERO).map(|line| line.song.left);
        assert_eq!(next(&mut seen), Some(Some(-20.0)));
        assert_eq!(next(&mut seen), None);
        for peak in [Some(-9.0), Some(-3.0), None] {
            board.publish(line(Condition::Playing, peak));
        }
        assert_eq!(next(&mut seen), Some(Some(-3.0)));
        board.publish(line(Condition::Playing, None));
        assert_eq!(next(&mut seen), Some(None));
        board.close();
        assert_eq!(next(&mut 0), None);
    }

    #[test]
    fn a_client_that_missed_the_change_of_the_mode_gets_no_peak_from_before() {
        for (before, after) in [
            (Condition::Direct, Condition::Starting),
            (Condition::Playing, Condition::Direct),
        ] {
            let board = Board::default();
            let mut seen = 0;
            board.publish(line(before, None));
            board.next(&mut seen, Duration::ZERO);
            board.publish(line(before, Some(-3.0)));
            board.publish(line(after, Some(-20.0)));
            board.publish(line(after, None));
            let newest = board.next(&mut seen, Duration::ZERO).unwrap();
            assert_eq!(newest.song.left, Some(-20.0), "{before:?}, {after:?}");
            assert_eq!(newest.parts[0].peak, Some(-20.0));
        }
    }

    #[test]
    fn a_client_that_missed_too_many_lines_gets_the_ones_that_are_left() {
        let board = Board::default();
        let mut seen = 0;
        board.publish(line(Condition::Playing, Some(0.0)));
        board.next(&mut seen, Duration::ZERO).unwrap();
        for _ in 0..2 * LINES {
            board.publish(line(Condition::Playing, Some(-5.0)));
        }
        let line = board.next(&mut seen, Duration::ZERO).unwrap();
        assert_eq!((line.parts[0].peak, seen), (Some(-5.0), 401));
    }

    #[test]
    fn only_a_line_with_sound_or_news_is_worth_sending() {
        let silent = line(Condition::Silent, None);
        let later = Line {
            now: 81_234_050,
            ..silent.clone()
        };
        assert!(later.says_no_more_than(&silent));
        assert!(!line(Condition::Starting, None).says_no_more_than(&silent));
        let loud = line(Condition::Playing, Some(-3.0));
        assert!(!loud.says_no_more_than(&loud));
    }
}
