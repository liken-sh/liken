//! The size of house text on a 1080-row screen, as libass draws it in the
//! house style of `pod.go`. The arithmetic that places the cues reads the
//! rows from here, so it follows the font.
//!
//! libass makes the line box of a font as tall as its size. mpv's sizes are
//! in rows of a 720-row screen, so a line box on a 1080-row screen is half
//! as tall again. The font's own numbers then give the rows of a letter.

use liken_iced::screen::{FACE_METRIC, line_box};

use super::placement::SCREEN_ROWS;

/// The font size of a subtitle, in rows of a 720-row screen.
const FONT_SIZE: f32 = 28.65;

/// The rows of a 1080-row screen in one row of a 720-row screen, mpv's
/// scaled pixel.
const SCALED: f64 = SCREEN_ROWS / 720.0;

/// The rows from the top of one line to the top of the next, which is the
/// height of a line box.
pub const LINE_PITCH: f64 = SCALED * line_box(FONT_SIZE) as f64;

/// The top of an ascender over the baseline, the foot of a descender under
/// it, and the foot of the line box under it, as shares of the font size.
/// The first two are the letters `l` and `g` of `NotoSans-Regular.ttf`, and
/// the third is `usWinDescent` in its `OS/2` table.
const ASCENDER: f64 = 0.76;
const DESCENDER: f64 = 0.24;
const BOX_DESCENT: f64 = 0.395;

/// The rows of a font size.
const EM: f64 = LINE_PITCH / FACE_METRIC as f64;

/// The rows that one line inks, from the top of an ascender to the foot of a
/// descender, without the outline.
pub const LINE_INK: f64 = (ASCENDER + DESCENDER) * EM;

/// The rows between the foot of a descender in a cue's last line and the end
/// of the cue's line box.
pub const BOX_BELOW_INK: f64 = (BOX_DESCENT - DESCENDER) * EM;

/// The rows of the outline on one side of a letter, from
/// `--sub-outline-size=1.65`.
const OUTLINE: f64 = 1.65 * SCALED;

/// The rows that one line covers with its outline.
pub const LINE_OUTLINED: f64 = (LINE_INK + 2.0 * OUTLINE).round();

/// The row under the outline of a one-line cue that ends on the house row.
/// mpv ends the line box of a plain cue `--sub-margin-y=34` above the foot
/// of the screen, as a whole margin of 13 in its 288 rows.
pub const OUTLINE_END: f64 = (SCREEN_ROWS * (1.0 - 13.0 / 288.0) - BOX_BELOW_INK + OUTLINE).round();

#[cfg(test)]
mod tests {
    use super::*;
    use iced::advanced::graphics::text::cosmic_text::skrifa::instance::{LocationRef, Size};
    use iced::advanced::graphics::text::cosmic_text::skrifa::raw::TableProvider;
    use iced::advanced::graphics::text::cosmic_text::skrifa::{FontRef, MetadataProvider};

    /// The shares that place a cue are those of the font file.
    #[test]
    fn the_shares_of_a_letter_are_those_of_the_font() {
        let font = FontRef::new(liken_iced::font::REGULAR_TTF).expect("the brand's font");
        let em = f64::from(font.head().expect("the head table").units_per_em());
        let glyphs = font.glyph_metrics(Size::unscaled(), LocationRef::default());
        let bounds = |letter| {
            let glyph = font.charmap().map(letter).expect("a glyph");
            glyphs.bounds(glyph).expect("an outline")
        };
        let descent = font.os2().expect("the OS/2 table").us_win_descent();
        for (name, stated, measured) in [
            ("ASCENDER", ASCENDER, f64::from(bounds('l').y_max) / em),
            ("DESCENDER", DESCENDER, -f64::from(bounds('g').y_min) / em),
            ("BOX_DESCENT", BOX_DESCENT, f64::from(descent) / em),
        ] {
            assert!((stated - measured).abs() < 0.001, "{name} is {measured}");
        }
    }

    /// The operator gives mpv the size, and the display places the cues for
    /// it. mpv's option is rounded to a half.
    #[test]
    fn the_operator_gives_mpv_the_size_that_the_cues_are_placed_for() {
        let source = include_str!("../../../pod.go");
        let size: f32 = source
            .split_once("const houseSubtitleSize = \"")
            .and_then(|(_, rest)| rest.split_once('"'))
            .and_then(|(size, _)| size.parse().ok())
            .expect("pod.go states houseSubtitleSize");
        let want = line_box(FONT_SIZE);
        assert!(
            (size - want).abs() <= 0.25,
            "houseSubtitleSize in pod.go is {size}, want {want} rounded to a half"
        );
    }
}
