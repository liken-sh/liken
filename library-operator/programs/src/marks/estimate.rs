//! Where the credits of each video start and where its intro is, from every clue in the catalog. A
//! screen shows the next episode at the credits, offers to skip the intro, and counts a video as
//! watched at the credits. Every reader takes this one answer as it is.
//!
//! There are four groups of clues for the credits. A group counts only when those before it have
//! nothing:
//!
//! 1. The place where the titles model found the end titles, when the model was sure.
//! 2. The marks of the providers, and a chapter with the name of the credits. The credits start no
//!    later than a preview of the next episode, which comes after them.
//! 3. The length of the credits of the other episodes, and the quiet stretches in the subtitles.
//! 4. For a film, its end without a face.
//!
//! Between the clues of a group, the latest one is the credits, because a card that comes late costs
//! less than one that covers the end of the story. The earliest one is the intro.

use std::collections::HashMap;

use super::{CREDITS, CREDITS_PLACEMENT, INTRO, POST_CREDITS, PREVIEW};
use crate::catalog::files::MarkRow;
use crate::subtitles::Span;
use crate::subtitles::quiet::Dialogue;

/// The sources of an answer: the titles model, the faces, and every other clue.
const FROM_TITLES: &str = "titles";
const FROM_FACES: &str = "faces";
const FROM_CLUES: &str = "estimate";

const CREDITS_ORDINAL: i64 = -1;
const INTRO_ORDINAL: i64 = -2;
const SCENE_ORDINAL: i64 = -4;

/// The model is sure from this confidence on. Of 120 videos that a person checked, it had 82 with
/// that much, each within 10 seconds of the credits. Below it, some places were minutes late.
const SURE: f64 = 0.6;

/// The most that the starts of the intros of a season may differ, in milliseconds. With more, the
/// episodes open in different ways, and say nothing about another one.
const INTRO_SPREAD: i64 = 30_000;

/// The end without a face starts in the last 15 % of a film and lasts two minutes, because a film
/// can have long scenes without one.
const FACELESS_PERCENT: i64 = 15;
const SHORTEST_FACELESS: i64 = 120_000;
/// The credits start this much after the last face, because many stories end with a landscape.
const FACELESS_DELAY: i64 = 90_000;

/// The main video of a movie or an episode, with its clues. Times are in milliseconds.
#[derive(Clone, Debug, Default)]
pub struct Video {
    pub path: String,
    pub duration: i64,
    /// The series of an episode, and empty for a film.
    pub series: String,
    pub season: i64,
    /// The start of the chapter of the credits, and 0 for none.
    pub credits_chapter: i64,
    /// The chapter of the intro, and an empty span for none.
    pub intro_chapter: Span,
    /// The marks of the providers and of the titles model, by their ordinal.
    pub marks: Vec<MarkRow>,
    pub dialogue: Option<Dialogue>,
    /// Where the end without a face starts, and 0 for none.
    pub faceless: i64,
    pub is_animation: bool,
}

/// The answers for the videos, by path, with the credits before the intro and the scene last.
pub fn estimates(videos: &[Video]) -> Vec<MarkRow> {
    let mut lengths: HashMap<&str, Vec<i64>> = HashMap::new();
    let mut intros: HashMap<(&str, i64), Vec<Span>> = HashMap::new();
    for video in videos.iter().filter(|video| !video.series.is_empty()) {
        if let Some(credits) = video.exact_credits() {
            lengths
                .entry(&video.series)
                .or_default()
                .push(video.duration - credits.start);
        }
        // A title sequence can change between seasons, and the length of the credits rarely does.
        if let Some(intro) = video.exact_intro() {
            intros
                .entry((&video.series, video.season))
                .or_default()
                .push(intro);
        }
    }
    let mut rows = Vec::new();
    for video in videos {
        let lengths = lengths
            .get(video.series.as_str())
            .map_or(&[][..], Vec::as_slice);
        let intros = intros
            .get(&(video.series.as_str(), video.season))
            .map_or(&[][..], Vec::as_slice);
        rows.extend(video.credits(lengths));
        rows.extend(video.intro(intros));
        rows.extend(video.scene());
    }
    rows.sort_by(|one, other| {
        one.path
            .cmp(&other.path)
            .then(other.ordinal.cmp(&one.ordinal))
    });
    rows
}

struct Credits {
    start: i64,
    end: Option<i64>,
    source: &'static str,
}

impl Video {
    fn is_in_first_half(&self, time: i64) -> bool {
        time >= 0 && time.saturating_mul(2) < self.duration
    }

    fn is_in_second_half(&self, time: i64) -> bool {
        time.saturating_mul(2) >= self.duration && time < self.duration
    }

    fn row(&self, ordinal: i64, kind: &str, start: i64, end: Option<i64>, source: &str) -> MarkRow {
        MarkRow {
            path: self.path.clone(),
            ordinal,
            kind: kind.to_owned(),
            start: Some(start),
            end,
            source: source.to_owned(),
            confidence: None,
        }
    }

    /// What the providers say of a kind: a span for each thing that they mark. A provider can have
    /// several answers for one, from different people. Those overlap, and the median of their starts
    /// and of their ends is the span.
    fn provided(&self, kind: &str) -> Vec<Span> {
        let mut answers: Vec<Span> = self
            .marks
            .iter()
            .filter(|mark| mark.kind == kind)
            // A mark without a start or an end is open there.
            .map(|mark| Span {
                start: mark.start.unwrap_or(0),
                end: mark.end.unwrap_or(self.duration),
            })
            .filter(|span| span.start >= 0 && span.end > span.start)
            .collect();
        answers.sort_by_key(|span| span.start);

        let mut groups: Vec<Vec<Span>> = Vec::new();
        let mut reach = 0;
        for span in answers {
            match groups.last_mut() {
                Some(group) if span.start < reach => group.push(span),
                _ => groups.push(vec![span]),
            }
            reach = reach.max(span.end);
        }
        let median_span = |group: &Vec<Span>| Span {
            start: median(group.iter().map(|span| span.start)),
            end: median(group.iter().map(|span| span.end)),
        };
        groups
            .iter()
            .map(median_span)
            .filter(|span| span.end > span.start)
            .collect()
    }

    /// Credits in the first half of a video are its opening titles.
    fn provided_late(&self, kind: &str) -> Vec<Span> {
        let mut spans = self.provided(kind);
        spans.retain(|span| self.is_in_second_half(span.start));
        spans
    }

    fn sure_placement(&self) -> Option<i64> {
        let placements = self
            .marks
            .iter()
            .filter(|mark| mark.kind == CREDITS_PLACEMENT);
        placements
            .filter(|mark| mark.confidence.is_some_and(|confidence| confidence >= SURE))
            .filter_map(|mark| mark.start)
            .find(|start| self.is_in_second_half(*start))
    }

    /// The credits from the first two groups of clues.
    fn exact_credits(&self) -> Option<Credits> {
        let provided = self.provided_late(CREDITS);
        let (start, source) = match self.sure_placement() {
            Some(start) => (start, FROM_TITLES),
            None => {
                let chapter = Some(self.credits_chapter)
                    .filter(|start| *start > 0 && self.is_in_second_half(*start));
                let latest = provided.first().map(|span| span.start).max(chapter);
                let preview = self.provided_late(PREVIEW).first().map(|span| span.start);
                (latest.into_iter().chain(preview).min()?, FROM_CLUES)
            }
        };
        // The credits end where the providers say, so that a screen knows that something follows.
        let end = provided
            .first()
            .map(|span| span.end)
            .filter(|end| *end > start && *end < self.duration);
        Some(Credits { start, end, source })
    }

    /// The credits, with the lengths of those of the other episodes.
    fn credits(&self, lengths: &[i64]) -> Option<MarkRow> {
        if let Some(Credits { start, end, source }) = self.exact_credits() {
            return Some(self.row(CREDITS_ORDINAL, CREDITS, start, end, source));
        }
        let of_the_others =
            (!lengths.is_empty()).then(|| self.duration - median(lengths.iter().copied()));
        let quiet = self
            .dialogue
            .as_ref()
            .and_then(|dialogue| dialogue.credits_start(self.duration));
        let latest = [of_the_others, quiet]
            .into_iter()
            .flatten()
            .filter(|start| self.is_in_second_half(*start))
            .max();
        let (start, source) = match latest {
            Some(start) => (start, FROM_CLUES),
            None => (self.faceless_credits()?, FROM_FACES),
        };
        Some(self.row(CREDITS_ORDINAL, CREDITS, start, None, source))
    }

    /// The credits from the end without a face. Few drawn faces are found, and the credits of an
    /// episode are shorter than this can tell, so it is for films with actors.
    fn faceless_credits(&self) -> Option<i64> {
        let start = self.faceless;
        let is_film = self.series.is_empty() && !self.is_animation;
        let is_late = start > 0
            && start.saturating_mul(100) >= self.duration.saturating_mul(100 - FACELESS_PERCENT);
        let is_long = self.duration - start >= SHORTEST_FACELESS;
        (is_film && is_late && is_long).then_some(start + FACELESS_DELAY)
    }

    /// The scene after the credits that a provider states as two spans of credits with a gap between
    /// them. It is a mark of its own, because the answer for the credits is one span.
    fn scene(&self) -> Option<MarkRow> {
        let provided = self.provided_late(CREDITS);
        let [first, .., last] = provided.as_slice() else {
            return None;
        };
        (last.start > first.end).then(|| {
            self.row(
                SCENE_ORDINAL,
                POST_CREDITS,
                first.end,
                Some(last.start),
                FROM_CLUES,
            )
        })
    }

    /// The intro from the providers and the chapters. Where both mark the same one, the providers are
    /// more exact.
    fn exact_intro(&self) -> Option<Span> {
        let mut provided = self.provided(INTRO);
        provided.retain(|span| self.is_in_first_half(span.start));
        let chapter = Some(self.intro_chapter)
            .filter(|span| span.end > span.start && self.is_in_first_half(span.start));
        match (provided.first().copied(), chapter) {
            (Some(first), Some(chapter)) => {
                let is_same = provided
                    .iter()
                    .any(|span| chapter.start < span.end && span.start < chapter.end);
                Some(if is_same || first.start <= chapter.start {
                    first
                } else {
                    chapter
                })
            }
            (first, chapter) => first.or(chapter),
        }
    }

    /// The intro, with those of the other episodes of the season.
    fn intro(&self, others: &[Span]) -> Option<MarkRow> {
        let inferred = || {
            let of_the_others = (!self.series.is_empty())
                .then(|| common_intro(others))
                .flatten();
            let quiet = self
                .dialogue
                .as_ref()
                .and_then(|dialogue| dialogue.intro(self.duration));
            let spans = [of_the_others, quiet].into_iter().flatten();
            spans
                .filter(|span| self.is_in_first_half(span.start) && span.end <= self.duration)
                .min_by_key(|span| span.start)
        };
        let span = self.exact_intro().or_else(inferred)?;
        Some(self.row(INTRO_ORDINAL, INTRO, span.start, Some(span.end), FROM_CLUES))
    }
}

/// The intro that the episodes of a season agree on. One episode alone shows no agreement.
fn common_intro(spans: &[Span]) -> Option<Span> {
    let starts = || spans.iter().map(|span| span.start);
    if spans.len() < 2 || starts().max()? - starts().min()? > INTRO_SPREAD {
        return None;
    }
    let start = median(starts());
    Some(Span {
        start,
        end: start + median(spans.iter().map(|span| span.end - span.start)),
    })
}

/// The value in the middle, or the mean of the two in the middle. 0 for no value.
fn median(values: impl Iterator<Item = i64>) -> i64 {
    let mut sorted: Vec<i64> = values.collect();
    sorted.sort_unstable();
    let middle = sorted.len() / 2;
    match sorted.len() {
        0 => 0,
        count if count % 2 == 0 => {
            (sorted[middle - 1].saturating_add(sorted[middle]) as f64 / 2.0).round() as i64
        }
        _ => sorted[middle],
    }
}

#[cfg(test)]
mod tests {
    use serde::{Deserialize, Serialize};

    use super::*;
    use crate::recorded;

    #[derive(Deserialize)]
    struct Case {
        files: Vec<File>,
        rows: Vec<Mark>,
    }

    #[derive(Deserialize)]
    struct File {
        path: String,
        duration: i64,
        series: String,
        season: i64,
        chapter: i64,
        intro: Span,
        marks: Vec<Mark>,
        dialogue: String,
        faceless: i64,
        animation: bool,
    }

    #[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
    struct Mark {
        path: String,
        ordinal: i64,
        kind: String,
        start: Option<i64>,
        end: Option<i64>,
        source: String,
        confidence: Option<f64>,
    }

    impl From<Mark> for MarkRow {
        fn from(
            Mark {
                path,
                ordinal,
                kind,
                start,
                end,
                source,
                confidence,
            }: Mark,
        ) -> Self {
            Self {
                path,
                ordinal,
                kind,
                start,
                end,
                source,
                confidence,
            }
        }
    }

    impl From<MarkRow> for Mark {
        fn from(
            MarkRow {
                path,
                ordinal,
                kind,
                start,
                end,
                source,
                confidence,
            }: MarkRow,
        ) -> Self {
            Self {
                path,
                ordinal,
                kind,
                start,
                end,
                source,
                confidence,
            }
        }
    }

    impl From<File> for Video {
        fn from(file: File) -> Self {
            Self {
                path: file.path,
                duration: file.duration,
                series: file.series,
                season: file.season,
                credits_chapter: file.chapter,
                intro_chapter: file.intro,
                marks: file.marks.into_iter().map(MarkRow::from).collect(),
                dialogue: Dialogue::from_column(&file.dialogue),
                faceless: file.faceless,
                is_animation: file.animation,
            }
        }
    }

    #[test]
    fn the_clues_give_the_recorded_answers() {
        recorded::each("marks/estimates.jsonl", |case: Case| {
            let videos: Vec<Video> = case.files.into_iter().map(Video::from).collect();
            let rows: Vec<Mark> = estimates(&videos).into_iter().map(Mark::from).collect();
            assert_eq!(rows, case.rows, "{videos:#?}");
        });
    }
}
