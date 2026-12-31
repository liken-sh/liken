//! What the live view of one screen is made of: which input of a mixer has the level of each
//! channel, and which ports play each instrument.

use std::collections::{BTreeMap, BTreeSet};

use recording::{Conditions, Live, Mixer, Sound, Studio, Synthesizer, SynthesizerPart};
use screen_contract::{Instrument, Part};

use super::notebook::Notebook;
use super::trouble::some_text;
use crate::studio::{Device, current_instruments, heard_ports, source_for};

/// A place in the levels of the mixer at an address.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct MeteredInput {
    pub address: String,
    pub place: usize,
}

#[derive(Clone, Debug)]
pub struct ViewedInstrument {
    pub name: String,
    /// The channels that carry the instrument's sound.
    pub tracks: Vec<String>,
    /// The names that the Studio has for the ports.
    pub played_from: Vec<String>,
    /// The names that the listener has for them.
    pub requests: Vec<String>,
    /// What selects them, because the recorder has names of its own.
    pub devices: Vec<Device>,
    /// No port that plays it has a device.
    pub unplugged: bool,
    pub synthesizer: Option<Synthesizer>,
}

/// It's empty for a Recorder without `spec.live`.
#[derive(Clone, Debug, Default)]
pub struct LiveView {
    pub shows: Live,
    /// The channels of the Studio whose mixer measures them, by their names. There are none
    /// when nobody asks for the levels.
    pub inputs: BTreeMap<String, MeteredInput>,
    pub instruments: Vec<ViewedInstrument>,
}

impl LiveView {
    /// Finds what the screen of a Studio can show. A mixer or a synthesizer that isn't known is
    /// left out. `place` finds a signal in the levels of a mixer.
    pub fn of(
        shows: Live,
        from: Option<&Studio>,
        mixers: &[Mixer],
        synthesizers: &[Synthesizer],
        place: impl Fn(&str) -> Option<usize>,
    ) -> Self {
        let mut view = Self {
            shows,
            ..Self::default()
        };
        let Some(from) = from.filter(|_| view.is_live()) else {
            return view;
        };
        if view.shows.levels {
            view.inputs = metered_inputs(from, mixers, place);
        }
        // The tracks of an instrument also decide what lights the screen, and they are in the
        // status only.
        let current = current_instruments(from).unwrap_or_default();
        let ports = heard_ports(current);
        view.instruments = current
            .iter()
            .map(|each| {
                let mut synthesizers = synthesizers.iter();
                let named = synthesizers.find(|known| known.metadata.name == each.synthesizer);
                let mut held = ViewedInstrument {
                    name: each.name.clone(),
                    tracks: each
                        .returns
                        .iter()
                        .map(|back| back.channel.clone())
                        .collect(),
                    played_from: Vec::new(),
                    requests: Vec::new(),
                    devices: Vec::new(),
                    unplugged: true,
                    synthesizer: named.filter(|known| answers(known)).cloned(),
                };
                for port in &ports {
                    for (_, name) in port.plays.iter().filter(|(plays, _)| *plays == each.name) {
                        held.played_from.push(name.clone());
                        held.requests.push(port.request.clone());
                        held.devices.push(port.device.clone());
                        held.unplugged &= port.node.is_empty();
                    }
                }
                held
            })
            .collect();
        view
    }

    /// Says whether the Recorder asks for something live.
    pub fn is_live(&self) -> bool {
        self.shows.levels || self.shows.notes
    }

    /// Returns the mixers to follow.
    pub fn addresses(&self) -> BTreeSet<&str> {
        self.inputs.values().map(|input| &*input.address).collect()
    }

    /// Says whether a channel carries the sound of an instrument.
    pub fn returns(&self, channel: &str) -> bool {
        let carries = |held: &ViewedInstrument| held.tracks.iter().any(|track| track == channel);
        self.instruments.iter().any(carries)
    }
}

fn metered_inputs(
    from: &Studio,
    mixers: &[Mixer],
    place: impl Fn(&str) -> Option<usize>,
) -> BTreeMap<String, MeteredInput> {
    let mut inputs = BTreeMap::new();
    for entry in from
        .spec
        .sources
        .iter()
        .filter(|entry| !entry.mixer.is_empty())
    {
        let mixer = mixers.iter().find(|each| each.metadata.name == entry.mixer);
        let address = mixer
            .and_then(|mixer| mixer.spec.behringer.as_ref())
            .map_or("", |held| &held.address);
        let resolved = source_for(from, entry.entry_name());
        let Some(resolved) = resolved.filter(|_| !address.is_empty()) else {
            continue;
        };
        for channel in &resolved.channels {
            if let Some(place) = place(&channel.capture.signal) {
                let address = address.into();
                inputs.insert(channel.name.clone(), MeteredInput { address, place });
            }
        }
    }
    inputs
}

/// Says whether a synthesizer answers. While it doesn't, its status has what it said last.
fn answers(synthesizer: &Synthesizer) -> bool {
    let reachable = synthesizer.status.conditions.named("Reachable");
    reachable.is_some_and(recording::Condition::is_true)
}

/// Returns the place of a sound as the instrument's display has it, such as PR-A 3. A group
/// that `midi-operator` doesn't know has none.
fn bank_of(sound: &Sound) -> String {
    if sound.group.is_empty() {
        return String::new();
    }
    format!("{} {}", sound.group, sound.number)
}

/// Returns the sound of a part, and whether it's a rhythm set.
fn played_by(part: &SynthesizerPart) -> Option<(&Sound, bool)> {
    let rhythm = part.rhythm_set.as_ref().map(|sound| (sound, true));
    rhythm.or_else(|| part.patch.as_ref().map(|sound| (sound, false)))
}

fn draw_part(part: &SynthesizerPart) -> Part {
    let mut drawn = Part {
        number: small(part.number),
        channel: small(part.channel),
        level: part.level.map(small),
        pan: part.pan.map(small),
        ..Part::default()
    };
    if let Some((plays, drums)) = played_by(part).filter(|(plays, _)| !plays.name.is_empty()) {
        drawn.patch.clone_from(&plays.name);
        drawn.bank = bank_of(plays);
        drawn.drums = drums;
    }
    drawn
}

/// Returns a number of MIDI, which is small unless somebody wrote a wrong one.
pub fn small<T: TryFrom<i64> + Default>(number: i64) -> T {
    T::try_from(number).unwrap_or_default()
}

impl ViewedInstrument {
    /// Returns the instrument with its notes. Without a book, no listener has an address.
    pub fn draw(&self, book: Option<&mut Notebook>) -> Instrument {
        let mut drawn = Instrument {
            name: self.name.clone(),
            tracks: self.tracks.clone(),
            played_from: self.played_from.clone(),
            connected: self.unplugged.then_some(false),
            ..Instrument::default()
        };
        if let Some(book) = book {
            drawn.channels = book.view(&self.requests);
            if !self.unplugged {
                drawn.connected = book.connected(&self.requests);
            }
        }
        let Some(synthesizer) = &self.synthesizer else {
            return drawn;
        };
        let status = &synthesizer.status;
        if let Some(selection) = &status.selection {
            drawn.selection = some_text(&selection.name);
            if status.parts.is_empty() {
                drawn.bank = some_text(&bank_of(selection));
            }
        }
        drawn.parts = status.parts.iter().map(draw_part).collect();
        drawn
    }
}

#[cfg(test)]
mod tests {
    use serde_json::{from_value, json};

    use super::*;

    #[test]
    fn a_synthesizer_that_plays_one_patch() {
        let synthesizer = json!({
            "metadata": {"name": "sound-module"},
            "status": {"mode": "Patch", "selection": {
                "group": "PR-C", "number": 47, "name": "Glass Bells", "channel": 2,
            }},
        });
        let drawn = ViewedInstrument {
            name: "synth".into(),
            tracks: Vec::new(),
            played_from: Vec::new(),
            requests: Vec::new(),
            devices: Vec::new(),
            unplugged: false,
            synthesizer: Some(from_value(synthesizer).expect("it is a synthesizer")),
        }
        .draw(None);
        assert_eq!(drawn.selection.as_deref(), Some("Glass Bells"));
        assert_eq!(drawn.bank.as_deref(), Some("PR-C 47"));
        assert_eq!(drawn.parts, []);
    }
}
