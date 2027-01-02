//! The text in a piece of HTML, for a provider that writes its plots so.

mod names;

/// What browsers show for the characters from 0x80 to 0x9F, as Windows-1252 has them.
const WINDOWS: [char; 32] = [
    '\u{20AC}', '\u{81}', '\u{201A}', '\u{192}', '\u{201E}', '\u{2026}', '\u{2020}', '\u{2021}',
    '\u{2C6}', '\u{2030}', '\u{160}', '\u{2039}', '\u{152}', '\u{8D}', '\u{17D}', '\u{8F}',
    '\u{90}', '\u{2018}', '\u{2019}', '\u{201C}', '\u{201D}', '\u{2022}', '\u{2013}', '\u{2014}',
    '\u{2DC}', '\u{2122}', '\u{161}', '\u{203A}', '\u{153}', '\u{9D}', '\u{17E}', '\u{178}',
];

/// The longest name that is also valid without its semicolon.
const LONGEST_WITHOUT_SEMICOLON: usize = 6;

/// The paragraphs, with an empty line between them. A line break ends one too.
pub fn paragraphs(html: &str) -> String {
    let mut lines = html.to_owned();
    for end in ["</p>", "<br>", "<br/>", "<br />"] {
        lines = lines.replace(end, "\n");
    }
    let text = unescaped(&without_tags(&lines));
    let paragraphs: Vec<&str> = text
        .split('\n')
        .map(str::trim)
        .filter(|line| !line.is_empty())
        .collect();
    paragraphs.join("\n\n")
}

fn without_tags(html: &str) -> String {
    let (mut text, mut rest) = (String::with_capacity(html.len()), html);
    while let Some((before, tag)) = rest.split_once('<') {
        // A mark without an end is text.
        let Some((_, after)) = tag.split_once('>') else {
            break;
        };
        text += before;
        rest = after;
    }
    text + rest
}

fn unescaped(text: &str) -> String {
    let (mut out, mut rest) = (String::with_capacity(text.len()), text);
    while let Some(at) = rest.find('&') {
        out += &rest[..at];
        rest = &rest[at..];
        let length = reference(rest, &mut out);
        rest = &rest[length..];
    }
    out + rest
}

/// Writes what the reference at the start of a text stands for, and returns its length. What is no
/// reference stays as it is.
fn reference(text: &str, out: &mut String) -> usize {
    match text.strip_prefix("&#") {
        Some(number) => match numbered(number) {
            Some((character, length)) => {
                out.push(character);
                2 + length
            }
            None => {
                out.push('&');
                1
            }
        },
        None => named(text, out),
    }
}

fn numbered(text: &str) -> Option<(char, usize)> {
    let (digits, radix) = match text.strip_prefix(['x', 'X']) {
        Some(digits) => (digits, 16),
        None => (text, 10),
    };
    let length = digits
        .find(|digit: char| !digit.is_digit(radix))
        .unwrap_or(digits.len());
    let end = usize::from(digits[length..].starts_with(';'));
    let length_of_all = text.len() - digits.len() + length + end;
    // `&#;` and `&#x` are text, and so is one digit without a semicolon.
    if length_of_all < 2 {
        return None;
    }
    let value = digits[..length]
        .chars()
        .filter_map(|digit| digit.to_digit(radix));
    let value = value.fold(0u32, |value, digit| {
        value.saturating_mul(radix).saturating_add(digit)
    });
    let character = match value {
        0 => char::REPLACEMENT_CHARACTER,
        0x80..=0x9F => WINDOWS[value as usize - 0x80],
        _ => char::from_u32(value).unwrap_or(char::REPLACEMENT_CHARACTER),
    };
    Some((character, length_of_all))
}

fn named(text: &str, out: &mut String) -> usize {
    let name = &text[1..];
    let length = name
        .find(|character: char| !character.is_ascii_alphanumeric())
        .unwrap_or(name.len());
    let length = length + usize::from(name[length..].starts_with(';'));
    let shorter = (2..length.min(LONGEST_WITHOUT_SEMICOLON + 1)).rev();
    for length in std::iter::once(length).chain(shorter) {
        if let Ok(at) = names::NAMES.binary_search_by_key(&&name[..length], |(name, _)| name) {
            *out += names::NAMES[at].1;
            return 1 + length;
        }
    }
    *out += &text[..1 + length];
    1 + length
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_paragraphs_are_those_that_were_recorded() {
        let recorded: Vec<(String, String)> =
            serde_json::from_str(include_str!("../../../testdata/nfofacts/markup.json")).unwrap();
        assert!(recorded.len() > 30);
        for (html, text) in recorded {
            assert_eq!(paragraphs(&html), text, "{html}");
        }
    }
}
