// What the script of a text changes about its lines: how tall a line is, how
// wide a character is, where a line can break, and which mark ends a
// sentence.

use unicode_script::{Script, UnicodeScript};

use super::LEADING;

// The leading of a script that stacks marks or letters over and under its
// line. From the top of its tallest letter to the foot of its lowest, Tibetan
// draws 1.78 of the size in the fonts of our images, Arabic with its vowels
// 1.67, Burmese 1.48, and Thai 1.44. Every other script of the common ones
// draws inside `LEADING`.
const TALL: f32 = 1.8;

/// How far the letters of a tall script reach past the box of a line of
/// `LEADING`, over it or under it, as a share of the size.
pub const PAST: f32 = 0.4;

/// How far down a line of this content stands from where the shaper puts it,
/// as a share of the size, when it is under another line. A Tibetan letter
/// hangs from its top line, and the marks over that line reach into the line
/// above.
pub fn sink(content: &str) -> f32 {
    match content.chars().any(|one| one.script() == Script::Tibetan) {
        true => 0.25,
        false => 0.0,
    }
}

/// The height of one line of a block of this content, as a share of its
/// size. A name or a word of a tall script makes every line of the block as
/// tall as the script needs, so the lines stay evenly spaced.
pub fn leading(content: &str) -> f32 {
    match content.chars().any(tall) {
        true => TALL,
        false => LEADING,
    }
}

/// How many lines of this content stand in the room that a page gives to
/// `cap` lines, to the nearest line.
pub fn cap(content: &str, cap: usize) -> usize {
    fit(cap, leading(content))
}

fn fit(cap: usize, leading: f32) -> usize {
    ((cap as f32 * LEADING / leading).round() as usize).max(cap.min(1))
}

/// The height of the tallest block that stands in the room of `cap` lines, as
/// a share of its size: one of a tall script where the nearest line is over
/// the room.
pub fn tallest(cap: usize) -> f32 {
    (cap as f32 * LEADING).max(fit(cap, TALL) as f32 * TALL)
}

fn tall(one: char) -> bool {
    matches!(
        one.script(),
        Script::Arabic | Script::Myanmar | Script::Thai | Script::Tibetan
    )
}

/// Whether this content has a letter of a script that reads from right to
/// left.
pub fn right_to_left(content: &str) -> bool {
    content.chars().any(|one| {
        matches!(
            one.script(),
            Script::Arabic | Script::Hebrew | Script::Nko | Script::Syriac | Script::Thaana
        )
    })
}

/// Whether a character is as wide as its size, as in Chinese, Japanese, and
/// Korean.
pub fn wide(one: char) -> bool {
    matches!(
        one.script(),
        Script::Bopomofo | Script::Han | Script::Hangul | Script::Hiragana | Script::Katakana
    ) || matches!(one, '\u{3000}'..='\u{30ff}' | '\u{ff01}'..='\u{ff60}')
}

/// Whether a character is of a script that writes no space between two
/// words. Korean writes one.
pub fn unspaced(one: char) -> bool {
    (wide(one) && one.script() != Script::Hangul)
        || matches!(
            one.script(),
            Script::Khmer | Script::Lao | Script::Myanmar | Script::Thai | Script::Tibetan
        )
}

// The marks that end a sentence and nothing else, so one needs no space and
// no capital after it: those of Chinese and Japanese, of Hindi, of Arabic and
// Urdu, of Burmese, and of Khmer.
const STOPS: [char; 9] = ['。', '！', '？', '।', '॥', '؟', '۔', '။', '។'];

// The quotes and brackets that can close after such a mark.
const CLOSERS: [char; 7] = ['」', '』', '）', '】', '"', '\u{201d}', '\u{2019}'];

/// Where the last sentence that ends on one of those marks ends, in bytes,
/// with the quote or the bracket that closes after it.
pub fn stop(content: &str) -> Option<usize> {
    let (at, mark) = content.rmatch_indices(STOPS).next()?;
    let end = at + mark.len();
    let after = &content[end..];
    Some(end + after.len() - after.trim_start_matches(CLOSERS).len())
}

#[cfg(test)]
mod tests;
