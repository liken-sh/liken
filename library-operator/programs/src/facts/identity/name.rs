//! The names of titles, as the search compares them.

use crate::catalog::identity::without_accent;

/// The roman numerals of sequels. A title that ends in I has a word there more often than a number.
const NUMERALS: [(&str, &str); 12] = [
    ("ii", "2"),
    ("iii", "3"),
    ("iv", "4"),
    ("v", "5"),
    ("vi", "6"),
    ("vii", "7"),
    ("viii", "8"),
    ("ix", "9"),
    ("x", "10"),
    ("xi", "11"),
    ("xii", "12"),
    ("xiii", "13"),
];

/// A title and what is in parentheses at its end, such as `US` or `2011`. A title that is one group
/// in parentheses stays whole.
pub(super) fn parts(title: &str) -> (&str, &str) {
    let title = title.trim();
    match title.strip_suffix(')').and_then(|inside| inside.rfind('(')) {
        Some(open) if open > 0 => (
            title[..open].trim(),
            title[open + 1..title.len() - 1].trim(),
        ),
        _ => (title, ""),
    }
}

/// A title without what two writers of it can do in two ways: the case, accents, punctuation, a
/// leading article, and roman numerals.
pub(super) fn plain(title: &str) -> String {
    let (title, _) = parts(title);
    let mut letters = String::with_capacity(title.len());
    for letter in nfo::case::lower(title).chars() {
        match letter {
            'a'..='z' | '0'..='9' => letters.push(letter),
            _ => letters.push_str(without_accent(letter).unwrap_or(" ")),
        }
    }
    let mut words: Vec<&str> = letters.split_ascii_whitespace().collect();
    if words.len() > 1 && matches!(words[0], "the" | "a" | "an") {
        words.remove(0);
    }
    let numbers = words.into_iter().map(|word| {
        NUMERALS
            .iter()
            .find(|(numeral, _)| *numeral == word)
            .map_or(word, |(_, number)| number)
    });
    numbers.collect::<Vec<_>>().join(" ")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_title_is_compared_without_case_accents_articles_and_numerals() {
        for (title, want) in [
            ("The Long Survey", "long survey"),
            ("  Pale Current (2011) ", "pale current"),
            ("Œuvre à Zéro", "oeuvre a zero"),
            ("Harbor Lights III", "harbor lights 3"),
            ("The", "the"),
            ("An", "an"),
            ("Dr. Night's Return", "dr night s return"),
            ("夜", ""),
        ] {
            assert_eq!(plain(title), want, "{title}");
        }
    }

    #[test]
    fn what_is_in_parentheses_at_the_end_is_no_part_of_the_title() {
        for (title, want) in [
            ("Harbor Lights (US)", ("Harbor Lights", "US")),
            ("Harbor (Lights) (2011)", ("Harbor (Lights)", "2011")),
            ("(Harbor Lights)", ("(Harbor Lights)", "")),
            ("Harbor Lights", ("Harbor Lights", "")),
            ("Harbor Lights)", ("Harbor Lights)", "")),
        ] {
            assert_eq!(parts(title), want, "{title}");
        }
    }

    #[test]
    fn every_recorded_title_reads_the_same() {
        for recorded in crate::facts::recorded::names().titles {
            let text = &recorded.text;
            assert_eq!(
                parts(text),
                (recorded.title.as_str(), recorded.qualifier.as_str()),
                "{text:?}"
            );
            assert_eq!(plain(text), recorded.plain, "{text:?}");
        }
    }
}
