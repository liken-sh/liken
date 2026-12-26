//! Whether a note is in tune, with room for a player who isn't a machine.

/// A note is in tune from this many cents on.
const IN: f64 = 5.0;

/// A note that is in tune stays so until it is this many cents off, so that
/// the page doesn't flicker at the edge.
const OUT: f64 = 7.0;

/// How long a note has to be close first, in seconds, so that a run of fast
/// notes doesn't flash.
const STEADY: f64 = 0.25;

#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub struct Tuned {
    pub yes: bool,
    /// Since when the note is close.
    close: Option<f64>,
}

impl Tuned {
    /// Hears the mean of a note, because a vibrato is in tune when its middle
    /// is.
    pub fn hear(&mut self, mean: Option<f64>, now: f64) {
        match mean.map(f64::abs) {
            Some(off) if off <= IN => {
                let since = *self.close.get_or_insert(now);
                self.yes |= now - since >= STEADY - 0.001;
            }
            Some(off) if off <= OUT => self.close = None,
            _ => *self = Self::default(),
        }
    }
}
