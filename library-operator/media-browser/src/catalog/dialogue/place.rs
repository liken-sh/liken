// Where in one video the words of an ask are. The index answers which
// videos hold them, and this module walks the lines of one of them to the
// place that meets the most of the words in the fewest.

use super::Quote;
use super::ask::Words;
use super::spoken;
use super::srt::Line;

/// The best place in one video.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Place {
    /// When the first line of the quote starts, in the video file.
    pub start_ms: i64,
    pub quote: Quote,
    /// How well the place meets the words. A higher score is a better one.
    pub score: usize,
}

// How many words of the video a match may run past the words of the ask,
// which is the slack of the widest read.
const SLACK: usize = 4;

// One folded word, and the line and the written word it came from.
struct Token {
    word: String,
    line: usize,
    written: usize,
}

/// The place in these lines that meets the words best, or nothing where no
/// line holds any of them.
pub fn find(lines: &[Line], asked: &Words) -> Option<Place> {
    let tokens = tokens(lines);
    let mut best: Option<(usize, usize, usize)> = None;
    for start in 0..tokens.len() {
        let Some((met, last)) = from(&tokens, start, asked) else {
            continue;
        };
        let over = best.map_or(0, |(score, _, _)| score);
        // Reading the order costs the most, so it is read only where the
        // place could still win. The first of equals stays, which is the
        // first time the line is said.
        if met * (MET + ORDERED) <= over {
            continue;
        }
        let between = (last - start + 1) - met;
        let score = (met * MET + ordered(&tokens[start..=last], asked) * ORDERED)
            .saturating_sub(between * ORDERED);
        if score > over {
            best = Some((score, start, last));
        }
    }
    let (score, first, last) = best?;
    let (first, last) = (&tokens[first], &tokens[last]);

    let mut words = Vec::new();
    let mut met = (0, 0);
    for (line, held) in lines
        .iter()
        .enumerate()
        .take(last.line + 1)
        .skip(first.line)
    {
        let before = words.len();
        words.extend(held.text.split_whitespace().map(str::to_string));
        if line == first.line {
            met.0 = before + first.written;
        }
        if line == last.line {
            met.1 = before + last.written;
        }
    }
    Some(Place {
        start_ms: lines[first.line].start_ms,
        quote: Quote { words, met },
        score,
    })
}

fn tokens(lines: &[Line]) -> Vec<Token> {
    let mut tokens = Vec::new();
    for (line, held) in lines.iter().enumerate() {
        for (written, text) in held.text.split_whitespace().enumerate() {
            tokens.extend(spoken::words(text).into_iter().map(|word| Token {
                word,
                line,
                written,
            }));
        }
    }
    tokens
}

// What a word is worth. The words a place meets count first. Between places
// that meet as many, a word met in the order it was asked counts for a
// place, and a word that stands between two of them counts against it.
const MET: usize = 100;
const ORDERED: usize = 10;

// Whether a word of the video is the word at this place of the ask. The
// last word a person types may not be whole yet.
fn meets(token: &Token, asked: &Words, place: usize) -> bool {
    match asked.open && place + 1 == asked.words.len() {
        true => token.word.starts_with(asked.words[place].as_str()),
        false => token.word == asked.words[place],
    }
}

// The match that starts at one token: how many words of the ask it met, each
// one once, and the last token it met.
fn from(tokens: &[Token], start: usize, asked: &Words) -> Option<(usize, usize)> {
    let count = asked.words.len();
    let mut seen = vec![false; count];
    let mut meet = |token: &Token| {
        let place = (0..count).find(|place| !seen[*place] && meets(token, asked, *place));
        if let Some(place) = place {
            seen[place] = true;
        }
        place.is_some()
    };
    if !meet(&tokens[start]) {
        return None;
    }
    let end = (start + count + SLACK).min(tokens.len());
    let (mut met, mut last) = (1, start);
    for (offset, token) in tokens[start + 1..end].iter().enumerate() {
        if meet(token) {
            met += 1;
            last = start + 1 + offset;
        }
    }
    Some((met, last))
}

// How many words of the ask these tokens hold in the order it asked them,
// whatever stands between: the longest common subsequence of the two.
fn ordered(tokens: &[Token], asked: &Words) -> usize {
    let mut row = vec![0; asked.words.len() + 1];
    for token in tokens {
        let mut before = 0;
        for place in 0..asked.words.len() {
            let above = row[place + 1];
            row[place + 1] = match meets(token, asked, place) {
                true => before + 1,
                false => above.max(row[place]),
            };
            before = above;
        }
    }
    row[asked.words.len()]
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::catalog::dialogue::ask::Ask;

    fn lines() -> Vec<Line> {
        [
            (1_000, "Is the boat ready?"),
            (5_000, "Take the lantern to the boat."),
            (9_000, "- Bring the lantern\ndown to"),
            (11_000, "the boat, will you?"),
            (60_000, "I'm gonna bring the lantern down."),
        ]
        .into_iter()
        .map(|(start_ms, text)| Line {
            start_ms,
            text: text.into(),
        })
        .collect()
    }

    fn found(text: &str) -> Option<(i64, String)> {
        let words = Ask {
            text: text.into(),
            named: Vec::new(),
        }
        .words()
        .unwrap();
        find(&lines(), &words).map(|place| {
            let (first, last) = place.quote.met;
            (place.start_ms, place.quote.words[first..=last].join(" "))
        })
    }

    #[test]
    fn a_line_is_found_at_its_time_with_the_words_it_was_asked_by() {
        let cases = [
            ("the lantern to the bo", 5_000, "the lantern to the boat."),
            (
                "bring the lantern down to the boat",
                9_000,
                "Bring the lantern down to the boat,",
            ),
            // One word is wrong, and the rest say which line it is.
            (
                "bring a lantern down to the boat",
                9_000,
                "Bring the lantern down to the boat,",
            ),
            ("going to bring the", 60_000, "gonna bring the"),
        ];
        for (text, start, met) in cases {
            assert_eq!(found(text), Some((start, met.to_string())), "{text}");
        }
    }

    #[test]
    fn a_quote_that_runs_over_two_lines_holds_both_whole() {
        let words = Ask {
            text: "down to the boat".into(),
            named: Vec::new(),
        }
        .words()
        .unwrap();
        let place = find(&lines(), &words).unwrap();
        assert_eq!(
            place.quote.words.join(" "),
            "- Bring the lantern down to the boat, will you?"
        );
        assert_eq!(place.quote.met, (4, 7));
    }

    #[test]
    fn words_that_are_nowhere_are_found_nowhere() {
        assert_eq!(found("somewhere quite else"), None);
    }
}
