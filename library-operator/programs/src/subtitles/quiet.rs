//! The stretches of a video where nobody speaks, and the two marks that they give. The credits and
//! a title sequence have music and no dialogue. So a long quiet stretch at the end is a sign of the
//! credits, and a shorter one near the start is a sign of the intro.

use serde::{Deserialize, Serialize};

use super::Span;

/// The shortest stretch that is the credits. A pause in a scene is rarely that long.
const CREDITS: i64 = 45_000;
/// The most dialogue after the start of the credits that is one scene, and not the story.
const LONGEST_SCENE: i64 = 3 * 60_000;
/// A title sequence has half a minute to two minutes. A shorter pause is a part of a scene.
const SHORTEST_INTRO: i64 = 30_000;
const LONGEST_INTRO: i64 = 2 * 60_000;
/// An intro ends before this. A later stretch is a scene with no words.
const LATEST_INTRO: i64 = 10 * 60_000;

/// When a subtitle file has dialogue: the start of the first line, the end of the last one, and the
/// stretches between two lines that are long enough for one of the marks. A song is not dialogue.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(default)]
pub struct Dialogue {
    pub first: i64,
    pub last: i64,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub gaps: Vec<Span>,
}

impl Dialogue {
    /// The dialogue of the spoken lines, in any order. None without a line.
    pub fn of(mut lines: Vec<Span>) -> Option<Self> {
        lines.sort_by_key(|line| line.start);
        let (first, rest) = lines.split_first()?;
        let mut dialogue = Self {
            first: first.start,
            last: first.end,
            gaps: Vec::new(),
        };
        for line in rest {
            if line.start - dialogue.last >= SHORTEST_INTRO {
                dialogue.gaps.push(Span {
                    start: dialogue.last,
                    end: line.start,
                });
            }
            dialogue.last = dialogue.last.max(line.end);
        }
        Some(dialogue)
    }

    /// Where the credits of a video of this length start.
    ///
    /// They start after the last line, when the quiet from there to the end is long enough. They
    /// start earlier, at the last long stretch of the second half, when the dialogue after it is no
    /// longer than a scene in or after the credits.
    pub fn credits_start(&self, duration: i64) -> Option<i64> {
        let in_second_half = |start: i64| start.saturating_mul(2) >= duration;
        let long =
            |gap: &&Span| gap.end.saturating_sub(gap.start) >= CREDITS && in_second_half(gap.start);
        let stretch = self.gaps.iter().rfind(long);
        let start = match stretch {
            Some(stretch) if self.last.saturating_sub(stretch.end) <= LONGEST_SCENE => {
                stretch.start
            }
            _ if duration.saturating_sub(self.last) >= CREDITS => self.last,
            _ => return None,
        };
        (start >= 0 && in_second_half(start) && start < duration).then_some(start)
    }

    /// The intro of a video of this length: the first stretch with the length of one that ends early
    /// enough. The time before the first line is such a stretch too, for a video that starts with its
    /// titles.
    pub fn intro(&self, duration: i64) -> Option<Span> {
        let latest = LATEST_INTRO.min(duration / 2);
        let opening = Span {
            start: 0,
            end: self.first,
        };
        std::iter::once(&opening)
            .chain(&self.gaps)
            .take_while(|stretch| stretch.end <= latest)
            .find(|stretch| {
                (SHORTEST_INTRO..=LONGEST_INTRO)
                    .contains(&stretch.end.saturating_sub(stretch.start))
            })
            .copied()
    }

    /// The text of the catalog's column `dialogue`.
    pub fn column(&self) -> String {
        serde_json::to_string(self).unwrap_or_default()
    }

    /// The dialogue of a column. None for an empty one, and for one that can't be read.
    pub fn from_column(text: &str) -> Option<Self> {
        serde_json::from_str(text).ok()
    }
}

#[cfg(test)]
mod tests {
    use serde::Deserialize;

    use super::*;
    use crate::recorded;

    #[derive(Deserialize)]
    struct Case {
        column: String,
        again: String,
        held: bool,
    }

    #[test]
    fn a_column_reads_as_recorded() {
        recorded::each("subtitles/columns.jsonl", |case: Case| {
            let dialogue = Dialogue::from_column(&case.column);
            assert_eq!(dialogue.is_some(), case.held, "{}", case.column);
            assert_eq!(
                dialogue.as_ref().map(Dialogue::column).unwrap_or_default(),
                case.again,
                "{}",
                case.column
            );
        });
    }
}
