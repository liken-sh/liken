use super::InputTrack;

/// The inputs of a mixer on which people hear what a program plays on an entry of the
/// Studio's `playback`. The default has none.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct Playback {
    /// The name of the entry, which a person chose for a message.
    pub name: String,
    /// The inputs that take each channel of the entry.
    pub channels: Vec<Vec<InputTrack>>,
}

impl Playback {
    /// The inputs that aren't known to be open.
    pub fn silenced(&self) -> Vec<InputTrack> {
        self.channels
            .iter()
            .flatten()
            .filter(|track| track.muted_soon() != Some(false))
            .cloned()
            .collect()
    }

    /// Whether nobody hears a program there, because the mixer mutes every input that takes
    /// its channels. An input that takes none of them is another fault, and the
    /// `PlaybackReady` condition of the Studio has it.
    pub fn is_silent(&self) -> bool {
        let muted = |inputs: &Vec<InputTrack>| {
            !inputs.is_empty() && inputs.iter().all(|track| track.muted_soon() == Some(true))
        };
        !self.channels.is_empty() && self.channels.iter().all(muted)
    }
}
