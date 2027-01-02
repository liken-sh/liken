//! The chapters whose titles name the credits or the intro.

use volume::ledger::{Chapter, Probe};

use super::milliseconds;
use crate::subtitles::Span;

const CREDITS: [&str; 3] = ["credit", "outro", "end title"];
const INTRO: [&str; 5] = ["intro", "opening", "main title", "title sequence", "theme"];

fn names(chapter: &Chapter, words: &[&str]) -> bool {
    // One letter stays one, so that İ is i and not an i with a dot above it.
    let title: String = chapter
        .title
        .chars()
        .filter_map(|letter| letter.to_lowercase().next())
        .collect();
    words.iter().any(|word| title.contains(word))
}

/// The start of the first chapter of the credits in the second half of a file, in milliseconds, and 0
/// for none. Credits in the first half are the opening titles.
pub fn credits(probe: &Probe) -> i64 {
    let duration = milliseconds(probe.duration);
    let chapters = probe
        .chapters
        .iter()
        .filter(|chapter| names(chapter, &CREDITS));
    chapters
        .map(|chapter| milliseconds(chapter.start))
        .find(|start| *start > 0 && start.saturating_mul(2) >= duration)
        .unwrap_or_default()
}

/// The first chapter of the intro in the first half of a file, up to the next chapter. The last
/// chapter has its own end. An empty span is none.
pub fn intro(probe: &Probe) -> Span {
    let duration = milliseconds(probe.duration);
    for (at, chapter) in probe.chapters.iter().enumerate() {
        let start = milliseconds(chapter.start);
        if !names(chapter, &INTRO) || start.saturating_mul(2) >= duration {
            continue;
        }
        let end = probe
            .chapters
            .get(at + 1)
            .map_or(chapter.end, |next| next.start);
        if milliseconds(end) > start {
            return Span {
                start,
                end: milliseconds(end),
            };
        }
    }
    Span::default()
}
