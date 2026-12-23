// The fold every searchable string and every query text goes through:
// lowercase, diacritics removed, apostrophes dropped, and split on every
// other character that is not a letter or a digit. Both sides go through
// this one function, because a query folded one way against strings folded
// another way misses exactly the matches a person expects.

use unicode_normalization::UnicodeNormalization;
use unicode_normalization::char::is_combining_mark;

/// The words a string folds to, as the index holds them. Text with no
/// letters or digits folds to no words.
pub fn words(text: &str) -> Vec<String> {
    let mut found = Vec::new();
    fold(text, &mut found);
    found
}

/// The words of what a person typed. "O'Hara" is the one word "ohara"
/// here, and the index holds the part after the apostrophe beside it, so
/// both "ohara" and "hara" find it.
pub fn asked(text: &str) -> Vec<String> {
    let mut found = Vec::new();
    joined(text, &mut found);
    found
}

/// The fold of an indexed string, appended to a buffer the caller owns. A
/// build folds hundreds of thousands of strings, and reusing one buffer
/// saves an allocation per string.
///
/// Where a whole word follows an apostrophe, as in "O'Hara", that word is
/// folded beside the joined one, so "hara" still finds the start of a
/// word.
pub fn fold(text: &str, found: &mut Vec<String>) {
    each(text, |word, tail| {
        let after = (tail > 0 && word.len() > tail + ENDING).then(|| word[tail..].to_string());
        found.push(word);
        found.extend(after);
    });
}

/// The fold of running text, appended the same way: every word once, in
/// the order it is said, so a phrase of the text is a phrase of the words.
pub fn joined(text: &str, found: &mut Vec<String>) {
    each(text, |word, _| found.push(word));
}

/// The words on each side of the apostrophes of a word that [`spelled`]
/// answered, where the last of them is a whole word: "rock'n'roll" is also
/// "rock", "n", and "roll", which is how "Rock 'n' Roll" is indexed. The end
/// of "don't" is no word, so it is never "don" and "t".
pub fn parts(spelled: &str) -> Vec<String> {
    let parts: Vec<String> = spelled
        .split('\'')
        .filter(|part| !part.is_empty())
        .map(str::to_string)
        .collect();
    match parts.last() {
        Some(last) if parts.len() > 1 && last.len() > ENDING => parts,
        _ => Vec::new(),
    }
}

/// The words of a text with their apostrophes on, each one the word of
/// [`asked`] in the same place. They tell "marvels" from "marvel's", which
/// every other fold makes one word.
pub fn spelled(text: &str) -> Vec<String> {
    let plain: String = text
        .nfd()
        .filter(|letter| !is_combining_mark(*letter))
        .map(|letter| if apostrophe(letter) { '\'' } else { letter })
        .flat_map(char::to_lowercase)
        .collect();
    plain
        .split(|letter: char| !letter.is_alphanumeric() && letter != '\'')
        .map(|word| word.trim_matches('\''))
        .filter(|word| !word.is_empty())
        .map(str::to_string)
        .collect()
}

/// Whether the text holds an apostrophe.
pub fn marked(text: &str) -> bool {
    text.contains(apostrophe)
}

// The longest ending an apostrophe takes that is no word of its own, as
// in "they're" and "they'll".
const ENDING: usize = 2;

// Every folded word of the text, with where the part after its last
// apostrophe starts, which is zero in a word that holds none. An
// apostrophe joins what stands on its two sides, because the keyboard
// grid of this browser types none: "Heron's" is found by "herons".
fn each(text: &str, mut take: impl FnMut(String, usize)) {
    let (mut word, mut tail) = (String::new(), 0);
    // NFD splits "é" into "e" plus a combining accent, so dropping the
    // combining marks leaves the base letter. "ß" has no decomposition
    // and stays as it is.
    for letter in text.nfd().chain([' ']) {
        if is_combining_mark(letter) {
            continue;
        }
        if letter.is_alphanumeric() {
            word.extend(letter.to_lowercase());
        } else if apostrophe(letter) {
            tail = word.len();
        } else {
            let tail = std::mem::take(&mut tail);
            if !word.is_empty() {
                take(std::mem::take(&mut word), tail);
            }
        }
    }
}

// Whether a character is one of the marks a person or a font writes an
// apostrophe with.
fn apostrophe(letter: char) -> bool {
    matches!(
        letter,
        '\'' | '`' | '\u{2018}' | '\u{2019}' | '\u{02bc}' | '\u{00b4}'
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_string_folds_to_lowercase_words_split_on_everything_else() {
        assert_eq!(words("The Lantern"), ["the", "lantern"]);
        assert_eq!(
            words("Tide-Walker: No Safe Road"),
            ["tide", "walker", "no", "safe", "road"]
        );
        assert_eq!(words("2001"), ["2001"]);
        assert_eq!(words("  "), Vec::<String>::new());
        assert_eq!(words(""), Vec::<String>::new());
    }

    #[test]
    fn a_diacritic_folds_away() {
        assert_eq!(words("Brévelle"), ["brevelle"]);
        assert_eq!(words("Ñuñez"), ["nunez"]);
        assert_eq!(words("Straße"), ["straße"]);
    }

    #[test]
    fn an_apostrophe_joins_a_word_and_keeps_a_whole_word_after_it() {
        let cases: [(&str, &[&str]); 6] = [
            ("The Heron's Flight", &["the", "herons", "flight"]),
            ("The Heron\u{2019}s Flight", &["the", "herons", "flight"]),
            ("They're Here", &["theyre", "here"]),
            ("Maeve O'Hara", &["maeve", "ohara", "hara"]),
            ("The Boatmen' Song", &["the", "boatmen", "song"]),
            ("Rock 'n' Roll", &["rock", "n", "roll"]),
        ];
        for (text, folded) in cases {
            assert_eq!(words(text), folded, "{text}");
        }
    }

    #[test]
    fn what_a_person_typed_and_running_text_hold_each_word_once() {
        assert_eq!(asked("maeve o'hara"), ["maeve", "ohara"]);
        assert_eq!(asked("herons flight"), ["herons", "flight"]);
    }

    #[test]
    fn a_spelled_word_keeps_its_apostrophe_and_its_place() {
        let text = "The Boatmen' Heron\u{2019}s \u{2018}Rest\u{2019} ' O'Hára";
        assert_eq!(
            spelled(text),
            ["the", "boatmen", "heron's", "rest", "o'hara"]
        );
        assert_eq!(spelled(text).len(), asked(text).len());
        assert!(marked(text));
        assert!(!marked("The Herons"));
    }

    #[test]
    fn a_fold_appends_to_the_buffer_it_is_given() {
        let mut found = vec!["kept".to_string()];
        fold("A Second", &mut found);
        assert_eq!(found, ["kept", "a", "second"]);
    }
}
