// The words of a line that a person who heard it could repeat, folded the
// way the title search folds, so a query meets them whatever its case, its
// accents, and its apostrophes.

use crate::catalog::search::fold;

// A name longer than this before a colon is a sentence and not a speaker.
const SPEAKER: usize = 25;

/// A line without what nobody says: a sound in brackets, `[door opens]` or
/// `(sighs)`, a note of music, the dash that starts a second speaker's
/// row, and the speaker's name, `JOHN:`.
pub fn spoken(line: &str) -> String {
    let mut depth = 0_usize;
    let mut kept = String::with_capacity(line.len());
    for letter in line.chars() {
        match letter {
            '[' | '(' => depth += 1,
            ']' | ')' => depth = depth.saturating_sub(1),
            '\u{266a}' | '\u{266b}' => {}
            _ if depth == 0 => kept.push(letter),
            _ => {}
        }
    }
    let rows: Vec<&str> = kept
        .split('\n')
        .map(|row| unnamed(undashed(row)).trim())
        .filter(|row| !row.is_empty())
        .collect();
    rows.join("\n")
}

fn undashed(row: &str) -> &str {
    row.trim_start_matches(|letter: char| letter.is_whitespace() || letter == '-')
}

// The row without its speaker. A name in capitals before a colon is a
// speaker, and a clock reading such as "AT 10:30" is not.
fn unnamed(row: &str) -> &str {
    let Some((name, rest)) = row.split_once(':') else {
        return row;
    };
    let named = name.len() < SPEAKER
        && name.chars().any(char::is_alphabetic)
        && !name.chars().any(char::is_lowercase)
        && !rest.starts_with(|letter: char| letter.is_ascii_digit());
    if named { undashed(rest) } else { row }
}

/// The folded words of text that is already spoken, or that a person
/// typed. "gonna" is the two words "going to", because a person who quotes
/// a line writes either one.
pub fn words(text: &str) -> Vec<String> {
    let mut found = Vec::new();
    fold::joined(text, &mut found);
    let short = |word: &String| CONTRACTIONS.iter().any(|(short, _)| short == word);
    if !found.iter().any(short) {
        return found;
    }
    found
        .into_iter()
        .flat_map(
            |word| match CONTRACTIONS.iter().find(|(short, _)| *short == word) {
                Some((_, long)) => long.iter().map(|word| (*word).to_string()).collect(),
                None => vec![word],
            },
        )
        .collect()
}

const CONTRACTIONS: [(&str, [&str; 2]); 3] = [
    ("gonna", ["going", "to"]),
    ("wanna", ["want", "to"]),
    ("gotta", ["got", "to"]),
];

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_line_is_read_without_what_nobody_says() {
        let cases = [
            ("[door opens] Come in.", "Come in."),
            ("(sighs)", ""),
            ("KEEPER: Bring the lantern.", "Bring the lantern."),
            ("- MRS. GRAY: Who is it?\n- Nobody.", "Who is it?\nNobody."),
            (
                "Remember this: bring a rope.",
                "Remember this: bring a rope.",
            ),
            ("AT 10:30 SHARP", "AT 10:30 SHARP"),
            ("\u{266a} Over the marsh \u{266a}", "Over the marsh"),
        ];
        for (line, said) in cases {
            assert_eq!(spoken(line), said, "{line}");
        }
    }

    #[test]
    fn words_fold_the_same_however_a_person_writes_them() {
        let cases = [
            ("We're gonna need a rope", "were going to need a rope"),
            ("were going to need a rope", "were going to need a rope"),
            ("I WANNA go, I gotta go", "i want to go i got to go"),
            ("Caf\u{e9}\u{2019}s closed", "cafes closed"),
        ];
        for (text, folded) in cases {
            assert_eq!(words(text).join(" "), folded);
        }
    }
}
