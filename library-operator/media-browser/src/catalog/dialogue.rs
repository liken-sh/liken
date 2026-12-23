// The dialogue domain: finding a title by a line that is said in it. The
// catalog's `dialogue` table names a text file for each video that has
// one, and this module holds what a search does with those files: how a
// subtitle file reads, which of its words are spoken, the index over
// them, when a search reads it, and where in a video the words are.
//
// Nothing here knows the catalog's replica or a screen. The local source
// keeps the index current and joins its answers to the titles.

use super::Slot;

// The ask module: the text a person typed as the reads of the index, and
// the rules for when a search reads it at all.
pub mod ask;
// The index module: the file on this machine that holds the words.
pub mod index;
// The place module: where in one video the words are, and the quote.
pub mod place;
// The spoken module: the words of a line a person could repeat.
pub mod spoken;
// The srt module: a SubRip file as its lines and their times.
pub mod srt;

/// What a dialogue hit adds to the slot of its film or its episode.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Said {
    /// The line, and which of its words the search met.
    pub quote: Quote,
    /// The second of the work the line is said at.
    pub at: i64,
    /// The frame of that moment, where the video has preview images.
    pub frame: Option<Moment>,
}

/// One frame of a video, out of the preview images beside it.
#[derive(Debug, Clone, Default, PartialEq, Eq, Hash)]
pub struct Moment {
    /// The directory of the preview images, relative to the library's
    /// root: `files.trickplay`.
    pub trickplay: String,
    /// The second of the video file the frame is of.
    pub second: u32,
}

/// A quoted line: its words as they are written, and the run of them the
/// search met.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Quote {
    pub words: Vec<String>,
    /// The first and the last word of the run.
    pub met: (usize, usize),
}

impl Quote {
    /// The quote cut to what `fits`, in quotation marks. The words the
    /// search met always lead the choice: the run grows forward to the end
    /// of the line and then back to its start, for as long as it fits, and
    /// an ellipsis marks each end that was cut. A run that does not fit
    /// whole keeps its start, and the caller cuts the rest.
    pub fn cut(&self, fits: impl Fn(&str) -> bool) -> String {
        if self.words.is_empty() {
            return String::new();
        }
        let last = self.words.len() - 1;
        let (mut first, mut end) = (self.met.0.min(last), self.met.1.min(last));
        let mut cut = self.run(first, end);
        for (from, to) in (end + 1..=last)
            .map(|to| (first, to))
            .chain((0..first).rev().map(|from| (from, last)))
            .collect::<Vec<_>>()
        {
            // A run that could not reach the end of the line grows back
            // from where it stopped.
            let to = if to == last && from < first { end } else { to };
            let wider = self.run(from, to);
            if !fits(&wider) {
                if from < first {
                    break;
                }
                continue;
            }
            (first, end) = (from, to);
            cut = wider;
        }
        cut
    }

    fn run(&self, first: usize, last: usize) -> String {
        let front = if first > 0 { "\u{2026}" } else { "" };
        let back = if last + 1 < self.words.len() {
            "\u{2026}"
        } else {
            ""
        };
        let words = self.words[first..=last].join(" ");
        format!("\u{201c}{front}{}{back}\u{201d}", plain(&words, first == 0))
    }
}

// A run of a line without the marks of the file it is from. A dash before
// the first word says only that another person speaks. A line that is a
// quotation already does not need a second pair of marks around it, and one
// with a quotation inside it takes single marks there.
fn plain(words: &str, starts: bool) -> String {
    let words = match starts {
        true => words.trim_start_matches(['-', '\u{2013}', ' ']),
        false => words,
    };
    let inside = words
        .strip_prefix('"')
        .and_then(|words| words.strip_suffix('"'))
        .filter(|words| !words.contains('"'));
    inside.unwrap_or(words).replace('"', "'")
}

/// What the dialogue answered one text with.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Heard {
    /// The text the answer is for. A screen whose field holds another
    /// text drops the answer.
    pub text: String,
    /// The films and the episodes that say it, best first, each with its
    /// `said`.
    pub lines: Vec<Slot>,
    /// How sure the answer is, which decides where it stands on the wall.
    pub how: How,
    /// Whether a wider read of the same text is still to come.
    pub more: bool,
}

/// How the lines of an answer met the text.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub enum How {
    /// The words as they were typed, in a line few videos hold.
    #[default]
    Exact,
    /// The words as they were typed, in a line so common that it names no
    /// title.
    Common,
    /// The words in another order, or with a word or two wrong.
    Loose,
}

#[cfg(test)]
mod tests {
    use super::*;

    fn quote(line: &str, met: (usize, usize)) -> Quote {
        Quote {
            words: line.split(' ').map(str::to_string).collect(),
            met,
        }
    }

    #[test]
    fn a_quote_is_cut_around_the_words_the_search_met() {
        let line = "Well now, bring the lantern down to the boat, my friend.";
        let cases = [
            ((3, 5), 99, format!("\u{201c}{line}\u{201d}")),
            (
                (3, 5),
                44,
                "\u{201c}\u{2026}the lantern down to the boat, my friend.\u{201d}".into(),
            ),
            (
                (3, 5),
                30,
                "\u{201c}\u{2026}the lantern down to the\u{2026}\u{201d}".into(),
            ),
            (
                (3, 5),
                4,
                "\u{201c}\u{2026}the lantern down\u{2026}\u{201d}".into(),
            ),
            (
                (9, 10),
                26,
                "\u{201c}\u{2026}to the boat, my friend.\u{201d}".into(),
            ),
        ];
        for (met, room, cut) in cases {
            let quote = quote(line, met);
            assert_eq!(quote.cut(|text| text.chars().count() <= room), cut);
        }
    }

    #[test]
    fn a_quote_leaves_out_the_marks_of_its_file() {
        let cases = [
            ("- Is it ready?", "\u{201c}Is it ready?\u{201d}"),
            ("-Is it ready?", "\u{201c}Is it ready?\u{201d}"),
            ("\"Is it ready?\"", "\u{201c}Is it ready?\u{201d}"),
            (
                "She said \"ready\" twice.",
                "\u{201c}She said 'ready' twice.\u{201d}",
            ),
            ("\"Ready\" or \"done\"", "\u{201c}'Ready' or 'done'\u{201d}"),
        ];
        for (line, shown) in cases {
            assert_eq!(quote(line, (0, 0)).cut(|_| true), shown, "{line}");
        }
    }

    #[test]
    fn a_quote_of_no_words_is_empty() {
        assert_eq!(Quote::default().cut(|_| true), "");
    }
}
