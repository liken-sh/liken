use recording::{Break, Layer, Song, Take};

use super::{kept_layers, recording_in, take_in};
use crate::numbers::{even, real};

/// A stretch of a Recording that a layer plays. The pieces of a layer follow one another in
/// the song, and never overlap.
#[derive(Clone, Copy, Debug)]
pub struct Piece<'a> {
    pub take: &'a Take,
    /// `from` and `frames` count the frames of the Recording's files.
    pub from: i64,
    pub frames: i64,
    /// `at` and `end` are places in the song. `end` is the frame after the last one.
    pub at: i64,
    pub end: i64,
    /// Nobody knows yet where the take ends, as while somebody plays it. `frames` and `end`
    /// are 0 then.
    pub open: bool,
}

/// Returns what a layer plays, in the order of the song: its take, and before and after it
/// the take that this one is over. That one can be over another in turn. A take with breaks
/// gives several pieces, with silence between them. A take that is thrown away still counts
/// there, because somebody chose the take that needs it.
pub fn pieces<'a>(song: &'a Song, layer: &Layer) -> Vec<Piece<'a>> {
    match take_in(song, &layer.take) {
        Some(chosen) if !chosen.thrown_away => {
            under(song, Some(chosen), i64::MIN, i64::MAX, &mut Vec::new())
        }
        _ => Vec::new(),
    }
}

/// Returns what a take and the ones under it have between two places in the song. `used`
/// has the takes above this one, so a circle in the spec ends.
fn under<'a>(
    song: &'a Song,
    take: Option<&'a Take>,
    low: i64,
    high: i64,
    used: &mut Vec<&'a str>,
) -> Vec<Piece<'a>> {
    let Some(take) = take.filter(|take| !used.contains(&&*take.id) && low < high) else {
        return Vec::new();
    };
    used.push(&take.id);

    let known = end_of(song, take);
    let last = known.unwrap_or(i64::MAX);
    let parts = stretches(take, last);
    let end = match (known, parts.last()) {
        (Some(last), Some(part)) => part.at + in_song(song, take, last - part.from),
        _ => i64::MAX,
    };
    let over = take_in(song, &take.over);
    let mut out = under(song, over, low, high.min(take.at), used);
    for (index, part) in parts.iter().enumerate() {
        let (until, file_end) = match parts.get(index + 1) {
            Some(next) => (
                (part.at + in_song(song, take, next.from - part.from)).min(next.at),
                next.from,
            ),
            None => (end, last),
        };
        let (from, to) = (low.max(part.at), high.min(until));
        if from >= to {
            continue;
        }
        let begin = part.from + in_file(song, take, from - part.at);
        let open = to == i64::MAX;
        let frames = if open {
            0
        } else {
            (part.from + in_file(song, take, to - part.at)).min(file_end) - begin
        };
        out.push(Piece {
            take,
            from: begin,
            frames,
            at: from,
            end: if open { 0 } else { to },
            open,
        });
    }
    out.extend(under(song, over, low.max(end), high, used));
    used.pop();
    out
}

/// Returns where the sound of a take goes on without a break, up to the frame at which the
/// take ends. It leaves out a break that isn't after the one before it, both in the files
/// and in the song, because pieces must not overlap.
fn stretches(take: &Take, last: i64) -> Vec<Break> {
    let mut held = Break {
        from: take.from,
        at: take.at,
        ..Break::default()
    };
    let mut parts = vec![held.clone()];
    for next in &take.breaks {
        if next.from > held.from && next.at > held.at && next.from < last {
            held = next.clone();
            parts.push(held.clone());
        }
    }
    parts
}

/// Returns the frame of the Recording's files at which a take ends, if anybody knows it. A
/// take without `frames` ends where the next take of the same Recording begins, or with the
/// Recording. A program that died in the middle of a take leaves one like that.
pub fn end_of(song: &Song, take: &Take) -> Option<i64> {
    if let Some(frames) = take.frames {
        return Some(take.from + frames);
    }
    let next = song
        .spec
        .takes
        .iter()
        .filter(|other| other.recording.uid == take.recording.uid && other.from > take.from);
    let held = recording_in(song, &take.recording.uid).filter(|held| held.frames > 0);
    next.map(|other| other.from)
        .chain(held.map(|held| held.frames.max(take.from)))
        .min()
}

/// Returns the frame at which the last layer ends. A muted layer counts. A deleted one and a
/// take that is still being played don't.
pub fn length(song: &Song) -> i64 {
    kept_layers(&song.spec)
        .flat_map(|layer| pieces(song, layer))
        .map(|piece| piece.end)
        .max()
        .unwrap_or(0)
        .max(0)
}

/// Converts a number of frames of a take's files to frames of the song. A Recording whose
/// rate isn't known yet has the rate of the song.
pub fn in_song(song: &Song, take: &Take, frames: i64) -> i64 {
    convert(frames, rate_of(song, take), song.spec.sample_rate)
}

fn in_file(song: &Song, take: &Take, frames: i64) -> i64 {
    convert(frames, song.spec.sample_rate, rate_of(song, take))
}

fn rate_of(song: &Song, take: &Take) -> i64 {
    match recording_in(song, &take.recording.uid) {
        Some(held) if held.sample_rate > 0 => held.sample_rate,
        _ => song.spec.sample_rate,
    }
}

/// Rounds to the nearest frame, and a half to the even one, as the player does.
fn convert(frames: i64, from: i64, to: i64) -> i64 {
    if from == to || from <= 0 {
        return frames;
    }
    even(real(frames) * real(to) / real(from))
}
