//! Translates the times of another machine's program to the clock of this one.
//!
//! Each line of the program has its own time. The difference between that and the line's
//! arrival is the offset of the two clocks and the delay of the line. The delay is never
//! negative, so the smallest difference is the closest one. Two clocks also drift apart, by up
//! to a few milliseconds a minute, so a difference counts only for a while.

use crate::time::{Span, Time};

/// How long a difference counts, if nobody says something else.
const USUAL_WINDOW: Span = Span::seconds(30);

#[derive(Clone, Debug)]
pub struct RemoteClock {
    /// The smallest differences of the present window and of the one before.
    now: Option<Span>,
    before: Option<Span>,
    started: Time,
    window: Span,
}

impl Default for RemoteClock {
    fn default() -> Self {
        Self::with_window(USUAL_WINDOW)
    }
}

impl RemoteClock {
    pub fn with_window(window: Span) -> Self {
        Self {
            now: None,
            before: None,
            started: Time::NEVER,
            window,
        }
    }

    /// Takes a line's own time and its arrival, both since some moment of their clocks.
    pub fn hear(&mut self, remote: Span, arrival: Span, at: Time) {
        if self.now.is_none() || at - self.started >= self.window {
            self.before = self.now.take();
            self.started = at;
        }
        let offset = arrival - remote;
        self.now = Some(self.now.map_or(offset, |now| now.min(offset)));
    }

    /// Returns a time of the other program on this clock.
    pub fn local(&self, remote: Span) -> Span {
        let offset = self.now.unwrap_or_default();
        remote + self.before.map_or(offset, |before| before.min(offset))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_fastest_line_has_the_time() {
        let mut clock = RemoteClock::default();
        let mut at = Time::from_nanoseconds(1_797_883_200_000_000_000);
        let line = |delay| Span::seconds(5) + Span::millis(delay);
        for delay in [40, 3, 90] {
            clock.hear(Span::seconds(1), line(delay), at);
        }
        assert_eq!(clock.local(Span::seconds(2)), Span::millis(6003));

        // After a drift, the old offset counts for two windows at most.
        for _ in 0..3 {
            at = at + USUAL_WINDOW;
            clock.hear(Span::seconds(1), line(20), at);
        }
        assert_eq!(clock.local(Span::seconds(2)), Span::millis(6020));
    }
}
