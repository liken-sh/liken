//! The lines of a subtitle file that speak of a season. One line about Christmas says little. Thirty
//! of them through the whole film say that the story happens then, so the count has both how many
//! lines there are and how far apart they are.

use std::collections::BTreeMap;

use crate::subtitles::cues::Cue;
use crate::themes::vocabulary::{self, SEASONS, Text};

/// The parts of the running time that a count tells apart.
const TENTHS: i64 = 10;

/// What a subtitle file says about the seasons. A season with no line isn't here.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Evidence {
    /// The version of the vocabulary that the lines were counted with. Somebody who keeps a count
    /// makes it again when this is before [`vocabulary::VERSION`].
    pub vocabulary: i64,
    pub themes: BTreeMap<String, Spread>,
}

/// How many lines name a season, and in how many tenths of the running time.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Spread {
    pub lines: i64,
    pub tenths: i64,
}

impl Spread {
    /// What the lines add to the score of the title.
    pub fn points(self) -> i64 {
        match (self.tenths, self.lines) {
            (7.., 12..) => 4,
            (5.., 8..) => 3,
            (3.., 5..) => 2,
            _ => 0,
        }
    }
}

/// Counts the lines of a file. A song counts too, because a carol on the radio is also a sign. The
/// running time is the start of the last cue, because there is only the subtitle file to read.
pub fn count(cues: &[Cue]) -> Evidence {
    let mut evidence = Evidence {
        vocabulary: vocabulary::VERSION,
        themes: BTreeMap::new(),
    };
    let end = cues
        .iter()
        .map(|cue| cue.span.start)
        .max()
        .unwrap_or_default();
    if end <= 0 {
        return evidence;
    }
    let mut counts = [(0, [false; TENTHS as usize]); 7];
    for cue in cues {
        let text = Text::new(&cue.words);
        let tenth = (i128::from(cue.span.start) * i128::from(TENTHS) / i128::from(end)) as usize;
        for (season, (lines, tenths)) in SEASONS.iter().zip(&mut counts) {
            if season.phrase(&text).is_some() {
                *lines += 1;
                tenths[tenth.min(tenths.len() - 1)] = true;
            }
        }
    }
    for (season, (lines, tenths)) in SEASONS.iter().zip(counts) {
        if lines > 0 {
            let tenths = tenths.iter().filter(|held| **held).count() as i64;
            evidence
                .themes
                .insert(season.theme.to_owned(), Spread { lines, tenths });
        }
    }
    evidence
}

/// The widest spread of a season in the files of a title. A title can have a file in each language,
/// and the vocabulary knows some languages better than others.
pub fn best_spread<'a>(files: impl IntoIterator<Item = &'a Evidence>, theme: &str) -> Spread {
    let spreads = files.into_iter().filter_map(|file| file.themes.get(theme));
    spreads
        .copied()
        .max_by_key(|spread| (spread.tenths, spread.lines))
        .unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn more_lines_in_more_tenths_have_more_points() {
        for (tenths, lines, points) in [
            (7, 12, 4),
            (10, 11, 3),
            (5, 8, 3),
            (4, 50, 2),
            (3, 5, 2),
            (2, 90, 0),
            (10, 4, 0),
        ] {
            assert_eq!(
                Spread { lines, tenths }.points(),
                points,
                "{lines} lines in {tenths} tenths"
            );
        }
    }

    #[test]
    fn the_best_spread_is_the_widest() {
        let file = |lines, tenths| Evidence {
            vocabulary: 1,
            themes: BTreeMap::from([("easter".to_owned(), Spread { lines, tenths })]),
        };
        let files = [file(20, 2), file(4, 3), file(6, 3), file(5, 3)];

        assert_eq!(
            best_spread(&files, "easter"),
            Spread {
                lines: 6,
                tenths: 3
            }
        );
        assert_eq!(best_spread(&files, "summer"), Spread::default());
    }
}
