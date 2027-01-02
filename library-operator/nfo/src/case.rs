//! Letters in lower case, one character at a time.
//!
//! The ids and the names in the catalog came from this rule. The methods of
//! `str` have another one: they make two characters of `İ`, and they write the
//! last sigma of a word in its own way.

/// The text with each character in lower case.
pub fn lower(text: &str) -> String {
    text.chars().map(lowered).collect()
}

/// Whether two texts differ only in the case of their letters.
pub fn equal(one: &str, other: &str) -> bool {
    one.chars().map(folded).eq(other.chars().map(folded))
}

fn lowered(character: char) -> char {
    match character {
        'İ' => 'i',
        _ => single(character.to_lowercase()).unwrap_or(character),
    }
}

// Through the upper case, because some letters have two lower cases: `ſ` is an
// `s`, and `ς` is a `σ`. The Turkish `İ` and `ı` are letters of their own.
fn folded(character: char) -> char {
    match character {
        'İ' | 'ı' => character,
        // Three letters that Unicode has twice. Their upper case is two or three
        // characters, so it doesn't show that.
        '\u{1FD3}' => '\u{390}',
        '\u{1FE3}' => '\u{3B0}',
        '\u{FB05}' => '\u{FB06}',
        _ => lowered(single(character.to_uppercase()).unwrap_or(character)),
    }
}

fn single(mut characters: impl Iterator<Item = char>) -> Option<char> {
    let first = characters.next()?;
    characters.next().is_none().then_some(first)
}

#[cfg(test)]
mod tests {
    use super::{equal, lower};

    #[test]
    fn a_letter_stays_one_letter() {
        assert_eq!(lower("İSTANBUL Öl ΟΔΟΣ"), "istanbul öl οδοσ");
    }

    #[test]
    fn texts_are_equal_in_any_case() {
        assert!(equal("Sci-Fi", "SCI-fi"));
        assert!(equal("ΟΔΟΣ", "οδος"));
        assert!(equal("ſ\u{212A}", "sk"));
        assert!(equal("\u{1FD3}\u{1FE3}ﬅ", "\u{390}\u{3B0}ﬆ"));
        assert!(!equal("İ", "i"));
        assert!(!equal("ı", "I"));
        assert!(!equal("Drama", "Dramas"));
    }
}
