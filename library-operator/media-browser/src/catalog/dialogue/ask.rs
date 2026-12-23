// When a search reads the dialogue, and the reads it runs. The rules were
// measured over real subtitle files: three words are enough to name a
// line, and one or two are enough only where nothing else has the name.

use super::spoken;

/// One text a person typed, with what the titles answered it.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Ask {
    pub text: String,
    /// The library and the id of every title, set, and person whose name
    /// met the text. A film or a series that is already on the wall by its
    /// name takes no dialogue card beside it.
    pub named: Vec<(String, String)>,
}

/// The words of an ask, folded as the index holds them.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Words {
    pub words: Vec<String>,
    /// Whether the last word is still being typed, so it is the start of a
    /// word and not a whole one.
    pub open: bool,
}

// How many words name a line on their own, and how many letters the last
// word of a shorter text needs.
const ENOUGH: usize = 3;
const LETTERS: usize = 4;

// A phrase this long that this few videos say can also be the words of a
// better known line in another order, so the read of the same words close
// together runs beside it.
const LONG: usize = 5;
const RARE: usize = 12;

// How many words a text needs before two neighbours of it may be wrong.
const TWO_WRONG: usize = 6;

impl Ask {
    /// The words to look for, or nothing where this text reads no
    /// dialogue: every text of three words or more does, and a shorter one
    /// only where no name met it and its last word is long enough to mean
    /// something.
    pub fn words(&self) -> Option<Words> {
        let words = spoken::words(&self.text);
        let last = words.last()?.chars().count();
        let reads = match words.len() >= ENOUGH {
            true => true,
            // Two letters of a script with no spaces can be a whole word.
            false if spoken::runs(words.last()?) => self.named.is_empty() && words.len() > 1,
            false => self.named.is_empty() && last >= LETTERS,
        };
        reads.then(|| Words {
            open: self.text.ends_with(char::is_alphanumeric),
            words,
        })
    }
}

impl Words {
    /// Whether the last word has too few letters to read at once. "the t"
    /// is on its way to a word, and what it finds is gone at the next key,
    /// so the answer before it stands until the typing pauses.
    pub fn starting(&self) -> bool {
        let begun = |word: &String| word.chars().count() < 3 && !spoken::runs(word);
        self.open && self.words.last().is_some_and(begun)
    }

    /// The words as they were typed, side by side.
    pub fn phrase(&self) -> String {
        format!("\"{}\"{}", self.words.join(" "), prefix(self.open))
    }

    /// Whether a wider read runs, for a phrase this many videos hold. Beside
    /// a phrase that some video says, a wider read has to hold every word, so
    /// it does not run while the last one has only begun.
    pub fn wider(&self, found: usize) -> bool {
        found == 0 || (self.words.len() >= LONG && found <= RARE && !self.starting())
    }

    /// The same words in any order, close together.
    pub fn near(&self) -> String {
        let words = self.whole();
        let gap = words.words.len() + 2;
        words.leaving(0..0, gap)
    }

    /// The reads that forgive a wrong word, in the order to run them until
    /// one answers: each word left out in turn, then each two neighbours.
    pub fn forgiving(&self) -> Vec<String> {
        let words = self.whole();
        let count = words.words.len();
        let without = |wrong: usize, gap: usize| {
            (0..=count - wrong)
                .map(|first| words.leaving(first..first + wrong, gap))
                .collect::<Vec<_>>()
                .join(" OR ")
        };
        let mut reads = Vec::new();
        if count > ENOUGH {
            reads.push(without(1, count + 1));
        }
        if count >= TWO_WRONG {
            reads.push(without(2, count));
        }
        reads
    }

    // The words without a last one that has only begun. A wider read of
    // "the bo" would meet every word that starts so.
    fn whole(&self) -> Self {
        let mut words = self.clone();
        if self.starting() && self.words.len() > ENOUGH {
            words.words.pop();
            words.open = false;
        }
        words
    }

    fn leaving(&self, wrong: std::ops::Range<usize>, gap: usize) -> String {
        let last = self.words.len() - 1;
        let kept: Vec<String> = self
            .words
            .iter()
            .enumerate()
            .filter(|(place, _)| !wrong.contains(place))
            .map(|(place, word)| format!("\"{word}\"{}", prefix(self.open && place == last)))
            .collect();
        format!("NEAR({}, {gap})", kept.join(" "))
    }
}

fn prefix(open: bool) -> &'static str {
    if open { " *" } else { "" }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn ask(text: &str, named: bool) -> Ask {
        Ask {
            text: text.into(),
            named: match named {
                true => vec![("features".into(), "movie:1".into())],
                false => Vec::new(),
            },
        }
    }

    fn words(text: &str) -> Words {
        ask(text, false).words().unwrap()
    }

    #[test]
    fn a_text_reads_the_dialogue_only_where_it_can_name_a_line() {
        let cases = [
            ("bring the lantern", true, true),
            ("bring the lantern", false, true),
            ("bring the", true, false),
            ("the lantern", true, false),
            ("the lantern", false, true),
            ("the lan", false, false),
            ("lantern", false, true),
            ("", false, false),
            ("?!", false, false),
            // Two letters of a script with no spaces are a word or two.
            ("\u{706f}\u{5854}", false, true),
            ("\u{706f}\u{5854}", true, false),
            ("\u{706f}", false, false),
            ("\u{706f}\u{5854}\u{306e}", true, true),
        ];
        for (text, named, reads) in cases {
            assert_eq!(ask(text, named).words().is_some(), reads, "{text} {named}");
        }
    }

    #[test]
    fn a_last_word_of_one_or_two_letters_waits_for_the_next() {
        let cases = [
            ("bring the la", true),
            ("bring the lan", false),
            ("bring it to ", false),
            ("\u{706f}\u{3092}\u{8239}", false),
        ];
        for (text, waits) in cases {
            assert_eq!(words(text).starting(), waits, "{text}");
        }
    }

    #[test]
    fn the_phrase_takes_the_last_word_as_a_prefix_until_a_space_ends_it() {
        assert_eq!(words("Bring the lan").phrase(), "\"bring the lan\" *");
        assert_eq!(words("Bring the lan ").phrase(), "\"bring the lan\"");
    }

    #[test]
    fn the_wider_reads_run_for_no_answer_and_for_a_long_rare_phrase() {
        let cases = [
            ("bring the lantern", 0, true),
            ("bring the lantern", 3, false),
            ("bring the lantern down here", 3, true),
            ("bring the lantern down here", 13, false),
            ("bring the lantern down he", 3, false),
            ("bring the lantern down he", 0, true),
        ];
        for (text, found, wider) in cases {
            assert_eq!(words(text).wider(found), wider, "{text} {found}");
        }
    }

    #[test]
    fn the_wider_reads_leave_out_one_word_and_then_two_neighbours() {
        assert_eq!(
            words("one two three ").near(),
            "NEAR(\"one\" \"two\" \"three\", 5)"
        );
        assert!(words("one two three ").forgiving().is_empty());
        assert_eq!(
            words("one two three four").forgiving(),
            [
                "NEAR(\"two\" \"three\" \"four\" *, 5) OR NEAR(\"one\" \"three\" \"four\" *, 5) \
              OR NEAR(\"one\" \"two\" \"four\" *, 5) OR NEAR(\"one\" \"two\" \"three\", 5)"
            ]
        );
        assert_eq!(words("one two three four five six ").forgiving().len(), 2);
    }

    #[test]
    fn a_wider_read_leaves_out_a_word_that_has_only_begun() {
        assert_eq!(
            words("one two three fo").near(),
            "NEAR(\"one\" \"two\" \"three\", 5)"
        );
    }
}
