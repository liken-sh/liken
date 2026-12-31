use recording::{Layer, Song, Take, TakeChords};

use super::pieces::in_song;
use super::{kept_layers, pieces};
use crate::numbers::real;

/// How close two parts of a chord are, in seconds, when they are one. One take that goes on
/// where another one ends can cut a chord in two.
const JOINED: f64 = 0.3;

/// A chord with its place in the song. `end` is the frame after the last one.
#[derive(Clone, Debug, PartialEq)]
pub struct SongChord {
    /// It's empty where something sounds whose name isn't sure.
    pub name: String,
    pub at: i64,
    pub end: i64,
}

/// Returns the entry of a take. When somebody gave the take another input, the chords of the
/// one before aren't its own any more.
pub fn chords_of<'a>(song: &'a Song, take: &Take) -> Option<&'a TakeChords> {
    let found = song
        .status
        .chords
        .iter()
        .find(|held| held.take == take.id)?;
    found
        .inputs
        .iter()
        .all(|name| take.inputs.contains(name))
        .then_some(found)
}

/// Returns the chords of the song and the layer that they come from: the first kept one that
/// plays a chord with a name. A muted layer counts, because the song doesn't change with a
/// mute. `counts` says whether the chords of these tracks may be there at all.
///
/// `awaited` says whether somebody is about to find the chords of a take. There are no chords
/// while the first layer waits for its own, so the ones of the next layer don't show for a
/// moment.
pub fn chords(
    song: &Song,
    counts: impl Fn(&[String]) -> bool,
    awaited: impl Fn(&Take) -> bool,
) -> Option<(&Layer, Vec<SongChord>)> {
    for layer in kept_layers(&song.spec) {
        let chords = chords_in(song, layer, &counts);
        if chords.iter().any(|chord| !chord.name.is_empty()) {
            return Some((layer, chords));
        }
        if pieces(song, layer)
            .iter()
            .any(|piece| !piece.open && counts(&piece.take.inputs) && awaited(piece.take))
        {
            break;
        }
    }
    None
}

fn chords_in(song: &Song, layer: &Layer, counts: impl Fn(&[String]) -> bool) -> Vec<SongChord> {
    let mut chords: Vec<SongChord> = Vec::new();
    let mut add = |next: SongChord| match chords.last_mut() {
        Some(last)
            if last.name == next.name
                && real(next.at - last.end) < JOINED * real(song.spec.sample_rate) =>
        {
            last.end = next.end
        }
        _ => chords.push(next),
    };
    for piece in pieces(song, layer).iter().filter(|piece| !piece.open) {
        let found = chords_of(song, piece.take);
        if !counts(found.map_or(&piece.take.inputs, |found| &found.inputs)) {
            continue;
        }
        let Some(found) = found else {
            // Nobody has heard this take yet.
            add(SongChord {
                name: String::new(),
                at: piece.at,
                end: piece.end,
            });
            continue;
        };
        for chord in &found.chords {
            let (from, to) = (
                chord.from.max(piece.from),
                (chord.from + chord.frames).min(piece.from + piece.frames),
            );
            if from < to {
                let place = |frame: i64| piece.at + in_song(song, piece.take, frame - piece.from);
                add(SongChord {
                    name: chord.name.clone(),
                    at: place(from),
                    end: place(to),
                });
            }
        }
    }
    chords
}
