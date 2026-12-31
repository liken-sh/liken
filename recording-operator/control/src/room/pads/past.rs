//! The pads in the history of a session. They aren't music there either.

use serde::{Deserialize, Deserializer, Serialize};

use super::PadWiring;
use crate::numbers::whole;

/// An instrument in the recorder's `GET /overview`.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct PastInstrument {
    pub name: String,
    #[serde(deserialize_with = "listed")]
    pub channels: Vec<PastChannel>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct PastChannel {
    pub channel: i64,
    #[serde(deserialize_with = "listed")]
    pub seconds: Vec<PastSecond>,
}

/// A second, and the key and the milliseconds of each key that was down.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct PastSecond(pub f64, pub Vec<(f64, f64)>);

impl PadWiring {
    /// Removes the pads from the history. The history doesn't say which port a note came from.
    /// So another keyboard on the channel of the pads loses these notes too, until somebody
    /// plays them again.
    pub fn take_past(&self, instrument: &mut PastInstrument) {
        if !self.plays.contains(&instrument.name) {
            return;
        }
        let channels = instrument.channels.iter_mut();
        for channel in channels.filter(|channel| channel.channel == self.channel) {
            for second in &mut channel.seconds {
                let is_music = |key: f64| !self.codes.contains_key(&whole(key));
                second.1.retain(|(key, _)| is_music(*key));
            }
            channel.seconds.retain(|second| !second.1.is_empty());
        }
        instrument
            .channels
            .retain(|channel| !channel.seconds.is_empty());
    }
}

/// A list that can be null.
fn listed<'de, T: Deserialize<'de>, D: Deserializer<'de>>(list: D) -> Result<Vec<T>, D::Error> {
    Ok(Option::deserialize(list)?.unwrap_or_default())
}
