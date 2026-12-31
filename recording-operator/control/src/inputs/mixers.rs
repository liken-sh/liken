//! What the mixers say about the channels of a Studio.

use std::collections::BTreeMap;

use recording::{
    AuxInput, Capture, Mixer, MixerInput, MixerStatus, PlayAlong, Studio, Track, UsbChannel,
};

use super::units::{rows_of, units_of};
use super::{InputRow, InputTrack, Playback, SongSwitch};

/// The key of the aux input in `status.commands.mute` of a Mixer.
pub(super) const AUX_INPUT: &str = "aux";

fn usb_channel(says: &MixerStatus, number: i64) -> Option<&UsbChannel> {
    says.behringer
        .as_ref()?
        .usb
        .iter()
        .find(|usb| usb.channel == number)
}

/// The aux input when a side of it is the signal of a USB channel.
fn aux_of<'a>(says: &'a MixerStatus, usb: &UsbChannel) -> Option<&'a AuxInput> {
    let is_side = usb.signal == "AuxL" || usb.signal == "AuxR";
    says.behringer.as_ref()?.aux.as_ref().filter(|_| is_side)
}

fn input_with(says: &MixerStatus, number: i64) -> Option<&MixerInput> {
    says.inputs.iter().find(|input| input.number == number)
}

/// The key of a channel's input in `status.commands.mute`, or an empty text for another signal.
fn input_key(usb: &UsbChannel) -> String {
    if usb.input > 0 {
        usb.input.to_string()
    } else if usb.signal.starts_with("Aux") {
        AUX_INPUT.into()
    } else {
        String::new()
    }
}

/// What the mixers say about each channel of a Studio.
fn wired_inputs(studio: &Studio, mixers: &[Mixer]) -> BTreeMap<String, InputTrack> {
    let mut inputs = BTreeMap::new();
    for entry in studio
        .spec
        .sources
        .iter()
        .filter(|entry| !entry.mixer.is_empty())
    {
        let Some(mixer) = mixers
            .iter()
            .find(|mixer| mixer.metadata.name == entry.mixer)
        else {
            continue;
        };
        let says = &mixer.status;
        for channel in &entry.channels {
            let mut track = InputTrack {
                name: channel.name.clone(),
                mixer: entry.mixer.clone(),
                ..InputTrack::default()
            };
            if let Some(usb) = usb_channel(says, channel.number) {
                let (aux, input) = (aux_of(says, usb), input_with(says, usb.input));
                track.input = input_key(usb);
                track.muted = aux.map_or_else(|| input?.muted, |aux| aux.muted);
                let mixer_name = aux
                    .map(|aux| &aux.name)
                    .or(input.map(|input| &input.name))
                    .cloned();
                track.tap = Capture {
                    signal: usb.signal.clone(),
                    mixer_name: mixer_name.unwrap_or_default(),
                    tap: usb.tap.clone(),
                };
            }
            inputs.insert(channel.name.clone(), track);
        }
    }
    inputs
}

/// The rows of a session's tracks from top to bottom, as the screen draws them: first the inputs
/// in the order of their first tracks, and then the instruments in the order of the Studio.
pub fn input_rows(tracks: &[Track], studio: Option<&Studio>, mixers: &[Mixer]) -> Vec<InputRow> {
    let units = studio.map(units_of).unwrap_or_default();
    let wired = studio
        .map(|studio| wired_inputs(studio, mixers))
        .unwrap_or_default();
    let mut rows = rows_of(tracks, &units);
    rows.sort_by_key(|row| {
        units
            .iter()
            .position(|unit| unit.instrument && unit.tracks.iter().any(|track| row.has(track)))
    });
    for track in rows.iter_mut().flat_map(|row| &mut row.tracks) {
        if let Some(found) = wired.get(&track.name).cloned() {
            *track = InputTrack {
                number: track.number,
                ..found
            };
        }
    }
    rows
}

/// Marks the backing track that the splitter of a Recorder plays.
pub fn mark_split(rows: &mut [InputRow], studio: Option<&Studio>, play: Option<&PlayAlong>) {
    let Some((studio, play)) = studio.zip(play) else {
        return;
    };
    let can_split = studio
        .spec
        .backing_tracks
        .iter()
        .any(|track| track.name == play.backing_track && !track.playback.is_empty());
    for row in rows {
        row.split = row.backing && row.name == play.backing_track && can_split;
    }
}

/// Finds the inputs on which people hear an entry of the Studio's `playback`.
pub fn playback_at(studio: Option<&Studio>, name: &str, mixers: &[Mixer]) -> Playback {
    let Some(entry) =
        studio.and_then(|studio| studio.spec.playback.iter().find(|entry| entry.name == name))
    else {
        return Playback::default();
    };
    let says = mixers
        .iter()
        .find(|mixer| mixer.metadata.name == entry.mixer)
        .map(|mixer| &mixer.status);
    let track = |input: &MixerInput| InputTrack {
        number: input.number,
        mixer: entry.mixer.clone(),
        input: input.number.to_string(),
        muted: input.muted,
        ..InputTrack::default()
    };
    let inputs_from = |channel: &i64| {
        let inputs = says.iter().flat_map(|says| &says.inputs);
        inputs
            .filter(|input| input.from_usb == *channel)
            .map(track)
            .collect()
    };
    Playback {
        name: name.to_owned(),
        channels: entry.channels.iter().map(inputs_from).collect(),
    }
}

impl SongSwitch {
    /// Takes what the mixer says now.
    pub fn look(&mut self, play: Option<&PlayAlong>, studio: Option<&Studio>, mixers: &[Mixer]) {
        let Some(play) = play else {
            *self = Self::default();
            return;
        };
        let Some(studio) = studio else {
            return;
        };
        if self.phone.name != play.backing_track {
            *self = Self::default();
        }
        self.phone = InputRow {
            name: play.backing_track.clone(),
            ..InputRow::default()
        };
        self.playback = Playback::default();
        let track = studio
            .spec
            .backing_tracks
            .iter()
            .find(|track| track.name == play.backing_track);
        let Some(track) = track.filter(|track| !track.playback.is_empty()) else {
            return;
        };
        let wired = wired_inputs(studio, mixers);
        self.phone.tracks = track
            .channels
            .iter()
            .map(|name| wired.get(name).cloned().unwrap_or_default())
            .collect();
        self.playback = playback_at(Some(studio), &track.playback, mixers);
        self.direct = self.phone.is_heard().or(self.direct);
    }
}
