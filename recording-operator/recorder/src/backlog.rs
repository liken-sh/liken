//! How far the writer is behind the audio, and when the state says so.

use crate::ring::Fill;

#[derive(Clone, Copy, Debug, Default, Eq, PartialEq)]
pub enum Level {
    #[default]
    Keeping,
    /// More than half of the ring is in use, and nothing is lost yet.
    Behind,
    /// The ring is full, and audio doesn't fit.
    Dropping,
}

/// Above this, the outbox is behind.
const BEHIND: f64 = 0.5;

/// Below this, it has caught up. A disk that is only just fast enough
/// moves the fill around one value, and with one limit for both, each move
/// would send another state.
const CAUGHT_UP: f64 = 0.25;

#[derive(Debug, Default)]
pub struct Backlog {
    level: Level,
    dropped: u64,
}

impl Backlog {
    /// Takes the newest fill, and returns the level that it means.
    pub fn observe(&mut self, fill: &Fill) -> Level {
        let dropping = fill.dropped > self.dropped;
        self.dropped = fill.dropped;
        self.level = match self.level {
            // Frames are also dropped for other reasons, and after a stall
            // that is over, the ring empties at once.
            _ if dropping && fill.used > BEHIND => Level::Dropping,
            _ if fill.used <= CAUGHT_UP => Level::Keeping,
            // A slow disk takes one block out of a full ring, and the next
            // block fills it again. That is one loss, and not many.
            Level::Dropping if fill.used > BEHIND => Level::Dropping,
            Level::Keeping if fill.used <= BEHIND => Level::Keeping,
            _ => Level::Behind,
        };
        self.level
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_level_changes_only_when_the_ring_has_clearly_changed() {
        let mut backlog = Backlog::default();
        let mut dropped = 0;
        for (used, more, want) in [
            (0.5, 0, Level::Keeping),
            (0.51, 0, Level::Behind),
            (0.3, 0, Level::Behind),
            (0.6, 0, Level::Behind),
            (1.0, 5, Level::Dropping),
            (0.9, 0, Level::Dropping),
            (0.5, 0, Level::Behind),
            (0.25, 0, Level::Keeping),
            (0.4, 0, Level::Keeping),
            // The frames of a block that PipeWire delivered in two parts.
            (0.1, 5, Level::Keeping),
        ] {
            dropped += more;
            let fill = Fill {
                used,
                frames: 0,
                dropped,
            };
            assert_eq!(backlog.observe(&fill), want, "at {used} of the ring");
        }
    }
}
