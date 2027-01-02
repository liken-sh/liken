//! Which characters are letters and digits, for a comparison of titles that leaves out the rest.
//! `char::is_alphabetic` has other characters, such as the vowel signs of Hindi.

mod table;

pub fn is_letter(character: char) -> bool {
    has(&table::LETTERS, character)
}

pub fn is_digit(character: char) -> bool {
    has(&table::DIGITS, character)
}

fn has(ranges: &[(u32, u32)], character: char) -> bool {
    let character = u32::from(character);
    let after = ranges.partition_point(|(first, _)| *first <= character);
    after > 0 && character <= ranges[after - 1].1
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn letters_and_digits() {
        for (text, letter, digit) in [
            ("aZéß東İʰ", true, false),
            ("09٤२", false, true),
            ("\0 !_-²½Ⅳ\u{301}\u{93F}", false, false),
        ] {
            for character in text.chars() {
                assert_eq!(
                    (is_letter(character), is_digit(character)),
                    (letter, digit),
                    "{character:?}"
                );
            }
        }
    }
}
