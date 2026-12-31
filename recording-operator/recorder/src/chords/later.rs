//! When a player hears what an input sends.
//!
//! Without the splitter that is at once. With it, the song comes some seconds later, and that
//! delay changes: the splitter can be too slow for a moment, it gets faster again in a silence,
//! and somebody switches between the split song and the phone in the middle of a song.

use super::{MILLISECOND, Nanos, SECOND};

/// The smallest change of the delay that counts. The splitter rounds it to a tenth of a second.
const DELAY_STEP: Nanos = 150 * MILLISECOND;

/// For how long after its end a stretch of the song is remembered. The chords of the past are from
/// the last minutes.
const SPANS_KEPT: Nanos = 600 * SECOND;

/// The stretches of the sound that a player hears with one delay each, the oldest first. All times
/// are when the input sent the sound.
#[derive(Debug, Default)]
pub struct HeardLater {
    spans: Vec<Span>,
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Span {
    pub from: Nanos,
    /// `None` while the stretch goes on.
    pub to: Option<Nanos>,
    pub delay: Nanos,
}

impl Span {
    fn has(&self, sent: Nanos) -> bool {
        sent >= self.from && self.to.is_none_or(|to| sent < to)
    }
}

impl HeardLater {
    /// Ends what a player hears now. Nobody can say when they hear the rest, or whether.
    pub fn lose(&mut self, now: Nanos) {
        let Some(last) = self.spans.last_mut().filter(|last| last.to.is_none()) else {
            return;
        };
        let to = now - last.delay;
        last.to = Some(to);
        if to <= last.from {
            self.spans.pop();
        }
    }

    /// Says that from now on, a player hears the input this much later. What they heard before
    /// stays as it was. When the new delay is longer, the song goes on where it stopped. When it's
    /// shorter, they never hear the part in between.
    pub fn take(&mut self, delay: Nanos, now: Nanos) {
        self.take_since(Nanos::MIN, delay, now);
    }

    /// The same for a splitter that heard nothing before a time. Whatever the phone sent earlier,
    /// nobody will hear.
    pub fn take_since(&mut self, since: Nanos, delay: Nanos, now: Nanos) {
        let goes_on = |last: &Span| last.to.is_none() && (last.delay - delay).abs() < DELAY_STEP;
        if self.spans.last().is_some_and(goes_on) {
            return;
        }
        self.lose(now);
        self.spans
            .retain(|span| span.to.is_none_or(|to| now - to <= SPANS_KEPT));
        let last = self.spans.last().and_then(|last| last.to);
        let from = (now - delay).max(since).max(last.unwrap_or(Nanos::MIN));
        self.spans.push(Span {
            from,
            to: None,
            delay,
        });
    }

    /// Whether nobody knows when a player hears what the input sends now.
    pub fn is_lost(&self) -> bool {
        self.spans.last().is_none_or(|last| last.to.is_some())
    }

    /// Returns the stretch that a player hears now, and when the input sent the sound, or `None`
    /// when they hear nothing of it.
    pub fn at(&self, now: Nanos) -> Option<(Span, Nanos)> {
        let sent = |span: &Span| (*span, now - span.delay);
        let mut newest = self.spans.iter().rev().map(sent);
        newest.find(|(span, sent)| span.has(*sent))
    }

    /// Returns the stretch that a player begins to hear after a silence, as after a switch from
    /// the phone to the split song.
    pub fn soon(&self, now: Nanos) -> Option<Span> {
        let last = self.spans.last().copied();
        last.filter(|last| last.to.is_none() && last.from > now - last.delay)
    }

    /// Returns when a player heard a part of the sound, or `None` when they heard nothing of it.
    pub fn heard(&self, from: Nanos, to: Nanos) -> Option<(Nanos, Nanos)> {
        let has_some = |span: &&Span| to > span.from && span.to.is_none_or(|end| from < end);
        let span = self.spans.iter().rev().find(has_some)?;
        let to = span.to.map_or(to, |end| to.min(end));
        Some((from.max(span.from) + span.delay, to + span.delay))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const SPLIT: Nanos = 6500 * MILLISECOND;

    fn at(seconds: f64) -> Nanos {
        1000 * SECOND + (seconds * 1e9) as Nanos
    }

    fn heard(steps: &[(f64, Option<f64>)]) -> HeardLater {
        let mut later = HeardLater::default();
        for (now, delay) in steps {
            match delay {
                Some(delay) => later.take((delay * 1e9) as Nanos, at(*now)),
                None => later.lose(at(*now)),
            }
        }
        later
    }

    type Case<'a> = (&'a str, &'a [(f64, Option<f64>)], &'a [(f64, Option<f64>)]);

    /// Each case has the delays from some times on, and what a player hears at others: when the
    /// phone sent it, in seconds.
    #[test]
    fn what_a_player_hears_of_the_phone() {
        let cases: [Case; 10] = [
            ("nobody said it", &[], &[(0.0, None), (10.0, None)]),
            (
                "the phone itself",
                &[(0.0, Some(0.0))],
                &[(0.0, Some(0.0)), (10.0, Some(10.0))],
            ),
            (
                "the split song",
                &[(0.0, Some(6.5))],
                &[(0.0, Some(-6.5)), (10.0, Some(3.5))],
            ),
            (
                "a delay that the splitter rounds in two ways",
                &[(0.0, Some(6.5)), (5.0, Some(6.4))],
                &[(4.0, Some(-2.5)), (6.0, Some(-0.5))],
            ),
            (
                "from the split song to the phone",
                &[(0.0, Some(6.5)), (20.0, Some(0.0))],
                &[(19.0, Some(12.5)), (20.0, Some(20.0)), (21.0, Some(21.0))],
            ),
            (
                "from the phone to the split song",
                &[(0.0, Some(0.0)), (20.0, Some(6.5))],
                &[
                    (19.0, Some(19.0)),
                    (20.0, None),
                    (26.0, None),
                    (26.5, Some(20.0)),
                    (30.0, Some(23.5)),
                ],
            ),
            (
                "there and back within the delay",
                &[(0.0, Some(0.0)), (20.0, Some(6.5)), (22.0, Some(0.0))],
                &[
                    (19.0, Some(19.0)),
                    (21.0, None),
                    (22.0, Some(22.0)),
                    (27.0, Some(27.0)),
                ],
            ),
            (
                "a step that was too slow",
                &[(0.0, Some(6.5)), (20.0, None), (22.0, Some(8.5))],
                &[
                    (19.0, Some(12.5)),
                    (21.0, None),
                    (22.0, Some(13.5)),
                    (23.0, Some(14.5)),
                ],
            ),
            (
                "a song that the splitter skips",
                &[(0.0, Some(6.5)), (20.0, None), (40.0, Some(6.5))],
                &[(19.5, Some(13.0)), (30.0, None), (40.0, Some(33.5))],
            ),
            (
                "a splitter that is gone",
                &[(0.0, Some(6.5)), (20.0, None), (25.0, None)],
                &[(19.0, Some(12.5)), (21.0, None), (60.0, None)],
            ),
        ];
        for (name, steps, want) in cases {
            let later = heard(steps);
            for (now, sent) in want {
                let got = later.at(at(*now)).map(|(_, sent)| sent);
                assert_eq!(got, sent.map(at), "{name}, at {now} s");
            }
        }
    }

    /// A chord of the past keeps the time at which somebody heard it, also when the delay is
    /// another one since then.
    #[test]
    fn when_a_player_heard_a_chord() {
        let later = heard(&[(0.0, Some(0.0)), (20.0, Some(6.5)), (40.0, Some(0.0))]);
        for (name, from, to, want) in [
            ("from the phone", 10.0, 12.0, Some((10.0, 12.0))),
            ("from the splitter", 22.0, 24.0, Some((28.5, 30.5))),
            ("across the switch", 18.0, 22.0, Some((26.5, 28.5))),
            ("never, because the switch skipped it", 34.0, 39.0, None),
            ("only its end", 34.0, 42.0, Some((40.0, 42.0))),
        ] {
            let want = want.map(|(from, to)| (at(from), at(to)));
            assert_eq!(later.heard(at(from), at(to)), want, "{name}");
        }
    }

    #[test]
    fn old_stretches_are_forgotten() {
        let mut later = HeardLater::default();
        for index in 0..1000 {
            later.take(index % 2 * SPLIT, at(index as f64 * 20.0));
        }
        assert!(later.spans.len() <= 32, "{} are kept", later.spans.len());
    }

    #[test]
    fn a_splitter_that_starts_heard_nothing_before() {
        let mut later = HeardLater::default();
        assert!(later.is_lost());
        later.take_since(at(9.0), SPLIT, at(10.0));
        assert!(!later.is_lost());
        assert_eq!(later.at(at(10.0)), None);
        assert_eq!(later.soon(at(10.0)).unwrap().from, at(9.0));
        assert_eq!(later.soon(at(15.5)), None);
    }
}
