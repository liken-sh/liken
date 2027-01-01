//! What a `Sequencer` plays, in words.
use super::super::pen;

/// The least distance between the lines of a pattern and its form, for a text of this size.
const LINE: f32 = 1.2;

/// The size of these words in a low row.
const LEAST: f32 = 22.;

/// What a `Sequencer` plays, and why nobody hears it.
#[derive(Debug, Clone, PartialEq)]
pub struct Plays {
    pub pattern: String,
    /// What it does with the pattern in larger circles. It's empty for a program without forms.
    pub form: String,
    pub why: Option<String>,
    /// Somebody has to do something about it.
    pub fault: bool,
    /// How many rows the words are for. Neighbors that play the same pattern have it
    /// once, and it is 0 in all but the first of them.
    pub rows: usize,
    /// How high these rows are together. All of them have it.
    pub height: f32,
}

/// The pattern and the form as they stand in the row.
#[derive(Debug, Clone, PartialEq)]
pub struct Named {
    pub size: f32,
    pub lines: Vec<String>,
}

impl Named {
    /// The words in the largest of the two sizes that has room for them.
    fn of(lines: &[&str], usual: f32, most: f32) -> Self {
        let fits = |size: f32| lines.iter().all(|line| pen::width(line, size) <= most);
        let size = if fits(usual) { usual } else { LEAST };
        let lines = lines.iter().map(|line| pen::cut(line, size, most));
        Self {
            size,
            lines: lines.collect(),
        }
    }

    pub fn width(&self) -> f32 {
        let widths = self.lines.iter().map(|line| pen::width(line, self.size));
        widths.fold(0., f32::max)
    }
}

impl Plays {
    /// Whether the other one plays the same, so that the words can be for both.
    pub fn is_like(&self, other: &Self) -> bool {
        let words = self.why.is_none() && other.why.is_none() && !self.is_unnamed();
        words && self.pattern == other.pattern && self.form == other.form
    }

    /// Whether nobody knows what it plays.
    pub fn is_unnamed(&self) -> bool {
        self.pattern.is_empty() && self.form.is_empty()
    }

    /// The pattern and the form as far as they have room, with a text of the usual size. They have
    /// a line each when the rows that share them are high enough together.
    pub fn named(&self, usual: f32, most: f32) -> Named {
        let usual = usual.max(LEAST);
        let words = [&*self.pattern, &*self.form];
        let words: Vec<_> = words
            .into_iter()
            .filter(|words| !words.is_empty())
            .collect();
        let named = Named::of(&words, usual, most);
        let &[pattern, form] = &words[..] else {
            return named;
        };
        if self.height >= 2. * LINE * named.size {
            return named;
        }
        let both = format!("{pattern} · {form}");
        let size = Named::of(&[&both], usual, most).size;
        // Each of them keeps its beginning.
        let form = pen::cut(form, size, most / 2.);
        let rest = format!(" · {form}");
        let pattern = pen::cut(pattern, size, most - pen::width(&rest, size));
        Named {
            size,
            lines: vec![pattern + &rest],
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn plays(pattern: &str, form: &str, height: f32) -> Plays {
        Plays {
            pattern: pattern.into(),
            form: form.into(),
            why: None,
            fault: false,
            rows: 1,
            height,
        }
    }

    #[test]
    fn a_form_has_its_own_line_only_in_a_high_row() {
        liken_iced::font::load();
        let (pattern, form) = ("rock · straight eighths", "signpost");
        for (height, lines) in [
            (80., vec![pattern, form]),
            (32., vec!["rock · straight eighths · signpost"]),
        ] {
            let named = plays(pattern, form, height).named(30., 585.);
            assert_eq!(named.lines, lines, "{height}");
        }
        for (pattern, form, line) in [(pattern, "", pattern), ("", form, form)] {
            let named = plays(pattern, form, 80.).named(30., 585.);
            assert_eq!(named.lines, [line]);
        }
    }

    /// A person names the patterns and the forms of their own files.
    #[test]
    fn long_names_leave_room_for_the_notes() {
        liken_iced::font::load();
        let pattern = "a style with a long name · a pattern whose name is even longer than that";
        let form = "a form that somebody described instead of naming it at all";
        for height in [32., 80.] {
            let named = plays(pattern, form, height).named(30., 585.);
            assert!(named.width() <= 585., "{named:?}");
            let all = named.lines.join(" ");
            assert!(all.contains("a style") && all.contains("a form"), "{all}");
        }
    }
}
