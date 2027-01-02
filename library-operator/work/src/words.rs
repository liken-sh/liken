//! What a pass over a video says while it runs.

use std::cell::RefCell;

/// The most that an attempt keeps of it. The error is the last line, so the end is what stays.
const MOST: usize = 4096;

/// Takes the lines of a pass: its measurements, what ffmpeg wrote, and at last its error. A
/// person who runs the program sees them. In a worker the ledger keeps them as the reason of an
/// attempt that failed.
pub struct Words {
    printed: bool,
    lines: RefCell<String>,
}

impl Words {
    /// Writes each line to stderr.
    pub fn printed() -> Self {
        Words {
            printed: true,
            lines: RefCell::default(),
        }
    }

    /// Keeps each line.
    pub fn kept() -> Self {
        Words {
            printed: false,
            lines: RefCell::default(),
        }
    }

    pub fn say(&self, line: &str) {
        if self.printed {
            eprintln!("{line}");
            return;
        }
        let mut lines = self.lines.borrow_mut();
        lines.push_str(line);
        lines.push('\n');
    }

    /// Every line that was kept, or the end of them where they are long.
    pub fn reason(&self) -> String {
        end_of(&self.lines.borrow()).into()
    }
}

/// What an attempt keeps of a text: all of it, or the end of a long one.
pub fn end_of(text: &str) -> &str {
    let text = text.trim();
    let mut from = text.len().saturating_sub(MOST);
    while !text.is_char_boundary(from) {
        from += 1;
    }
    &text[from..]
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_reason_is_every_line_that_was_kept() {
        let words = Words::kept();
        words.say("Invalid data found when processing input");
        words.say("titles: ffmpeg decoded no frame");

        assert_eq!(
            words.reason(),
            "Invalid data found when processing input\ntitles: ffmpeg decoded no frame"
        );
    }

    #[test]
    fn a_long_reason_keeps_its_end_and_whole_characters() {
        let words = Words::kept();
        words.say(&"é".repeat(MOST));
        words.say("the last line");

        let reason = words.reason();

        assert!(reason.len() <= MOST, "{}", reason.len());
        assert!(reason.ends_with("é\nthe last line"));
    }

    #[test]
    fn printed_lines_are_not_kept() {
        let words = Words::printed();
        words.say("a line");

        assert_eq!(words.reason(), "");
    }
}
