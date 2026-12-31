//! The pads in the history of a session. They aren't music there either.

use serde::{Deserialize, Serialize};

use super::PadWiring;
use crate::numbers::whole;

/// A second, and the key and the milliseconds of each key that was down.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct PastSecond(pub f64, pub Vec<(f64, f64)>);

impl PadWiring {
    /// Removes the pads from a second of their instruments and their channel. The history doesn't
    /// say which port a note came from. So another keyboard on the channel of the pads loses these
    /// notes too, until somebody plays them again.
    pub fn take_past(&self, second: &mut PastSecond) {
        let is_music = |key: f64| !self.codes.contains_key(&whole(key));
        second.1.retain(|(key, _)| is_music(*key));
    }
}
