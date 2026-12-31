//! What people hear of a song: the layers that the player loads, and how loud each one is.

use std::collections::BTreeMap;

use recording::{Layer, Song, Take};

use super::OpenedSong;
use crate::effects::Effect;
use crate::facts::Facts;
use crate::pages::{Pages, next_number};
use crate::player::{Load, LoadedRecording, Mix, MixedClick, load_of};
use crate::song::{pieces, sounds};

/// The version of a layer's sound. `sound` says what is in it.
#[derive(Clone, Debug, Default)]
pub(super) struct LayerWave {
    sound: Vec<HeardPiece>,
    version: i64,
}

#[derive(Clone, Debug, PartialEq)]
struct HeardPiece {
    uid: String,
    inputs: Vec<String>,
    from: i64,
    frames: i64,
    at: i64,
}

/// Puts the two tracks of a pair on their sides, and any other one in the middle. One side of a
/// pair alone is in the middle too.
fn side_of(take: &Take, name: &str) -> (f64, f64) {
    let has = |base: &str, side: &str| {
        take.inputs
            .iter()
            .any(|input| input.strip_suffix(side) == Some(base))
    };
    if name
        .strip_suffix("-left")
        .is_some_and(|base| has(base, "-right"))
    {
        return (1.0, 0.0);
    }
    if name
        .strip_suffix("-right")
        .is_some_and(|base| has(base, "-left"))
    {
        return (0.0, 1.0);
    }
    (1.0, 1.0)
}

/// Whether the player needs nothing new. The files of the room grow all the time, and that
/// matters only when a layer needs the new part.
fn is_same_load(old: &Load, new: &Load) -> bool {
    let is_same = |(had, has): (&LoadedRecording, &LoadedRecording)| {
        had.uid == has.uid
            && had.sample_rate == has.sample_rate
            && had.directory == has.directory
            && (had.frames >= has.frames || had.frames >= needed(new, &has.uid))
    };
    old.song == new.song
        && old.layers == new.layers
        && old.recordings.len() == new.recordings.len()
        && old.recordings.iter().zip(&new.recordings).all(is_same)
}

/// How many frames of a file the layers play.
fn needed(load: &Load, uid: &str) -> i64 {
    let played = load
        .layers
        .iter()
        .flat_map(|layer| &layer.pieces)
        .filter(|piece| piece.recording == uid);
    played
        .map(|piece| piece.from + piece.frames)
        .max()
        .unwrap_or(0)
}

impl Pages {
    /// Sends the layers and how loud each one is, when they changed.
    pub(crate) fn tell_player(&mut self, f: &Facts) {
        let Some(opened) = &mut self.song else {
            return;
        };
        let song = opened.heard_song();
        if !opened.is_taking() && !opened.has_solo(&song) {
            // The next solo is a new one.
            opened.joined.clear();
        }
        let growing = f
            .room
            .shown
            .as_ref()
            .zip(f.room.saved)
            .map(|(shown, saved)| (&*shown.metadata.uid, saved.frames));
        let mut load = load_of(&song, growing, &f.mounted, side_of);
        load.song.clone_from(&opened.key);
        if !opened
            .load
            .as_ref()
            .is_some_and(|old| is_same_load(old, &load))
        {
            load.generation = next_number(&mut self.last_number, f.now);
            opened.load = Some(load.clone());
            self.effects.push(Effect::Load(load));
        }
        let mix = opened.mix_of(&song);
        if opened.mix.as_ref() != Some(&mix) {
            opened.mix = Some(mix.clone());
            self.effects.push(Effect::Mix(mix));
        }
    }

    /// The layer of each wave that a row names, for `GET /waves`. It leaves out a layer that the
    /// player doesn't load, because the screen would ask for its wave again and again.
    pub fn layers_of_waves(&self) -> BTreeMap<String, String> {
        let Some((song, load)) = self
            .song
            .as_ref()
            .and_then(|song| Some((song, song.load.as_ref()?)))
        else {
            return BTreeMap::new();
        };
        let name =
            |id: &String| Some((format!("{id}-{}", song.waves.get(id)?.version), id.clone()));
        load.layers
            .iter()
            .filter_map(|layer| name(&layer.id))
            .collect()
    }
}

impl OpenedSong {
    /// Whether a solo is on. One of the layer that somebody replaces doesn't count, because
    /// everything would be silent.
    pub(crate) fn has_solo(&self, song: &Song) -> bool {
        let taking = self.take_now();
        if taking.is_some_and(|run| run.soloed) {
            return true;
        }
        let replaced = |layer: &Layer| taking.is_some_and(|run| run.layer == layer.id);
        song.spec
            .layers
            .iter()
            .any(|layer| layer.soloed && sounds(song, layer) && !replaced(layer))
    }

    /// Whether people hear a layer. A solo wins over a mute.
    pub(crate) fn hears(&self, song: &Song, layer: &Layer) -> bool {
        if self.has_solo(song) {
            layer.soloed || self.joined.contains(&layer.id)
        } else {
            !layer.muted
        }
    }

    fn mix_of(&self, song: &Song) -> Mix {
        let loud = |layer: &Layer| (layer.id.clone(), u8::from(self.hears(song, layer)));
        let click = song.spec.click.as_ref().map(|click| MixedClick {
            beats_per_minute: click.beats_per_minute,
            beats: click.beats,
            unit: click.unit,
            muted: click.muted,
        });
        Mix {
            layers: song.spec.layers.iter().map(loud).collect(),
            click,
        }
    }

    /// The name of a layer's wave. It changes with the sound.
    pub(super) fn wave_of(&mut self, song: &Song, layer: &Layer) -> String {
        let played = pieces(song, layer);
        let heard = played
            .iter()
            .filter(|piece| !piece.open)
            .map(|piece| HeardPiece {
                uid: piece.take.recording.uid.clone(),
                inputs: piece.take.inputs.clone(),
                from: piece.from,
                frames: piece.frames,
                at: piece.at,
            });
        let sound: Vec<_> = heard.collect();
        let id = &layer.id;
        let version = match self.waves.get(id) {
            Some(held) if held.sound == sound => held.version,
            _ => {
                self.newest += 1;
                self.waves.insert(
                    id.clone(),
                    LayerWave {
                        sound,
                        version: self.newest,
                    },
                );
                self.newest
            }
        };
        format!("{id}-{version}")
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_sides_of_a_take() {
        const LEFT: (f64, f64) = (1.0, 0.0);
        const RIGHT: (f64, f64) = (0.0, 1.0);
        const MIDDLE: (f64, f64) = (1.0, 1.0);
        for (inputs, want) in [
            (vec!["drum-left", "drum-right"], vec![LEFT, RIGHT]),
            (vec!["drum-left", "kick"], vec![MIDDLE, MIDDLE]),
            (vec!["drum-left", "over-right"], vec![MIDDLE, MIDDLE]),
            (
                vec!["over-right", "vocal", "over-left"],
                vec![RIGHT, MIDDLE, LEFT],
            ),
        ] {
            let take = Take {
                inputs: inputs.iter().map(|name| (*name).to_owned()).collect(),
                ..Take::default()
            };
            let sides: Vec<_> = inputs.iter().map(|name| side_of(&take, name)).collect();
            assert_eq!(sides, want, "{inputs:?}");
        }
    }
}
