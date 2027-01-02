//! The seasons of the year that a title can belong to, and the words that point at each one. A
//! season has one list for titles, plots, taglines, and dialogue, and another one for keywords,
//! because a keyword names a subject, and a plot mentions one. The other themes are the subgenres of
//! the household's `Catalog`.

use std::sync::LazyLock;

use regex_lite::Regex;

use crate::letters::is_letter;

/// The version of the phrases below. A count of subtitle lines has the version that it was made
/// with. A change of a phrase raises this number, and then the programs count again.
pub const VERSION: i64 = 1;

/// A theme that belongs to a time of the year.
pub struct Season {
    pub theme: &'static str,
    pub name: &'static str,
    /// The first and the last release date that support another sign, as MM-DD.
    pub from: &'static str,
    pub to: &'static str,
    phrases: Regex,
    /// Whether a phrase only names a date, from the text on each side of it.
    is_a_date: fn(phrase: &str, before: &str, after: &str) -> bool,
    keywords: Regex,
    objects: Option<Regex>,
}

pub static SEASONS: LazyLock<[Season; 7]> = LazyLock::new(|| {
    [
        Season::new(
            ("christmas", "Christmas", "11-20", "12-31"),
            r"christmas(?:time)?|x-?mas|santa claus|santa's|kris kringle|noël|weihnacht(?:en|s\p{L}*)|navidad|natale|kerst(?:mis|feest)?|рождеств\p{L}+|クリスマス",
            r"christmas(?:time|tide)?(?: .*)?|(?:father|first|white) christmas|santa claus|xmas(?: .*)?",
            r"christmas (?:trees?|lights|part(?:y|ies)|presents?|gifts?|cards?|dinner|decorations|music|songs|cookies|carols?|crackers|pudding|food|parade|concert|bonus)|xmas card",
        ),
        Season::new(
            ("halloween", "Halloween", "10-10", "11-05"),
            r"hallowe'?en|trick[- ]or[- ]treat(?:ing|ers?)?|jack-?o'?-?lanterns?|great pumpkin",
            r"halloween(?: (?:film|horror|night|party|special))?|trick or treat(?:ing)?",
            r"halloween costumes?|jack[- ]o[- ]lanterns?",
        ),
        Season::new(
            ("thanksgiving", "Thanksgiving", "11-08", "11-30"),
            r"thanksgivings?",
            r"thanksgiving(?: (?:day|dinner|special))?",
            "",
        ),
        Season::new(
            ("newyear", "New Year", "12-26", "01-07"),
            r"new year'?s(?: eve| day)?|auld lang syne",
            r"(?:happy )?new year|new year'?s (?:eve|day|party)",
            "",
        ),
        Season::new(
            ("valentine", "Valentine's Day", "02-01", "02-16"),
            r"valentine'?s day",
            r"(?:happy )?valentine'?s day|valentines",
            "",
        ),
        Season::new(
            ("easter", "Easter", "03-15", "04-25"),
            r"easter (?:sunday|bunny|eggs?|egg hunt)|easter",
            r"easter(?: (?:sunday|bunny|rabbit))?",
            r"easter eggs?(?: hunt)?",
        ),
        Season {
            is_a_date: is_a_summer_of_the_past,
            ..Season::new(
                ("summer", "Summer blockbusters", "05-15", "08-31"),
                r"summer (?:vacation|camp|holidays?|break|trip|job|house)|spring break|beach(?:es)? (?:house|town|party|resort)|fourth of july|4th of july|summer(?:time)?",
                r"summer(?:time)?|summer (?:adventure|break|camp|cottage|days?|heat|holidays?|house|job|nights?|parties|resort|romance|setting|vacation)|beach|beach (?:bar|bum|house|life|party|resort|romance|setting|town|vacation|volleyball|wedding)|surfing|vacation|spring break|(?:fourth|4th) of july|independence day",
                "",
            )
        },
    ]
});

impl Season {
    fn new(
        (theme, name, from, to): (&'static str, &'static str, &'static str, &'static str),
        phrases: &str,
        keywords: &str,
        objects: &str,
    ) -> Self {
        let whole = |words: &str| expression(&format!("^(?:{words})$"));
        Self {
            theme,
            name,
            from,
            to,
            // A phrase stands between two ends of words. An apostrophe or a hyphen before it makes
            // it a part of the word before, so `O'Easter` has no phrase.
            phrases: expression(&format!(
                r"(?:^|[^\p{{L}}\p{{N}}_'’-])({phrases})(?:$|[^\p{{L}}\p{{N}}_])"
            )),
            is_a_date: |_, _, _| false,
            keywords: whole(keywords),
            objects: (!objects.is_empty()).then(|| whole(objects)),
        }
    }

    /// The first phrase of the season in a text, as the text spells it.
    pub fn phrase<'a>(&self, text: &Text<'a>) -> Option<&'a str> {
        let simple = text.simple.as_str();
        let mut from = 0;
        while from < simple.len() {
            let found = self.phrases.captures(&simple[from..])?.get(1)?;
            let (start, end) = (from + found.start(), from + found.end());
            if !(self.is_a_date)(&simple[start..end], &simple[..start], &simple[end..]) {
                return Some(text.original(start, end));
            }
            from = end;
        }
        None
    }

    /// Whether a keyword names the season.
    pub fn is_keyword(&self, text: &Text) -> bool {
        self.keywords.is_match(&text.simple)
    }

    /// Whether a keyword names an object of the season, such as a Christmas tree. Many films have
    /// one and nothing more to do with the day.
    pub fn is_object(&self, text: &Text) -> bool {
        self.objects
            .as_ref()
            .is_some_and(|objects| objects.is_match(&text.simple))
    }
}

/// The letters of the phrases that are not ASCII.
const OTHER_LETTERS: &str = "ëрождествクリスマ";
/// What stands for every other letter, for every other number, and for every other sign.
const A_LETTER: char = 'ä';
const A_NUMBER: char = '¹';
const A_SIGN: char = '~';

/// regex-lite has no classes of Unicode. So a text that it reads has lower case, and only the
/// letters that the phrases have, and the classes become a list of those letters.
fn expression(pattern: &str) -> Regex {
    let letters = format!("a-z{A_LETTER}{OTHER_LETTERS}");
    let numbers = format!("0-9{A_NUMBER}");
    let pattern = pattern
        .replace(r"[^\p{L}\p{N}", &format!("[^{letters}{numbers}"))
        .replace(r"\p{L}", &format!("[{letters}]"));
    Regex::new(&pattern).expect("a pattern of the vocabulary")
}

/// A text that the phrases and the keywords of every season can be looked for in.
pub struct Text<'a> {
    text: &'a str,
    /// The text with one letter for each of its letters, as [`expression`] needs it.
    simple: String,
}

impl<'a> Text<'a> {
    pub fn new(text: &'a str) -> Self {
        Self {
            text,
            simple: text.chars().map(simple).collect(),
        }
    }

    /// The part of the text that is from one place to another in the simple one.
    fn original(&self, start: usize, end: usize) -> &'a str {
        let skipped = self.simple[..start].chars().count();
        let taken = self.simple[start..end].chars().count();
        let at = |rest: &str, letters: usize| {
            rest.char_indices()
                .nth(letters)
                .map_or(rest.len(), |(at, _)| at)
        };
        let rest = &self.text[at(self.text, skipped)..];
        &rest[..at(rest, taken)]
    }
}

fn simple(letter: char) -> char {
    if letter.is_ascii() {
        return letter.to_ascii_lowercase();
    }
    let mut lower = letter.to_lowercase();
    match (lower.next(), lower.next()) {
        // The long s, which has no other upper case than that of s.
        _ if letter == 'ſ' => 's',
        (Some(lower), None)
            if lower.is_ascii() || lower == '’' || OTHER_LETTERS.contains(lower) =>
        {
            lower
        }
        _ if is_letter(letter) => A_LETTER,
        _ if letter.is_numeric() => A_NUMBER,
        _ => A_SIGN,
    }
}

/// `The summer of 1968` is a date, and `last summer` is an event of the past. Neither says that the
/// story happens in the summer.
fn is_a_summer_of_the_past(phrase: &str, before: &str, after: &str) -> bool {
    matches!(phrase, "summer" | "summertime")
        && (starts_with_year(after) || ends_with(before, "last") || ends_with(before, "of"))
}

fn starts_with_year(text: &str) -> bool {
    let Some(text) = text.strip_prefix(" of ") else {
        return false;
    };
    ["19", "20", "'", "’"]
        .iter()
        .filter_map(|start| text.strip_prefix(start))
        .any(|year| {
            let year = year.as_bytes();
            year.len() >= 2 && year[..2].iter().all(u8::is_ascii_digit)
        })
}

/// Whether a text ends with a word and a space.
fn ends_with(text: &str, word: &str) -> bool {
    let before = text
        .strip_suffix(' ')
        .and_then(|text| text.strip_suffix(word));
    before.is_some_and(|before| !before.ends_with(is_letter))
}

#[cfg(test)]
mod tests {
    use serde::Deserialize;

    use super::*;
    use crate::recorded;

    #[derive(Deserialize)]
    struct Case {
        text: String,
        phrases: Vec<String>,
        keywords: Vec<String>,
        objects: Vec<String>,
    }

    #[test]
    fn a_text_has_the_seasons_that_were_recorded() {
        recorded::each("themes/phrases.jsonl", |case: Case| {
            let text = Text::new(&case.text);
            let with = |wanted: fn(&Season, &Text) -> bool| -> Vec<&str> {
                SEASONS
                    .iter()
                    .filter(|season| wanted(season, &text))
                    .map(|season| season.theme)
                    .collect()
            };
            let phrase =
                |season: &Season| Some(format!("{} {}", season.theme, season.phrase(&text)?));

            assert_eq!(
                SEASONS.iter().filter_map(phrase).collect::<Vec<_>>(),
                case.phrases,
                "{:?}",
                case.text
            );
            assert_eq!(with(Season::is_keyword), case.keywords, "{:?}", case.text);
            assert_eq!(with(Season::is_object), case.objects, "{:?}", case.text);
        });
    }
}
