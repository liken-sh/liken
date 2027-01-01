//! Where the bar of the clock is. The conductor says each bar as it begins, and the page
//! counts the beats from there with the tempo. The line comes through a network and the page
//! is drawn a moment later, so a beat is about right for somebody who looks for their place,
//! and no more.

use recording::Tempo;
use serde::Deserialize;

use super::length_of_bar;
use crate::numbers::{real, whole};
use crate::time::{Span, Time};

/// What the conductor says that the clock does (`recorder/CONDUCTOR.md`).
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum Going {
    /// Nobody knows it, as without a connection.
    #[default]
    #[serde(rename = "")]
    Unknown,
    Stopped,
    Starting,
    Running,
    Stopping,
    /// The program beside the conductor has no connection to it. Nobody knows then what the
    /// clock does.
    Connecting,
    /// A conductor that is newer than this program can do more.
    #[serde(other)]
    Other,
}

/// One line of the conductor's `GET /state`.
#[derive(Clone, Debug, PartialEq, Deserialize)]
pub struct ClockLine {
    pub state: Going,
    /// The `startAt` of the last start.
    #[serde(default)]
    pub run: String,
    #[serde(default)]
    pub reason: String,
    #[serde(default)]
    pub message: String,
    #[serde(flatten)]
    pub tempo: Tempo,
    pub bar: Option<ClockBar>,
    /// It's there while the count-in has no end.
    #[serde(default)]
    pub listening: Option<ClockListens>,
}

/// The beat of a count-in without an end, from 1.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Deserialize)]
pub struct ClockListens {
    pub beat: i64,
}

/// The bar that plays. 0 is the count-in.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Deserialize)]
pub struct ClockBar {
    #[serde(default)]
    pub number: i64,
}

/// The part of a beat for which the last beat of a bar stays when the next bar isn't there
/// yet. After that, nobody knows where the beat is.
const LATE_BAR: f64 = 0.5;

/// How long a clock that ran counts as one that runs when nobody hears it any more. Its
/// conductor goes on without the program beside it and without a network. A conductor that
/// starts again takes some seconds, and says what it does then.
const GOES_UNHEARD: Span = Span::seconds(15);

const LEAST: Span = Span::millis(1);

/// What the lines of one connection say together.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(Deserialize), serde(default, rename_all = "camelCase"))]
pub struct ClockHearing {
    pub state: Going,
    pub run: String,
    pub reason: String,
    pub message: String,
    pub tempo: Tempo,
    /// It's -1 while nobody knows it.
    pub bar: i64,
    /// How much of the bar was over at the time `beats_at`, in beats. That time is missing
    /// while nobody knows, because the first line of a connection can come in the middle of a
    /// bar.
    pub beats: f64,
    pub beats_at: Time,
    /// The beat of a count-in without an end, from 1, and 0 in any other bar. Each of these beats
    /// is a bar of its own.
    pub listening: i64,
    /// When a clock that goes was heard last. It's missing while somebody hears it.
    pub lost_at: Time,
    /// The program beside the conductor has no connection to it, so it can't pass on a stop
    /// yet.
    pub deaf: bool,
    /// The end of the last bar of a clock that nobody hears.
    pub ends_at: Time,
}

impl ClockHearing {
    /// Takes the end of the connection.
    pub fn lose(&mut self, now: Time) {
        if !matches!(self.state, Going::Starting | Going::Running) {
            *self = Self::default();
            return;
        }
        if self.lost_at.is_never() {
            self.lost_at = now;
        }
        (self.bar, self.beats_at) = (-1, Time::NEVER);
    }

    /// What somebody knows about the clock now.
    pub fn at(self, now: Time) -> Self {
        if !self.lost_at.is_never() && now - self.lost_at >= GOES_UNHEARD {
            return Self::default();
        }
        self
    }

    /// What an unheard clock does whose start is gone since a time. The program beside the
    /// conductor reads the Recorder without us, so the clock plays the bar to its end and
    /// stops.
    pub fn unwanted(mut self, since: Time, now: Time) -> Self {
        if self.lost_at.is_never() || self.deaf || since.is_never() {
            return self;
        }
        let ends = since + length_of_bar(self.tempo);
        if now >= ends {
            return Self {
                state: Going::Stopped,
                run: self.run,
                bar: -1,
                ..Self::default()
            };
        }
        (self.state, self.lost_at, self.ends_at) = (Going::Stopping, Time::NEVER, ends);
        self
    }

    pub fn hear(&mut self, line: ClockLine, now: Time) {
        if line.state == Going::Connecting {
            self.lose(now);
            self.deaf = !self.lost_at.is_never();
            return;
        }
        let mut next = Self {
            state: line.state,
            run: line.run,
            reason: line.reason,
            message: line.message,
            tempo: line.tempo,
            bar: -1,
            ..Self::default()
        };
        if let Some(bar) = line.bar.filter(|_| next.goes()) {
            next.bar = bar.number;
            next.listening = line.listening.map_or(0, |listens| listens.beat);
            if self.state == Going::Unknown || !self.lost_at.is_never() {
                // The bar began at some time before this line.
            } else if self.run != next.run
                || self.bar != next.bar
                || self.listening != next.listening
            {
                next.beats_at = now;
            } else if !self.beats_at.is_never() {
                (next.beats, next.beats_at) = (self.over(now), now);
            }
        }
        *self = next;
    }

    /// Whether the clock runs, or will in a moment.
    pub fn goes(&self) -> bool {
        matches!(
            self.state,
            Going::Starting | Going::Running | Going::Stopping
        )
    }

    /// How much of the bar is over, in beats.
    pub fn over(&self, now: Time) -> f64 {
        self.beats
            + (now - self.beats_at).as_seconds().max(0.0) * self.tempo.beats_per_minute / 60.0
    }

    /// How many beats of this start were over at a time, and nothing while nobody knows it. Bar 1
    /// begins at 0, and so does a count-in without an end.
    pub fn place_at(&self, at: Time) -> Option<f64> {
        if !self.counts() || self.bar < 0 {
            return None;
        }
        let before = if self.listening > 0 {
            self.listening - 1
        } else {
            (self.bar - 1) * self.tempo.beats
        };
        let since = (at - self.beats_at).as_seconds() * self.tempo.beats_per_minute / 60.0;
        Some(real(before) + self.beats + since)
    }

    /// Whether somebody can count the beats.
    pub fn counts(&self) -> bool {
        !self.beats_at.is_never() && self.tempo.beats_per_minute > 0.0 && self.tempo.beats > 0
    }

    /// The beat that plays, from 1, and 0 while nobody knows it.
    pub fn beat(&self, now: Time) -> i64 {
        if !self.counts() {
            return 0;
        }
        let over = self.over(now);
        if over >= real(self.tempo.beats) + LATE_BAR {
            return 0;
        }
        whole(over.floor()).min(self.tempo.beats - 1) + 1
    }

    /// The time until [`Self::beat`] or [`Self::at`] has another result, and nothing when only
    /// a line changes them.
    pub fn next_beat(&self, now: Time) -> Option<Span> {
        if !self.lost_at.is_never() {
            return Some((self.lost_at + GOES_UNHEARD - now).max(LEAST));
        }
        if !self.ends_at.is_never() {
            return Some((self.ends_at - now).max(LEAST));
        }
        let beat = self.beat(now);
        if beat == 0 {
            return None;
        }
        let late = if beat == self.tempo.beats {
            LATE_BAR
        } else {
            0.0
        };
        let left = (real(beat) + late - self.over(now)) * 60.0 / self.tempo.beats_per_minute;
        Some(Span::millis(whole((left * 1000.0).ceil())).max(LEAST))
    }

    /// When the bar began and when it ends, and nothing while nobody knows.
    pub fn bar_times(&self) -> Option<(Time, Time)> {
        if !self.counts() {
            return None;
        }
        let from =
            self.beats_at + -Span::from_seconds(self.beats * 60.0 / self.tempo.beats_per_minute);
        Some((from, from + length_of_bar(self.tempo)))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_bar_without_a_number_is_the_count_in() {
        let line: ClockLine = serde_json::from_str(r#"{"state": "running", "bar": {}}"#).unwrap();
        assert_eq!(line.bar, Some(ClockBar { number: 0 }));
    }

    #[test]
    fn a_bar_without_a_known_place_has_no_time() {
        let mut heard = ClockHearing::default();
        assert!(heard.bar_times().is_none());
        heard.beats_at = Time::from_nanoseconds(1_797_898_502_000_000_000);
        assert!(heard.bar_times().is_none());
        heard.tempo.beats_per_minute = 90.0;
        assert!(heard.bar_times().is_none());
    }
}
