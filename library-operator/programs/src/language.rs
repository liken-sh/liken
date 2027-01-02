//! The language that a tag names, such as `en` for `eng`, `en-US`, and `en_US`. A container, a
//! file's name, and a person each spell one language in another way, and the catalog has one row
//! for each.

/// The language codes of two and of three letters. Each line has two letters, a dot where the two
/// are a code themselves, and the third letter of each longer code.
const LANGUAGES: &str = include_str!("../testdata/language/languages.txt");
/// The codes whose language has another, shorter or newer, one.
const OTHERS: &str = include_str!("../testdata/language/others.txt");
const SCRIPTS: &str = include_str!("../testdata/language/scripts.txt");
const REGIONS: &str = include_str!("../testdata/language/regions.txt");
const VARIANTS: &str = include_str!("../testdata/language/variants.txt");
/// Tags from before the rules of today, with their language.
const OLD_TAGS: &str = include_str!("../testdata/language/old-tags.txt");

/// The language of a tag (BCP 47) in its shortest code. It is empty for `und`, and for a text that
/// is no tag or that has a part that the registry doesn't know.
pub fn canonical(tag: &str) -> String {
    language_of(&tag.to_ascii_lowercase().replace('_', "-")).unwrap_or_default()
}

fn language_of(tag: &str) -> Option<String> {
    if let Some(language) = second_word(OLD_TAGS, tag) {
        return Some(language.to_owned());
    }
    let parts: Vec<&str> = tag.split('-').collect();
    let well_formed = |part: &&str| {
        (1..=8).contains(&part.len()) && part.bytes().all(|byte| byte.is_ascii_alphanumeric())
    };
    if !parts.iter().all(well_formed) {
        return None;
    }
    let mut parts = Parts(&parts);
    let language = parts.language()?;
    parts.are_extensions().then_some(language)
}

/// The parts of a tag that nothing has read yet.
struct Parts<'a>(&'a [&'a str]);

impl<'a> Parts<'a> {
    /// Takes the next part if it is a wanted one.
    fn next_if(&mut self, wanted: impl Fn(&str) -> bool) -> Option<&'a str> {
        let (first, rest) = self.0.split_first()?;
        wanted(first).then(|| {
            self.0 = rest;
            *first
        })
    }

    /// Reads the language, the script, the region, and the variants, and answers the language. None
    /// for a part that nobody registered.
    fn language(&mut self) -> Option<String> {
        let mut language = code(self.next_if(|part| matches!(part.len(), 2 | 3))?)?;
        // A language after the one of its group, such as `zh-yue`, is the language.
        while let Some(part) = self.next_if(|part| part.len() == 3 && starts_with_letter(part)) {
            language = Some(code(part)?)
                .filter(|own| !own.is_empty())
                .unwrap_or(language);
        }
        let known = |part: Option<&str>, list: &str| {
            part.is_none_or(|part| list.lines().any(|line| line == part))
        };
        let script = self.next_if(|part| part.len() == 4 && starts_with_letter(part));
        let region = self.next_if(|part| matches!(part.len(), 2 | 3));
        if !known(script, SCRIPTS) || !known(region, REGIONS) {
            return None;
        }
        while let Some(variant) = self.next_if(|part| part.len() >= 4) {
            known(Some(variant), VARIANTS).then_some(())?;
        }
        Some(language)
    }

    /// Whether the rest of the tag is only extensions: a letter or a digit, and at least one part
    /// after it.
    fn are_extensions(&mut self) -> bool {
        while let Some(kind) = self.next_if(|part| part.len() == 1) {
            let shortest = if kind == "x" { 1 } else { 2 };
            let wanted = |part: &str| part.len() >= shortest;
            if self.next_if(wanted).is_none() {
                return false;
            }
            while self.next_if(wanted).is_some() {}
        }
        self.0.is_empty()
    }
}

fn starts_with_letter(part: &str) -> bool {
    part.starts_with(|first: char| first.is_ascii_alphabetic())
}

/// The language of a code of two or three letters. It is empty for `und`, and None for a code that
/// nobody registered.
fn code(code: &str) -> Option<String> {
    if code == "und" {
        return Some(String::new());
    }
    let (start, third) = code.split_at_checked(2)?;
    let line = LANGUAGES
        .lines()
        .find_map(|line| line.strip_prefix(start))?;
    line.contains(if third.is_empty() { "." } else { third })
        .then(|| second_word(OTHERS, code).unwrap_or(code).to_owned())
}

/// The second word of the line that has this first one.
fn second_word(list: &'static str, first: &str) -> Option<&'static str> {
    list.lines()
        .filter_map(|line| line.split_once(' '))
        .find_map(|(held, second)| (held == first).then_some(second))
}

#[cfg(test)]
mod tests {
    use serde::Deserialize;

    use super::*;
    use crate::recorded;

    #[derive(Deserialize)]
    struct Case {
        tag: String,
        base: String,
    }

    #[test]
    fn a_tag_has_the_language_that_was_recorded() {
        recorded::each("language/tags.jsonl", |case: Case| {
            assert_eq!(canonical(&case.tag), case.base, "the tag {:?}", case.tag);
        });
    }
}
