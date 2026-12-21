//! When a stream whose links are missing is worth replacing.
//!
//! WirePlumber links a new stream to the source, and doesn't make a link
//! again that something else deleted. Only another stream gets the link
//! back. A port without a link delivers silence, so until then the
//! recorder keeps nothing of any track.

use std::time::{Duration, Instant};

/// How long WirePlumber gets to link a new stream. It's also the shortest
/// time between two streams when each one loses its links, as when a
/// policy deletes them.
pub const LIMIT: Duration = Duration::from_secs(5);

#[derive(Debug)]
pub struct Watch {
    /// Since when every channel has been linked.
    linked_since: Option<Instant>,
    /// Until when to wait for what is missing.
    until: Option<Instant>,
}

impl Watch {
    /// `now` is the time at which the stream was opened.
    pub fn new(now: Instant) -> Self {
        Self {
            linked_since: None,
            until: Some(now + LIMIT),
        }
    }

    /// When to look again although nothing happened.
    pub fn deadline(&self) -> Option<Instant> {
        self.until
    }

    /// Returns whether to open another stream now. `linked` says whether
    /// the graph has every link, and `has_format` whether the stream knows
    /// its sample rate. PipeWire takes the format away while the graph
    /// changes its rate, and the links stay.
    pub fn observe(&mut self, linked: bool, has_format: bool, now: Instant) -> bool {
        if linked && has_format {
            self.linked_since.get_or_insert(now);
            self.until = None;
            return false;
        }
        if !linked && let Some(since) = self.linked_since.take() {
            self.until = Some(now + LIMIT);
            return now - since >= LIMIT;
        }
        now >= *self.until.get_or_insert(now + LIMIT)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Plays events, given as seconds, links, and format, and returns the
    /// times at which the stream should be replaced.
    fn replaced_at(events: &[(u64, bool, bool)]) -> Vec<u64> {
        let start = Instant::now();
        let mut watch = Watch::new(start);
        events
            .iter()
            .filter(|(at, linked, has_format)| {
                watch.observe(*linked, *has_format, start + Duration::from_secs(*at))
            })
            .map(|(at, ..)| *at)
            .collect()
    }

    #[test]
    fn a_link_that_disappears_from_a_working_stream_replaces_it_at_once() {
        let events = [(1, true, true), (60, true, true), (61, false, true)];
        assert_eq!(replaced_at(&events), [61]);
    }

    #[test]
    fn a_new_stream_gets_time_for_its_first_links() {
        let events = [(0, false, false), (4, false, true), (5, false, true)];
        assert_eq!(replaced_at(&events), [5]);
    }

    #[test]
    fn a_stream_that_loses_its_links_soon_is_not_replaced_at_once() {
        let events = [(1, true, true), (2, false, true), (6, false, true)];
        assert!(replaced_at(&events).is_empty());
        let events = [(1, true, true), (2, false, true), (7, false, true)];
        assert_eq!(replaced_at(&events), [7]);
    }

    #[test]
    fn a_change_of_the_format_is_not_a_missing_link() {
        let events = [(1, true, true), (60, true, false), (61, true, true)];
        assert!(replaced_at(&events).is_empty());
        let events = [(1, true, true), (60, true, false), (65, true, false)];
        assert_eq!(replaced_at(&events), [65]);
    }
}
