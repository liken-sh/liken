//! The changes that the keys make to a Song. Each one sets a value and never flips it, because
//! it can be made twice: on the Song that the screen shows, and again on a newer one after a
//! conflict.

use recording::{Click, Layer, Section, Song, SongSpec, Take};

use crate::song::{kept_layers, places};
use crate::take::KeptTake;

#[derive(Clone, Debug, PartialEq)]
pub enum SongEdit {
    Mute {
        layer: String,
        muted: bool,
    },
    Solo {
        layer: String,
        soloed: bool,
    },
    ChooseTake {
        layer: String,
        take: String,
    },
    NameLayer {
        layer: String,
        name: String,
    },
    /// Hides a layer with its takes, or brings it back.
    Delete {
        layer: String,
        deleted: bool,
    },
    /// An empty title takes it away.
    Title(String),
    ThrowAway {
        take: String,
        away: bool,
    },
    SetInputs {
        take: String,
        inputs: Vec<String>,
    },
    /// Puts a take at another place in the files and in the song.
    Place {
        take: String,
        from: i64,
        frames: i64,
        at: i64,
    },
    AddSection(Section),
    NameSection {
        letter: String,
        name: String,
    },
    RemoveSection {
        letter: String,
    },
    MuteClick(bool),
    Meter {
        beats: i64,
        unit: i64,
    },
    CountIn(i64),
    /// Changes the tempo of a click that the song has.
    Tempo(f64),
    /// Sets the tempo, or gives a song its first click.
    FirstTempo {
        click: Click,
        beats_per_minute: Option<f64>,
    },
    /// Writes an attempt.
    Keep(Box<KeptTake>),
    /// Several edits, in their order.
    All(Vec<SongEdit>),
}

impl SongEdit {
    /// Makes the change. It does nothing to a layer or a take that somebody took out of the
    /// Song.
    pub fn apply(&self, spec: &mut SongSpec) {
        match self {
            Self::Mute { layer, muted } => on_layer(spec, layer, |held| held.muted = *muted),
            Self::Solo { layer, soloed } => on_layer(spec, layer, |held| held.soloed = *soloed),
            Self::ChooseTake { layer, take } => {
                on_layer(spec, layer, |held| held.take.clone_from(take))
            }
            Self::NameLayer { layer, name } => {
                on_layer(spec, layer, |held| held.name.clone_from(name))
            }
            Self::Delete { layer, deleted } => {
                on_layer(spec, layer, |held| held.deleted = *deleted)
            }
            Self::Title(title) => spec.title.clone_from(title),
            Self::ThrowAway { take, away } => on_take(spec, take, |held| held.thrown_away = *away),
            Self::SetInputs { take, inputs } => {
                on_take(spec, take, |held| held.inputs.clone_from(inputs))
            }
            Self::Place {
                take,
                from,
                frames,
                at,
            } => on_take(spec, take, |held| {
                (held.from, held.frames, held.at) = (*from, Some(*frames), *at);
            }),
            Self::AddSection(added) => on_sections(spec, |held| {
                if !held.iter().any(|section| section.letter == added.letter) {
                    held.push(added.clone());
                }
            }),
            Self::NameSection { letter, name } => on_sections(spec, |held| {
                if let Some(section) = held.iter_mut().find(|section| section.letter == *letter) {
                    section.name.clone_from(name);
                }
            }),
            Self::RemoveSection { letter } => on_sections(spec, |held| {
                held.retain(|section| section.letter != *letter)
            }),
            Self::MuteClick(muted) => on_click(spec, |click| click.muted = *muted),
            Self::Meter { beats, unit } => {
                on_click(spec, |click| (click.beats, click.unit) = (*beats, *unit))
            }
            Self::CountIn(bars) => on_click(spec, |click| click.count_in_bars = *bars),
            Self::Tempo(beats_per_minute) => {
                on_click(spec, |click| click.beats_per_minute = *beats_per_minute)
            }
            Self::FirstTempo {
                click,
                beats_per_minute,
            } => match (&mut spec.click, beats_per_minute) {
                (Some(held), Some(beats_per_minute)) => held.beats_per_minute = *beats_per_minute,
                (Some(_), None) => {}
                (none, _) => *none = Some(click.clone()),
            },
            Self::Keep(kept) => kept.apply(spec),
            Self::All(edits) => edits.iter().for_each(|edit| edit.apply(spec)),
        }
    }
}

fn on_layer(spec: &mut SongSpec, id: &str, set: impl FnOnce(&mut Layer)) {
    if let Some(layer) = spec.layers.iter_mut().find(|layer| layer.id == id) {
        set(layer);
    }
}

fn on_take(spec: &mut SongSpec, id: &str, set: impl FnOnce(&mut Take)) {
    if let Some(take) = spec.takes.iter_mut().find(|take| take.id == id) {
        set(take);
    }
}

fn on_click(spec: &mut SongSpec, set: impl FnOnce(&mut Click)) {
    if let Some(click) = &mut spec.click {
        set(click);
    }
}

/// Changes the sections, and gives a Song that has them under their old name the new one.
fn on_sections(spec: &mut SongSpec, set: impl FnOnce(&mut Vec<Section>)) {
    let mut held = places(spec).to_vec();
    set(&mut held);
    spec.sections = held;
    spec.flags.clear();
}

/// An id such as t4 that nothing in the list has.
pub(crate) fn new_id<'a>(letter: char, used: impl Iterator<Item = &'a str>) -> String {
    let number = |id: &str| id.strip_prefix(letter)?.parse::<i64>().ok();
    let highest = used.filter_map(number).max().unwrap_or(0).max(0);
    format!("{letter}{}", highest + 1)
}

pub(crate) fn layer_ids(spec: &SongSpec) -> impl Iterator<Item = &str> {
    spec.layers.iter().map(|layer| &*layer.id)
}

pub(crate) fn take_ids(spec: &SongSpec) -> impl Iterator<Item = &str> {
    spec.takes.iter().map(|take| &*take.id)
}

/// The layers of all takes, so the id of a layer that somebody removed isn't used again.
pub(crate) fn layers_of_takes(spec: &SongSpec) -> impl Iterator<Item = &str> {
    spec.takes.iter().map(|take| &*take.layer)
}

/// The takes of a layer in the order in which somebody played them.
pub(crate) fn takes_of<'a>(song: &'a Song, layer: &str) -> Vec<&'a Take> {
    let mut takes: Vec<_> = song
        .spec
        .takes
        .iter()
        .filter(|take| take.layer == layer)
        .collect();
    takes.sort_by_key(|take| take.number);
    takes
}

/// The highest number of a layer's takes.
pub(crate) fn last_number(song: &Song, layer: &str) -> i64 {
    takes_of(song, layer)
        .last()
        .map_or(0, |take| take.number)
        .max(0)
}

/// The name of a new layer of an input: guitar, then guitar 2. `except` is the id of a layer
/// that gives up its name, and a deleted layer has given up its own.
pub(crate) fn layer_name(song: &Song, input: &str, except: &str) -> String {
    let mut name = input.to_owned();
    let mut number = 1;
    while kept_layers(&song.spec).any(|layer| layer.name == name && layer.id != except) {
        number += 1;
        name = format!("{input} {number}");
    }
    name
}

/// Whether [`layer_name`] could have given this name. A name that a person chose stays when
/// the input changes.
pub(crate) fn named_after(name: &str, input: &str) -> bool {
    let Some(rest) = name.strip_prefix(input) else {
        return false;
    };
    rest.is_empty()
        || rest
            .strip_prefix(' ')
            .unwrap_or(rest)
            .parse::<i64>()
            .is_ok_and(|number| number > 1)
}

#[cfg(test)]
mod tests {
    use serde_json::json;

    use super::*;

    fn song() -> SongSpec {
        let song = json!({
            "layers": [{"id": "l1", "name": "guitar", "take": "t2"}],
            "takes": [{"id": "t1", "layer": "l1"}, {"id": "t2", "layer": "l1"}],
            "flags": [{"letter": "A", "name": "chorus", "at": 960_000}],
        });
        serde_json::from_value(song).expect("it is a song")
    }

    fn section(letter: &str) -> Section {
        serde_json::from_value(json!({"letter": letter, "at": 1_440_000})).expect("it is a section")
    }

    /// A conflict can make an edit run again on a Song that has it already.
    #[test]
    fn an_edit_can_run_twice() {
        let (layer, take, letter) = (|| "l1".into(), || "t1".into(), || "A".into());
        for edit in [
            SongEdit::Mute {
                layer: layer(),
                muted: true,
            },
            SongEdit::Solo {
                layer: layer(),
                soloed: true,
            },
            SongEdit::ChooseTake {
                layer: layer(),
                take: take(),
            },
            SongEdit::NameLayer {
                layer: layer(),
                name: "lead".into(),
            },
            SongEdit::Delete {
                layer: layer(),
                deleted: true,
            },
            SongEdit::Title("Lantern Walk".into()),
            SongEdit::ThrowAway {
                take: take(),
                away: true,
            },
            SongEdit::AddSection(section("B")),
            SongEdit::NameSection {
                letter: letter(),
                name: "verse".into(),
            },
            SongEdit::RemoveSection { letter: letter() },
        ] {
            let mut once = song();
            edit.apply(&mut once);
            assert_ne!(once, song(), "{edit:?}");
            let mut twice = once.clone();
            edit.apply(&mut twice);
            assert_eq!(twice, once, "{edit:?}");
        }
    }

    #[test]
    fn an_edit_of_something_that_is_gone_changes_nothing() {
        for edit in [
            SongEdit::Mute {
                layer: "l7".into(),
                muted: true,
            },
            SongEdit::ThrowAway {
                take: "t7".into(),
                away: true,
            },
            SongEdit::ChooseTake {
                layer: "l7".into(),
                take: "t1".into(),
            },
        ] {
            let mut same = song();
            edit.apply(&mut same);
            assert_eq!(same, song(), "{edit:?}");
        }
    }

    #[test]
    fn the_old_name_of_the_sections_is_gone_after_an_edit() {
        let mut spec = song();
        SongEdit::AddSection(section("B")).apply(&mut spec);
        let names: Vec<_> = spec
            .sections
            .iter()
            .map(|each| each.name.as_str())
            .collect();
        assert_eq!((names, spec.flags), (vec!["chorus", ""], vec![]));
    }
}
