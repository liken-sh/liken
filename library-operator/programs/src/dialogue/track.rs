//! The track of a video with its dialogue in one language. media-operator chooses the track to show
//! by the same flags and names, so a person searches the text that the video shows.

use crate::language::canonical;
use crate::letters::is_letter;
use crate::subtitles::tracks::Track;

/// The word in the name of a track or a file with a commentary.
pub const COMMENTARY: &str = "commentary";

/// A track with fewer than one line for so many of the largest track in its language has only the
/// lines in a foreign language, also where neither a flag nor its name says that.
const FORCED_SHARE: usize = 5;

/// In the order in which they are taken. A commentary isn't the dialogue, so it has none.
#[derive(Clone, Copy, Debug, Eq, Ord, PartialEq, PartialOrd)]
enum Rank {
    Full,
    HearingImpaired,
    Forced,
}

/// The track in a language, as `language::canonical` has it. Of two with one rank, it is the one
/// with more lines. A track without an index can't be read, so it is never the one.
pub fn of_a_language<'a>(tracks: &'a [Track], language: &str) -> Option<&'a Track> {
    let held = || {
        tracks.iter().filter(|track| {
            track.cues > 0 && !is_commentary(track) && canonical(&track.language) == language
        })
    };
    let largest = held().map(|track| track.cues).max()?;
    held().min_by_key(|track| (rank(track, largest), std::cmp::Reverse(track.cues)))
}

/// Why no track has one of these languages: the one that there is can't be read, or there is none.
pub fn why_none(tracks: &[Track], wanted: &[String]) -> String {
    let unread = tracks
        .iter()
        .filter(|track| !is_commentary(track))
        .find_map(|track| {
            let miss = track.miss.as_ref()?;
            let language = canonical(&track.language);
            (language.is_empty() || wanted.contains(&language)).then(|| miss.to_string())
        });
    unread.unwrap_or_else(|| format!("no text track in {}", wanted.join(", ")))
}

fn is_commentary(track: &Track) -> bool {
    track.commentary || track.name.to_lowercase().contains(COMMENTARY)
}

fn rank(track: &Track, largest: usize) -> Rank {
    let name = track.name.to_lowercase();
    let has_word = |wanted: &[&str]| {
        name.split(|letter: char| !is_letter(letter))
            .any(|word| wanted.contains(&word))
    };
    if track.forced
        || name.contains("forc")
        || has_word(&["signs"])
        || track.cues.saturating_mul(FORCED_SHARE) < largest
    {
        Rank::Forced
    } else if track.hearing_impaired || has_word(&["sdh", "cc", "hi"]) {
        Rank::HearingImpaired
    } else {
        Rank::Full
    }
}

#[cfg(test)]
mod tests {
    use serde::Deserialize;

    use super::*;
    use crate::recorded;

    #[derive(Deserialize)]
    struct Recorded {
        language: String,
        name: String,
        forced: bool,
        impaired: bool,
        commentary: bool,
        cues: usize,
    }

    #[derive(Deserialize)]
    struct Case {
        tracks: Vec<Recorded>,
        language: String,
        /// The place of the track in the list, and -1 for none.
        chosen: i64,
    }

    #[test]
    fn the_track_is_the_recorded_one() {
        recorded::each("dialogue/choices.jsonl", |case: Case| {
            let of_a_case = |held: &Recorded| {
                let mut track = Track::default();
                (track.language, track.name) = (held.language.clone(), held.name.clone());
                (track.forced, track.hearing_impaired, track.commentary) =
                    (held.forced, held.impaired, held.commentary);
                track.cues = held.cues;
                track
            };
            let tracks: Vec<Track> = case.tracks.iter().map(of_a_case).collect();
            let chosen = of_a_language(&tracks, &case.language);
            let place = tracks
                .iter()
                .position(|track| chosen.is_some_and(|chosen| std::ptr::eq(chosen, track)));
            assert_eq!(
                place.map_or(-1, |place| place as i64),
                case.chosen,
                "{} of {tracks:?}",
                case.language
            );
        });
    }
}
