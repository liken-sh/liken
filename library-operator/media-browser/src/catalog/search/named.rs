// How a name meets the whole of what a person typed. The rank of a hit is
// the rank of its weakest word, so a search for the full title of a film
// ranks the film level with every sequel of it. This module compares the
// whole title and the whole text: it finds the title a person named, and it
// tells a title spelled as they typed it from one that only folds to it.

use super::fold;
use super::rank;

/// How much of a title the text is, best first.
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub enum Named {
    /// The text is the title.
    Whole,
    /// The title starts with the text.
    Start,
    /// Anything else, which the rank of the words orders.
    Part,
}

// The words a title or a text can start with that a person adds or leaves
// out.
const ARTICLES: [&str; 3] = ["the", "an", "a"];

/// What a person typed, as the names of the hits are compared to it.
#[derive(Debug)]
pub struct Asked {
    folded: String,
    spelled: Vec<String>,
    marked: bool,
}

impl Asked {
    pub fn new(text: &str) -> Self {
        Self {
            folded: fold::asked(text).join(" "),
            spelled: fold::spelled(text),
            marked: fold::marked(text),
        }
    }

    /// How much of this title the text is.
    pub fn names(&self, title: &str) -> Named {
        let title = fold::asked(title).join(" ");
        let (bare, asked) = (bare(&title), bare(&self.folded));
        // "rock'n'roll" is one word of what a person typed, and three of a
        // title that puts a space on each side of the apostrophes.
        let whole = |one: &str, other: &str| match self.marked {
            true => one.replace(' ', "") == other.replace(' ', ""),
            false => one == other,
        };
        if whole(bare, asked) {
            Named::Whole
        } else if title.starts_with(&self.folded) || bare.starts_with(&self.folded) {
            Named::Start
        } else {
            Named::Part
        }
    }

    /// Whether the text starts with an article that this title does not
    /// start with.
    pub fn adds_article(&self, title: &str) -> bool {
        let article = leading(&self.folded);
        article.is_some() && article != leading(&fold::asked(title).join(" "))
    }

    /// Whether the name meets a word of the text only once the apostrophes
    /// are off both.
    pub fn folds(&self, name: &str) -> bool {
        if !self.marked && !fold::marked(name) {
            return false;
        }
        let (folded, spelled) = (fold::words(name), fold::spelled(name));
        let meets = |words: &[String], asked: &str| {
            words.iter().any(|word| rank::relate(word, asked).is_some())
        };
        self.spelled
            .iter()
            .zip(self.folded.split(' '))
            .any(|(typed, asked)| meets(&folded, asked) && !meets(&spelled, typed))
    }
}

// The words without the article they start with. A title that is only an
// article keeps it.
fn bare(words: &str) -> &str {
    match (leading(words), words.split_once(' ')) {
        (Some(_), Some((_, rest))) => rest,
        _ => words,
    }
}

/// The article these words start with, where other words follow it.
pub fn leading(words: &str) -> Option<&str> {
    let (first, _) = words.split_once(' ')?;
    ARTICLES.contains(&first).then_some(first)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_text_is_the_title_or_its_start_or_a_part_of_it() {
        let cases = [
            ("the undertow", "The Undertow", Named::Whole),
            ("undertow", "The Undertow", Named::Whole),
            ("the undertow", "Undertow", Named::Whole),
            ("an undertow", "The Undertow", Named::Whole),
            ("herons rest", "Heron's Rest", Named::Whole),
            ("rock'n'roll", "Rock 'n' Roll", Named::Whole),
            ("the", "The", Named::Whole),
            ("undertow", "The Undertow: Low Water", Named::Start),
            ("the undertow", "The Undertow: Low Water", Named::Start),
            ("the under", "The Undertow", Named::Start),
            ("the undertow", "Undertow: Low Water", Named::Part),
            ("undertow", "Into the Undertow", Named::Part),
        ];
        for (text, title, named) in cases {
            assert_eq!(Asked::new(text).names(title), named, "{text} | {title}");
        }
    }

    #[test]
    fn a_name_folds_only_where_an_apostrophe_is_all_that_differs() {
        let cases = [
            ("herons", "The Herons", false),
            ("herons", "Heron's Rest", true),
            ("heron", "Heron's Rest", false),
            ("heron's", "Heron\u{2019}s Rest", false),
            ("heron's", "The Herons", true),
            ("rest", "Heron's Rest", false),
            // The word is in neither, so it is a match on something else.
            ("harbour", "Heron's Rest", false),
        ];
        for (text, name, folds) in cases {
            assert_eq!(Asked::new(text).folds(name), folds, "{text} | {name}");
        }
    }
}
