// The ring that shows how much of the catalog this screen's copy has. It
// appears only where the copy lacks a real part of the catalog, and then
// stays until the copy is whole, so it never comes and goes around one
// line. Each new share moves the ring over a second. When the copy is
// whole, the ring closes and the mark fades out. It does the same for a copy
// that lacks little and has stood still for a while.
//
// Every value is a function of the clock, as in the rest of this module.
// While the mark shows, it asks for few frames, because a copy can take
// half an hour to fill on a machine of two cores, and each frame draws the
// whole page. While nothing shows, it asks for none.

use crate::catalog::copy::WHOLE;
use crate::look;

/// The share under which the mark appears.
const SHOWS_UNDER: f64 = 0.97;

// How far the share can drop under the ring before the ring goes back. A
// total that grows during a walk lowers the share for a while, and the rows
// that follow raise it again.
const SLACK: f64 = 0.03;

// How long the ring takes to reach a new share, and the mark to fade in or
// out, in seconds.
const EASE: f64 = 1.0;
const FADE: f64 = 1.0;

// How long a share at or over the line can stand still before the mark
// leaves, in seconds. Such a copy lacks so little that nobody would miss
// it, and a row it lacks can be one that never arrives. The browser's
// metrics still show what is missing.
const STILL: f64 = 90.0;

// The time between two frames of the pulse, in seconds. A hexagon of the
// mark changes its size by less than a pixel in a second, so more frames
// show nothing more.
const PULSE_FRAME: f64 = 1.0 / 12.0;

// How fast the brand's pulse runs here. Its hexagons take 3.2 seconds for
// one swing on average, and this brings that to the 2.8 of the design.
const PULSE_RATE: f64 = 3.2 / 2.8;

/// The ring and the mark as one frame draws them.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Ring {
    /// How much of the ring is drawn, from 0 to 1.
    pub share: f32,
    /// How opaque both are, from 0 to 1.
    pub alpha: f32,
    /// The clock of the mark's pulse, in seconds. It moves in steps of the
    /// pulse's own frame, so the frames of another motion draw the picture
    /// of the last step again.
    pub phase: f64,
}

/// The state of the mark: hidden, or shown at some share.
#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub struct Filling {
    shown: Option<Shown>,
}

#[derive(Debug, Clone, Copy, PartialEq)]
struct Shown {
    // The second the fade in started.
    since: f64,
    // The ring moves from one share to the other from this second on.
    from: f64,
    to: f64,
    moved: f64,
    // The share of the last count, and the second of the last count that
    // found more than the one before.
    counted: f64,
    rose: f64,
    // The second the fade out starts, once the mark is on its way out.
    leaves: Option<f64>,
}

impl Shown {
    fn share(&self, at: f64) -> f64 {
        let eased = f64::from(look::eased(look::share(at - self.moved, EASE)));
        self.from + (self.to - self.from) * eased
    }

    fn alpha(&self, at: f64) -> f32 {
        let arrived = look::eased(look::share(at - self.since, FADE));
        let left = self
            .leaves
            .map_or(0.0, |leaves| look::eased(look::share(at - leaves, FADE)));
        arrived * (1.0 - left)
    }

    fn gone(&self, at: f64) -> bool {
        self.leaves.is_some_and(|leaves| at >= leaves + FADE)
    }

    fn moving(&self, at: f64) -> bool {
        at < self.since + FADE || at < self.moved + EASE || self.leaves.is_some()
    }

    // Whether the copy lacks little and has stood still for long enough.
    fn stands_still(&self, at: f64) -> bool {
        self.leaves.is_none() && self.counted >= SHOWS_UNDER && at - self.rose >= STILL
    }

    // Close the ring, and fade the mark out after it.
    fn close(&mut self, at: f64) {
        self.move_to(1.0, at);
        self.leaves = Some(at + EASE);
    }

    fn move_to(&mut self, share: f64, at: f64) {
        self.from = self.share(at);
        self.to = share;
        self.moved = at;
    }
}

impl Filling {
    /// Take the share of the catalog this copy has at this second, or
    /// nothing where none is known.
    pub fn take(&mut self, share: Option<f64>, at: f64) {
        self.settle(at);
        let Some(mut shown) = self.shown else {
            self.shown = share
                .filter(|share| *share < SHOWS_UNDER)
                .map(|share| Shown {
                    since: at,
                    from: share,
                    to: share,
                    moved: at,
                    counted: share,
                    rose: at,
                    leaves: None,
                });
            return;
        };
        if let Some(share) = share {
            if share > shown.counted {
                shown.rose = at;
            }
            shown.counted = share;
        }
        match share {
            None => shown.leaves = shown.leaves.or(Some(at)),
            Some(share) if share >= WHOLE => {
                if shown.leaves.is_none() {
                    shown.close(at);
                }
            }
            // A mark on its way out goes on, unless the copy now lacks
            // enough to show it.
            Some(share) if shown.leaves.is_some() => {
                if share < SHOWS_UNDER {
                    // The fade in starts where the fade out was.
                    let alpha = f64::from(shown.alpha(at));
                    shown.move_to(share, at);
                    shown.leaves = None;
                    shown.since = at - alpha * FADE;
                }
            }
            Some(share) => {
                if share > shown.to || share < shown.to - SLACK {
                    shown.move_to(share, at);
                }
            }
        }
        self.shown = Some(shown);
    }

    /// Close the ring of a copy that lacks little and stands still, and drop
    /// a mark whose fade out has ended. The frames of the pulse call this, so
    /// a copy that no write reaches, and that no count runs for, needs no
    /// timer of its own.
    pub fn settle(&mut self, at: f64) {
        self.shown = self.shown.filter(|shown| !shown.gone(at));
        if let Some(shown) = self.shown.as_mut().filter(|shown| shown.stands_still(at)) {
            shown.close(at);
        }
    }

    /// What to draw at this second, or nothing while no mark shows.
    pub fn ring(&self, at: f64) -> Option<Ring> {
        let shown = self.shown.filter(|shown| !shown.gone(at))?;
        Some(Ring {
            share: shown.share(at) as f32,
            alpha: shown.alpha(at),
            phase: (at / PULSE_FRAME).floor() * PULSE_FRAME * PULSE_RATE,
        })
    }

    /// The second the mark next changes: every frame of a motion, a few
    /// frames a second for the pulse, and none while no mark shows.
    pub fn next_frame(&self, at: f64) -> Option<f64> {
        let shown = self.shown.filter(|shown| !shown.gone(at))?;
        Some(match shown.moving(at) {
            true => at,
            false => at + PULSE_FRAME,
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // A case's name, and the shares its mark took.
    type Shares<'a> = (&'a str, &'a [Option<f64>]);

    // A mark that took each of these shares, ten seconds apart, and the
    // second of the last one.
    fn after(shares: &[Option<f64>]) -> (Filling, f64) {
        let mut filling = Filling::default();
        let mut at = 0.0;
        for share in shares {
            at += 10.0;
            filling.take(*share, at);
        }
        (filling, at)
    }

    // The mark once every motion has ended.
    fn rested(shares: &[Option<f64>]) -> Option<f32> {
        let (filling, at) = after(shares);
        filling.ring(at + 5.0).map(|ring| ring.share)
    }

    #[test]
    fn the_mark_shows_under_one_line_and_stays_to_the_other() {
        let cases: [(Shares<'_>, Option<f32>); 12] = [
            (("no share is known", &[None]), None),
            (("a whole copy", &[Some(1.0)]), None),
            (("a copy that lacks little", &[Some(0.98)]), None),
            (("a copy at the line", &[Some(0.97)]), None),
            (("a copy under the line", &[Some(0.96)]), Some(0.96)),
            (("an empty copy", &[Some(0.0)]), Some(0.0)),
            (("past the line", &[Some(0.5), Some(0.99)]), Some(0.99)),
            (("whole after a fill", &[Some(0.5), Some(0.999)]), None),
            (("a stall", &[Some(0.5), Some(0.5), Some(0.5)]), Some(0.5)),
            (("the totals are gone", &[Some(0.5), None]), None),
            (
                (
                    "whole and then a little short",
                    &[Some(0.5), Some(1.0), Some(0.98)],
                ),
                None,
            ),
            (
                (
                    "whole and then far short",
                    &[Some(0.5), Some(1.0), Some(0.4)],
                ),
                Some(0.4),
            ),
        ];
        for ((name, shares), drawn) in cases {
            assert_eq!(rested(shares), drawn, "{name}");
        }
    }

    #[test]
    fn the_ring_goes_back_only_for_a_real_loss() {
        let cases = [(0.79, 0.8), (0.771, 0.8), (0.76, 0.76), (0.2, 0.2)];
        for (share, drawn) in cases {
            assert_eq!(rested(&[Some(0.8), Some(share)]), Some(drawn), "{share}");
        }
    }

    // Two counts close together turn the ring from where it is drawn, so
    // it never jumps.
    #[test]
    fn a_new_share_moves_the_ring_from_where_it_is() {
        let (mut filling, at) = after(&[Some(0.2), Some(0.6)]);
        let half = at + EASE / 2.0;
        let before = filling.ring(half).unwrap().share;
        assert!((before - 0.4).abs() < 1e-6, "{before}");

        filling.take(Some(0.9), half);

        let after = filling.ring(half).unwrap().share;
        assert!((after - before).abs() < 1e-6, "{before} then {after}");
    }

    #[test]
    fn the_mark_fades_in_and_goes_out_after_the_ring_closes() {
        let (filling, at) = after(&[Some(0.5)]);
        assert_eq!(filling.ring(at).unwrap().alpha, 0.0);
        assert_eq!(filling.ring(at + FADE).unwrap().alpha, 1.0);

        let (filling, at) = after(&[Some(0.5), Some(1.0)]);
        let closed = filling.ring(at + EASE).unwrap();
        assert_eq!((closed.share, closed.alpha), (1.0, 1.0));
        let leaving = filling.ring(at + EASE + FADE / 2.0).unwrap();
        assert!((leaving.alpha - 0.5).abs() < 1e-6);
        assert_eq!(filling.ring(at + EASE + FADE), None);
    }

    // A copy that falls behind while the mark leaves brings the mark back
    // at the brightness it has then.
    #[test]
    fn a_mark_on_its_way_out_comes_back_without_a_jump() {
        let (mut filling, at) = after(&[Some(0.5), Some(1.0)]);
        let half = at + EASE + FADE / 2.0;

        filling.take(Some(0.3), half);

        assert!((filling.ring(half).unwrap().alpha - 0.5).abs() < 1e-6);
        let rested = filling.ring(half + 5.0).unwrap();
        assert_eq!((rested.share, rested.alpha), (0.3, 1.0));
    }

    // The mark after this many seconds of the pulse's own frames, with no
    // count in them. An agent that writes nothing starts none.
    fn after_frames(mut filling: Filling, at: f64, seconds: f64) -> Option<f32> {
        let mut now = at;
        while let Some(next) = filling.next_frame(now).filter(|_| now < at + seconds) {
            now = next.max(now + 0.05);
            filling.settle(now);
        }
        filling.ring(now).map(|ring| ring.share)
    }

    #[test]
    fn a_copy_that_stands_still_near_the_end_takes_the_mark_away() {
        // The shares, the seconds that follow, and the ring at their end.
        let cases: [(Shares<'_>, f64, Option<f32>); 5] = [
            (
                ("too soon", &[Some(0.5), Some(0.98)]),
                STILL - 5.0,
                Some(0.98),
            ),
            (
                ("a stall near the end", &[Some(0.5), Some(0.98)]),
                STILL + 5.0,
                None,
            ),
            (
                ("a stall at the line", &[Some(0.5), Some(0.97)]),
                STILL + 5.0,
                None,
            ),
            (
                ("a stall under it", &[Some(0.5), Some(0.96)]),
                3_600.0,
                Some(0.96),
            ),
            (
                (
                    "a loss that the ring does not show",
                    &[Some(0.98), Some(0.5), Some(0.98), Some(0.96)],
                ),
                3_600.0,
                Some(0.98),
            ),
        ];
        for ((name, shares), seconds, drawn) in cases {
            let (filling, at) = after(shares);
            assert_eq!(after_frames(filling, at, seconds), drawn, "{name}");
        }
    }

    // Each count that finds a larger share starts the time again, and one
    // that finds the same share does not.
    #[test]
    fn only_a_rise_keeps_the_mark_of_a_copy_near_the_end() {
        let mut rising = after(&[Some(0.5), Some(0.975)]);
        let mut still = rising;
        for count in 1..=12 {
            for ((filling, at), step) in [(&mut rising, 0.001), (&mut still, 0.0)] {
                *at += 10.0;
                filling.take(Some(0.975 + step * f64::from(count)), *at);
            }
        }
        assert!(rising.0.ring(rising.1).is_some());
        assert!(still.0.ring(still.1).is_none());

        // It comes back only for a copy that lacks a real part again.
        for (share, shown) in [(0.98, false), (0.96, true)] {
            still.0.take(Some(share), still.1 + 1.0);
            assert_eq!(still.0.ring(still.1 + 1.0).is_some(), shown, "{share}");
        }
    }

    #[test]
    fn a_hidden_mark_asks_for_no_frame_and_a_shown_one_for_few() {
        let cases: [(Shares<'_>, f64, Option<f64>); 5] = [
            (("a whole copy", &[Some(1.0)]), 5.0, None),
            (("the fade in", &[Some(0.5)]), 0.5, Some(0.0)),
            (("the pulse", &[Some(0.5)]), 5.0, Some(PULSE_FRAME)),
            (("the fade out", &[Some(0.5), Some(1.0)]), 1.5, Some(0.0)),
            (("after the fade out", &[Some(0.5), Some(1.0)]), 2.0, None),
        ];
        for ((name, shares), since, waits) in cases {
            let (filling, at) = after(shares);
            let now = at + since;
            assert_eq!(
                filling.next_frame(now),
                waits.map(|waits| now + waits),
                "{name}"
            );
        }
    }
}
