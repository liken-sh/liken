//! Whether a note is in tune, with room for a player who isn't a machine.

/// A note is in tune from this many cents on.
const IN: f64 = 5.0;

/// A note that is in tune stays so until it is more than this many cents
/// off, so that the words don't flicker at the edge.
const OUT: f64 = 7.0;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Tuned {
    Flat,
    In,
    Sharp,
}

impl Tuned {
    /// How a note is after it was `before`. It counts whole cents, because
    /// the page shows no others beside the words.
    pub fn of(cents: f64, before: Option<Self>) -> Self {
        let cents = cents.round();
        let edge = if before == Some(Self::In) { OUT } else { IN };
        match cents {
            _ if cents.abs() <= edge => Self::In,
            _ if cents > 0.0 => Self::Sharp,
            _ => Self::Flat,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{Tuned::*, *};

    #[test]
    fn a_note_is_in_tune_within_5_cents_and_lets_go_after_7() {
        for (cents, new, held) in [
            (-7.6, Flat, Flat),
            (-7.0, Flat, In),
            (-5.6, Flat, In),
            (-5.4, In, In),
            (0.0, In, In),
            (5.4, In, In),
            (5.6, Sharp, In),
            (7.4, Sharp, In),
            (7.6, Sharp, Sharp),
        ] {
            assert_eq!(Tuned::of(cents, None), new, "{cents}");
            assert_eq!(Tuned::of(cents, Some(Sharp)), new, "{cents}");
            assert_eq!(Tuned::of(cents, Some(In)), held, "{cents} from in tune");
        }
    }
}
