// The files section on the canvas: the heading, then the blocks in two
// columns, each a name over a rule, a picture line, and its groups of rows.
// The measures are the model's, so the page places the section by the
// height the model answers.

use iced_wgpu::Renderer;
use iced_widget::canvas;
use iced_winit::core::font::Weight;
use iced_winit::core::{Color, Point};

use super::{
    Block, COLUMN_GAP, COLUMNS, Files, GROUP_PAD, Group, HEADING, HEADING_GAP, MOST_WIDTH, NAME,
    OVER_PICTURE, ROW, ROW_GAP, ROW_SPACE, RULE, Row, SMALL, UNDER_NAME, UNDER_PICTURE,
};
use crate::look::{self, Ink, Pen, Typeface};
use crate::views::{area, pixels, text};

// The column the dot draws in, before a row's language and a block's name.
const DOT_COLUMN: f32 = 18.0;
const DOT: f32 = 4.0;
// The column of a group's label, and the space after it.
const LABEL_COLUMN: f32 = 120.0;
const LABEL_GAP: f32 = 16.0;
// The column of a row's language, on a page of regular words and on one of
// semibold words, whose names are a little wider.
const LANGUAGE_COLUMN: f32 = 130.0;
const SEMIBOLD_LANGUAGE_COLUMN: f32 = 135.0;

/// Draw the section with its heading's top left at `at`, in this width.
pub fn draw(frame: &mut canvas::Frame<Renderer>, ink: &Ink, files: &Files, at: Point, width: f32) {
    if files.blocks.is_empty() {
        return;
    }
    text::line(frame, HEADING, at, look::HEADING, ink.muted, width);
    let column = (width.min(MOST_WIDTH) - COLUMN_GAP) / COLUMNS as f32;
    let mut top = at.y + text::height(1, look::HEADING) + HEADING_GAP;
    for pair in files.blocks.chunks(COLUMNS) {
        for (index, block) in pair.iter().enumerate() {
            let left = at.x + index as f32 * (column + COLUMN_GAP);
            draw_block(frame, ink, block, Point::new(left, top), column);
        }
        top += pair.iter().map(Block::height).fold(0.0, f32::max) + ROW_GAP;
    }
}

fn draw_block(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    block: &Block,
    at: Point,
    width: f32,
) {
    let right = at.x + width;
    let mut y = at.y;
    let name_at = match block.plays {
        true => {
            dot(frame, ink, Point::new(at.x, y), NAME);
            at.x + DOT_COLUMN
        }
        false => at.x,
    };
    let name_pen = match block.plays {
        true => ink.text,
        false => ink.muted,
    };
    text::line(
        frame,
        &block.name,
        Point::new(name_at, y),
        NAME,
        name_pen,
        right - name_at,
    );
    // The size sits on the name's baseline, at the right edge.
    right_aligned(
        frame,
        &block.aside,
        right,
        y + (NAME - SMALL),
        ink.faint.face(SMALL),
        ink.faint.color,
    );
    y += text::height(1, NAME) + UNDER_NAME;
    rule(frame, at.x, y, width, ink.rule);
    y += RULE + OVER_PICTURE;
    text::line(
        frame,
        &block.picture,
        Point::new(at.x, y),
        SMALL,
        ink.faint,
        width,
    );
    y += text::height(1, SMALL) + UNDER_PICTURE;
    for group in &block.groups {
        draw_group(frame, ink, group, Point::new(at.x, y), width);
        y += group.height();
    }
}

fn draw_group(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    group: &Group,
    at: Point,
    width: f32,
) {
    let mut y = at.y + GROUP_PAD;
    let lift = ROW - SMALL;
    text::line(
        frame,
        group.label,
        Point::new(at.x, y + lift),
        SMALL,
        ink.muted,
        LABEL_COLUMN,
    );
    let left = at.x + LABEL_COLUMN + LABEL_GAP;
    for row in &group.rows {
        draw_row(frame, ink, row, Point::new(left, y), at.x + width - left);
        y += text::height(1, ROW) + ROW_SPACE;
    }
    let under = at.y + group.height() - RULE;
    rule(frame, at.x, under, width, ink.rule);
}

// The pens of a row's language and of the words after it. The row that plays
// stands out by its brighter language and its dot, and never by a color with
// less opacity, which loses its contrast on a light page.
fn pens(ink: &Ink, plays: bool) -> (Pen, Pen) {
    match plays {
        true => (ink.text, ink.muted),
        false => (ink.muted, ink.faint),
    }
}

fn language_column(weight: Weight) -> f32 {
    match weight {
        Weight::Semibold => SEMIBOLD_LANGUAGE_COLUMN,
        _ => LANGUAGE_COLUMN,
    }
}

fn draw_row(frame: &mut canvas::Frame<Renderer>, ink: &Ink, row: &Row, at: Point, width: f32) {
    if row.plays {
        dot(frame, ink, at, ROW);
    }
    let (language, detail) = pens(ink, row.plays);
    let language_at = at.x + DOT_COLUMN;
    text::line(
        frame,
        &row.language,
        Point::new(language_at, at.y),
        ROW,
        language,
        language_column(language.weight),
    );
    let detail_at = language_at + language_column(language.weight);
    let right = at.x + width;
    text::line(
        frame,
        &row.detail,
        Point::new(detail_at, at.y),
        ROW,
        detail,
        right - detail_at - LABEL_COLUMN,
    );
    right_aligned(
        frame,
        row.role,
        right,
        at.y + (ROW - SMALL),
        Typeface::italic(SMALL),
        ink.muted.color,
    );
}

// The accent's dot, centered on a line of this size whose top is at `at`.
fn dot(frame: &mut canvas::Frame<Renderer>, ink: &Ink, at: Point, size: f32) {
    let center = Point::new(at.x + DOT, at.y + text::height(1, size) / 2.0);
    frame.fill(&canvas::Path::circle(center, DOT), ink.accent);
}

fn rule(frame: &mut canvas::Frame<Renderer>, x: f32, y: f32, width: f32, color: Color) {
    pixels::fill(frame, pixels::level(area(x, y, width, RULE)), color);
}

// One line whose right edge is at `right`, measured by the shaper, so it
// ends on the column's edge whatever its glyphs.
fn right_aligned(
    frame: &mut canvas::Frame<Renderer>,
    content: &str,
    right: f32,
    y: f32,
    face: Typeface,
    color: Color,
) {
    if content.is_empty() {
        return;
    }
    let width = text::measured(content, face.measure());
    text::line_in(
        frame,
        content,
        Point::new(right - width, y),
        face,
        color,
        width + face.size,
    );
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::art::PageColor;

    fn luminance(color: Color) -> f32 {
        let [r, g, b, _] = color.into_linear();
        0.2126 * r + 0.7152 * g + 0.0722 * b
    }

    // The longest names that the regular column holds.
    #[test]
    fn a_language_that_fits_the_regular_column_fits_the_semibold_one() {
        for language in ["Swiss German", "Luba-Katanga", "Church Slavic"] {
            for weight in [Weight::Normal, Weight::Semibold] {
                let taken = text::measured(language, Typeface::upright(ROW, weight));
                assert!(taken <= language_column(weight), "{language}: {taken}");
            }
        }
    }

    #[test]
    fn every_track_reads_on_a_light_page() {
        let page = Color::from_rgb8(0xd6, 0xd0, 0xc0);
        let ink = Ink::on(&PageColor {
            pale: true,
            top: page,
            foot: page,
            hue: 1.5,
            chroma: 0.02,
        });
        for plays in [true, false] {
            let (language, detail) = pens(&ink, plays);
            for Pen { color, .. } in [language, detail] {
                let contrast = (luminance(page) + 0.05) / (luminance(color) + 0.05);
                assert_eq!(color.a, 1.0);
                assert!(contrast >= 4.5, "{contrast} for {color:?}");
            }
        }
    }
}
