//! What a Song means: where its bars are, what each layer plays, and its chords. Every
//! place is a frame at the rate of the song.

mod bars;
mod chords;
pub mod pieces;

pub use bars::{Bars, bars, count_in};
pub use chords::{SongChord, chords, chords_of};
pub use pieces::{Piece, end_of, length, pieces};

use recording::{Grid, Layer, Section, Song, SongRecording, SongSpec, Take};

use crate::time::Time;

/// The layers that aren't deleted, in their order.
pub fn kept_layers(spec: &SongSpec) -> impl Iterator<Item = &Layer> {
    spec.layers.iter().filter(|layer| !layer.deleted)
}

/// The tempo that the layers were played to. A song whose layers are all deleted has
/// none, and its next layer decides again.
pub fn played_to(spec: &SongSpec) -> Option<&Grid> {
    kept_layers(spec).next()?;
    spec.grid.as_ref()
}

/// The sections of a song, also when it has them under their old name.
pub fn places(spec: &SongSpec) -> &[Section] {
    if spec.sections.is_empty() {
        &spec.flags
    } else {
        &spec.sections
    }
}

pub fn layer_in<'a>(song: &'a Song, id: &str) -> Option<&'a Layer> {
    song.spec.layers.iter().find(|layer| layer.id == id)
}

pub fn take_in<'a>(song: &'a Song, id: &str) -> Option<&'a Take> {
    song.spec.takes.iter().find(|take| take.id == id)
}

/// What the operator knows about the Recording with this uid.
pub fn recording_in<'a>(song: &'a Song, uid: &str) -> Option<&'a SongRecording> {
    song.status.recordings.iter().find(|held| held.uid == uid)
}

/// Whether a layer has a take that isn't thrown away.
pub fn sounds(song: &Song, layer: &Layer) -> bool {
    take_in(song, &layer.take).is_some_and(|take| !take.thrown_away)
}

/// When the song began: with the first of its Recordings, which can be long before the
/// Song. A Song that nobody has written and that has no Recording has no date.
pub fn date(song: &Song) -> Time {
    let recordings = &song.status.recordings;
    let started = recordings.iter().filter_map(|held| held.started_at);
    let unknown = recordings.is_empty() || recordings.iter().any(|held| held.started_at.is_none());
    // The Song was made while the first one ran, or later.
    let created = song.metadata.creation_timestamp.filter(|_| unknown);
    let mut date = Time::NEVER;
    for at in started.chain(created).map(Time::from) {
        if date.is_never() || at < date {
            date = at;
        }
    }
    date
}

/// How many seconds of a song some frames are.
#[expect(clippy::cast_precision_loss, reason = "no song has 2^53 frames")]
pub fn seconds(frames: i64, song: &Song) -> f64 {
    frames as f64 / song.spec.sample_rate.max(1) as f64
}

#[cfg(test)]
mod tests;
