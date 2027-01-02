//! The cues of a text subtitle file: SubRip, WebVTT, and the two versions of SubStation.

use std::borrow::Cow;

use super::{Span, extension};

/// The most cues of one file. A film has one or two thousand, and a file of typeset signs has tens
/// of thousands. A file of 8 MB can have hundreds of thousands with no words, and a cue in memory is
/// larger than its line.
const MOST_CUES: usize = 200_000;

/// A cue whose two times could be read.
#[derive(Clone, Debug, PartialEq)]
pub struct Cue {
    pub span: Span,
    /// The text without its markup.
    pub words: String,
    /// Whether somebody says the words. False for a song, and for a cue with no words.
    pub spoken: bool,
}

impl Cue {
    fn new(start: i64, end: i64, text: &str) -> Self {
        let words = without_markup(text);
        let spoken = is_spoken(&words);
        Self {
            span: Span { start, end },
            words,
            spoken,
        }
    }
}

/// Every cue of a file. The extension of its name says which format it has.
pub fn read(name: &str, data: &[u8]) -> Vec<Cue> {
    let mut cues = Vec::new();
    each(name, data, |cue| cues.push(cue));
    cues
}

/// Gives every cue of a file to `take`, for a caller that doesn't need the words of all of them at
/// once.
pub fn each(name: &str, data: &[u8], mut take: impl FnMut(Cue)) {
    let cues: &mut dyn Iterator<Item = Cue> = match extension(name).as_str() {
        ".ass" | ".ssa" => {
            &mut Lines(Some(data)).filter_map(|line| substation_cue(&String::from_utf8_lossy(line)))
        }
        _ => &mut SubRip {
            lines: Lines(Some(data)),
        },
    };
    cues.take(MOST_CUES).for_each(&mut take);
}

/// The lines of a text, without the ends `\n` and `\r\n`.
#[derive(Clone)]
struct Lines<'a>(Option<&'a [u8]>);

impl<'a> Iterator for Lines<'a> {
    type Item = &'a [u8];

    fn next(&mut self) -> Option<&'a [u8]> {
        let text = self.0?;
        let Some(end) = text.iter().position(|byte| *byte == b'\n') else {
            self.0 = None;
            return Some(text);
        };
        self.0 = Some(&text[end + 1..]);
        let line = &text[..end];
        Some(line.strip_suffix(b"\r").unwrap_or(line))
    }
}

/// The cues of SubRip and WebVTT. In both, a line has the two times with an arrow between them, and
/// the lines up to an empty one are the text. WebVTT can have settings after the second time.
struct SubRip<'a> {
    lines: Lines<'a>,
}

impl Iterator for SubRip<'_> {
    type Item = Cue;

    fn next(&mut self) -> Option<Cue> {
        loop {
            let line = String::from_utf8_lossy(self.lines.next()?);
            let Some((left, right)) = line.split_once("-->") else {
                continue;
            };
            let times = (
                time(left),
                time(right.split_whitespace().next().unwrap_or_default()),
            );
            let text = self.text();
            if let (Some(start), Some(end)) = times {
                return Some(Cue::new(start, end, &text));
            }
        }
    }
}

impl SubRip<'_> {
    /// Reads the lines up to an empty one as one text.
    fn text(&mut self) -> String {
        let mut text = String::new();
        let mut ahead = self.lines.clone();
        while let Some(line) = ahead.next() {
            let line: Cow<str> = String::from_utf8_lossy(line);
            if line.trim().is_empty() {
                break;
            }
            if !text.is_empty() {
                text.push(' ');
            }
            text.push_str(&line);
            self.lines = ahead.clone();
        }
        text
    }
}

/// The cue of a `Dialogue` line of SubStation. Its second and third fields are the times, and the
/// tenth is the text, which can have commas.
fn substation_cue(line: &str) -> Option<Cue> {
    let fields: Vec<&str> = line
        .trim()
        .strip_prefix("Dialogue:")?
        .splitn(10, ',')
        .collect();
    let text = fields.get(9)?;
    Some(Cue::new(time(fields[1])?, time(fields[2])?, text))
}

/// A time in milliseconds, from hours, minutes, and seconds with a fraction: `00:01:38,500` in
/// SubRip, `01:38.500` in WebVTT, and `0:01:38.50` in SubStation.
fn time(text: &str) -> Option<i64> {
    let text = text.trim().replace(',', ".");
    let parts: Vec<&str> = text.split(':').collect();
    let (seconds, whole) = parts.split_last()?;
    if !matches!(whole.len(), 1 | 2) {
        return None;
    }
    // Rust also reads words such as `inf` as a number.
    if !seconds
        .bytes()
        .all(|byte| matches!(byte, b'0'..=b'9' | b'.' | b'e' | b'E' | b'+' | b'-'))
    {
        return None;
    }
    let mut total: f64 = seconds.parse().ok().filter(|seconds| *seconds >= 0.0)?;
    let mut scale = 60.0;
    for part in whole.iter().rev() {
        let part: i64 = part.parse().ok().filter(|part| *part >= 0)?;
        total += part as f64 * scale;
        scale *= 60.0;
    }
    let milliseconds = total * 1000.0 + 0.5;
    // Two times of this size still have a difference that fits in an i64.
    (milliseconds < (i64::MAX / 4) as f64).then_some(milliseconds as i64)
}

/// Whether somebody says the words. A note at the start or at the end is the sign of a song, which
/// plays over the credits and the intro too.
fn is_spoken(words: &str) -> bool {
    !words.is_empty()
        && !['♪', '♫', '#']
            .iter()
            .any(|note| words.starts_with(*note) || words.ends_with(*note))
}

/// A text without the tags of SubRip and WebVTT, and without the blocks and the line ends of
/// SubStation.
fn without_markup(text: &str) -> String {
    let mut words = String::with_capacity(text.len());
    let mut depth = 0;
    for letter in text.chars() {
        match letter {
            '<' | '{' => depth += 1,
            '>' | '}' if depth > 0 => depth -= 1,
            _ if depth == 0 => words.push(letter),
            _ => {}
        }
    }
    for end in ["\\N", "\\n", "\\h"] {
        if words.contains(end) {
            words = words.replace(end, " ");
        }
    }
    words.trim().to_owned()
}

#[cfg(test)]
mod tests {
    use std::collections::BTreeMap;

    use serde::Deserialize;

    use super::*;
    use crate::dialogue::evidence;
    use crate::recorded;
    use crate::subtitles::quiet::Dialogue;

    #[derive(Debug, Deserialize, PartialEq)]
    struct Read {
        start: i64,
        end: i64,
        words: String,
        spoken: bool,
    }

    #[derive(Debug, Deserialize, PartialEq)]
    struct Spread {
        lines: i64,
        tenths: i64,
    }

    #[derive(Deserialize)]
    struct Case {
        name: String,
        data: String,
        duration: i64,
        cues: Vec<Read>,
        dialogue: String,
        credits: Option<i64>,
        intro: Option<Span>,
        themes: BTreeMap<String, Spread>,
    }

    /// Go and Rust put another number of marks in the place of bytes that are no text.
    fn one_mark(words: &str) -> String {
        let mut last = ' ';
        let keep = |letter: &char| {
            std::mem::replace(&mut last, *letter) != '\u{fffd}' || *letter != '\u{fffd}'
        };
        words.chars().filter(keep).collect()
    }

    #[test]
    fn a_subtitle_file_reads_as_recorded() {
        recorded::each("subtitles/files.jsonl", |case: Case| {
            let data = recorded::bytes(&case.data);
            let shown = String::from_utf8_lossy(&data);
            let cues = read(&case.name, &data);

            let got: Vec<Read> = cues
                .iter()
                .map(|cue| Read {
                    start: cue.span.start,
                    end: cue.span.end,
                    words: one_mark(&cue.words),
                    spoken: cue.spoken,
                })
                .collect();
            let want: Vec<Read> = case
                .cues
                .into_iter()
                .map(|cue| Read {
                    words: one_mark(&cue.words),
                    ..cue
                })
                .collect();
            assert_eq!(got, want, "{shown}");

            let dialogue = Dialogue::of(
                cues.iter()
                    .filter(|cue| cue.spoken)
                    .map(|cue| cue.span)
                    .collect(),
            );
            assert_eq!(
                dialogue.as_ref().map(Dialogue::column).unwrap_or_default(),
                case.dialogue,
                "{shown}"
            );
            assert_eq!(
                dialogue
                    .as_ref()
                    .and_then(|held| held.credits_start(case.duration)),
                case.credits,
                "{shown}"
            );
            assert_eq!(
                dialogue.as_ref().and_then(|held| held.intro(case.duration)),
                case.intro,
                "{shown}"
            );

            let themes = evidence::count(&cues).themes.into_iter();
            let themes = themes
                .map(|(theme, spread)| {
                    (
                        theme,
                        Spread {
                            lines: spread.lines,
                            tenths: spread.tenths,
                        },
                    )
                })
                .collect();
            assert_eq!(case.themes, themes, "{shown}");
        });
    }
}
