// Whether a logo can be seen on a page. A logo keeps its own colors, so a
// dark one on a dark page is there and nobody sees it. Contrast needs only
// luminance, so the worker that decodes a logo counts its pixels by their
// luminance once, and a screen compares the counts with any page color.

use iced_winit::core::Color;

use super::tone;

const LEVELS: usize = 256;

// A pixel under this alpha is part of a soft edge and not of the letters.
const OPAQUE: u8 = 200;

// A logo reads where this share of its pixels has this contrast with the
// page. Letters with a dark outline or a second color keep some pixels under
// it, so the share is not the whole.
const CONTRAST: f32 = 2.0;
const SHARE: f32 = 0.6;

// A word in another color can disappear from a logo that passes on the whole.
// So the logo is read in three parts, from the top to the foot, and this
// share of the pixels of each part must stand out too. A part with few of the
// logo's pixels is an ornament or the top of a tall letter, and does not
// count.
const PARTS: usize = 3;
const PART_SHARE: f32 = 0.4;
const PART_LEAST: f32 = 0.18;

/// How many opaque pixels of an image are at each level of luminance, in
/// three parts of equal height.
#[derive(Clone, Debug, PartialEq)]
pub(in crate::art) struct Lights {
    parts: [[u32; LEVELS]; PARTS],
}

impl Lights {
    /// Count an image this many pixels wide, from the pieces of its pixels.
    /// Each piece holds whole rows.
    pub(in crate::art) fn of<'a>(width: u32, rgba: impl IntoIterator<Item = &'a [u8]>) -> Self {
        let linear = tone::linear();
        let mut parts = [[0; LEVELS]; PARTS];
        let rows: Vec<&[[u8; 4]]> = rgba
            .into_iter()
            .flat_map(|piece| piece.as_chunks().0.chunks(width.max(1) as usize))
            .collect();
        let drawn = |row: &&[[u8; 4]]| row.iter().any(|pixel| pixel[3] > OPAQUE);
        let first = rows.iter().position(drawn).unwrap_or(0);
        let rows = &rows[first..rows.iter().rposition(drawn).map_or(first, |last| last + 1)];
        for (index, row) in rows.iter().enumerate() {
            let part = &mut parts[index * PARTS / rows.len()];
            for [red, green, blue, alpha] in *row {
                if *alpha > OPAQUE {
                    let light = [red, green, blue].map(|code| linear[*code as usize]);
                    let level = (tone::luminance(light) * LEVELS as f32) as usize;
                    part[level.min(LEVELS - 1)] += 1;
                }
            }
        }
        Self { parts }
    }

    /// Whether an image of these pixels can be seen on this color. An image
    /// with no opaque pixel cannot.
    pub(in crate::art) fn read_on(&self, page: Color) -> bool {
        let page = tone::luminance([page.r, page.g, page.b].map(tone::decoded));
        let parts = self.parts.map(|levels| {
            let (mut seen, mut all) = (0, 0);
            for (level, count) in levels.iter().enumerate() {
                let light = (level as f32 + 0.5) / LEVELS as f32;
                all += count;
                if contrast(light, page) >= CONTRAST {
                    seen += count;
                }
            }
            (seen as f32, all as f32)
        });
        let seen: f32 = parts.iter().map(|(seen, _)| seen).sum();
        let all: f32 = parts.iter().map(|(_, all)| all).sum();
        all > 0.0
            && seen >= SHARE * all
            && parts
                .iter()
                .all(|(seen, part)| *part < PART_LEAST * all || *seen >= PART_SHARE * part)
    }
}

/// The contrast ratio of two luminances, from 1 to 21.
pub(super) fn contrast(one: f32, other: f32) -> f32 {
    (one.max(other) + 0.05) / (one.min(other) + 0.05)
}

#[cfg(test)]
mod tests {
    use super::*;

    const WHITE: [u8; 4] = [255, 255, 255, 255];
    const BLACK: [u8; 4] = [0, 0, 0, 255];
    const CLEAR: [u8; 4] = [255, 255, 255, 0];

    fn logo(parts: &[([u8; 4], usize)]) -> Lights {
        let rgba: Vec<u8> = parts
            .iter()
            .flat_map(|(pixel, count)| pixel.repeat(*count))
            .collect();
        Lights::of(rgba.len() as u32 / 4, [rgba.as_slice()])
    }

    // Three rows of a logo, each of one color and with this many pixels of
    // it. Most of the pixels of each logo stand out from the page.
    #[test]
    fn a_logo_with_a_word_that_disappears_does_not_read() {
        let page = Color::from_rgb8(0x9e, 0xc8, 0xff);
        let red = [0xb0, 0x10, 0x18, 255];
        let cases = [
            ("every word reads", [(red, 80), (red, 80), (red, 80)], true),
            (
                "the last disappears",
                [(red, 80), (red, 80), (WHITE, 80)],
                false,
            ),
            (
                "the first disappears",
                [(WHITE, 60), (red, 80), (red, 80)],
                false,
            ),
            ("an ornament", [(WHITE, 20), (red, 80), (red, 80)], true),
        ];
        for (name, rows, reads) in cases {
            let rgba: Vec<u8> = rows
                .iter()
                .flat_map(|(pixel, count)| [pixel.repeat(*count), CLEAR.repeat(100 - count)])
                .flatten()
                .collect();
            assert_eq!(Lights::of(100, [&*rgba]).read_on(page), reads, "{name}");
        }
    }

    #[test]
    fn a_logo_reads_where_most_of_its_opaque_pixels_stand_out() {
        let cases = [
            ("white on black", logo(&[(WHITE, 10)]), Color::BLACK, true),
            ("white on white", logo(&[(WHITE, 10)]), Color::WHITE, false),
            ("black on black", logo(&[(BLACK, 10)]), Color::BLACK, false),
            (
                "clear pixels do not count",
                logo(&[(BLACK, 10), (CLEAR, 90)]),
                Color::WHITE,
                true,
            ),
            (
                "six in ten",
                logo(&[(WHITE, 6), (BLACK, 4)]),
                Color::BLACK,
                true,
            ),
            ("half", logo(&[(WHITE, 5), (BLACK, 5)]), Color::BLACK, false),
            ("nothing drawn", logo(&[(CLEAR, 10)]), Color::BLACK, false),
        ];
        for (name, logo, page, reads) in cases {
            assert_eq!(logo.read_on(page), reads, "{name}");
        }
    }
}
