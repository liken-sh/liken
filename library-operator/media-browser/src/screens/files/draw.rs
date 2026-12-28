// The files section on the canvas: the heading, then the blocks in two
// columns, each a name over a rule, a picture line, and its groups of rows.
// The measures are the model's, so the page places the section by the
// height the model answers.

use iced_wgpu::Renderer;
use iced_widget::canvas;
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
// The least and the most that the column of the languages takes, with the
// space after a name. The least is the room of a common name, so a film with
// English alone has its columns where most films do. A name longer than the
// most is cut.
const LEAST_LANGUAGE: f32 = 130.0;
const MOST_LANGUAGE: f32 = 280.0;
const LANGUAGE_GAP: f32 = 14.0;
// The space between a row's words and its role.
const ROLE_GAP: f32 = 16.0;

/// Draw the section with its heading's top left at `at`, in this width.
pub fn draw(frame: &mut canvas::Frame<Renderer>, ink: &Ink, files: &Files, at: Point, width: f32) {
    if files.blocks.is_empty() {
        return;
    }
    text::line(frame, HEADING, at, look::HEADING, ink.muted, width);
    let column = (width.min(MOST_WIDTH) - COLUMN_GAP) / COLUMNS as f32;
    let language = language_column(ink, files);
    let mut top = at.y + text::height(1, look::HEADING) + HEADING_GAP;
    for pair in files.blocks.chunks(COLUMNS) {
        for (index, block) in pair.iter().enumerate() {
            let left = at.x + index as f32 * (column + COLUMN_GAP);
            draw_block(frame, ink, block, Point::new(left, top), column, language);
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
    language: f32,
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
        draw_group(frame, ink, group, Point::new(at.x, y), width, language);
        y += group.height();
    }
}

fn draw_group(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    group: &Group,
    at: Point,
    width: f32,
    language: f32,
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
        draw_row(
            frame,
            ink,
            row,
            Point::new(left, y),
            at.x + width - left,
            language,
        );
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

// The width of the column of the languages, which is one width in every group
// of the section, so the words after the names start on one line.
fn language_column(ink: &Ink, files: &Files) -> f32 {
    let groups = files.blocks.iter().flat_map(|block| &block.groups);
    groups
        .flat_map(|group| &group.rows)
        .map(|row| text::measured(&row.language, pens(ink, row.plays).0.face(ROW)) + LANGUAGE_GAP)
        .fold(LEAST_LANGUAGE, f32::max)
        .min(MOST_LANGUAGE)
}

fn draw_row(
    frame: &mut canvas::Frame<Renderer>,
    ink: &Ink,
    row: &Row,
    at: Point,
    width: f32,
    column: f32,
) {
    if row.plays {
        dot(frame, ink, at, ROW);
    }
    let (language, detail) = pens(ink, row.plays);
    let language_at = at.x + DOT_COLUMN;
    text::line(
        frame,
        &text::measured_cut(&row.language, language.face(ROW), column - LANGUAGE_GAP),
        Point::new(language_at, at.y),
        ROW,
        language,
        column,
    );
    let detail_at = language_at + column;
    let right = at.x + width;
    let role = match row.role.is_empty() {
        true => 0.0,
        false => text::measured(row.role, Typeface::italic(SMALL)) + ROLE_GAP,
    };
    let room = right - detail_at - role;
    text::line(
        frame,
        &text::measured_cut(&row.detail, detail.face(ROW), room),
        Point::new(detail_at, at.y),
        ROW,
        detail,
        room,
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
    let width = text::measured(content, face);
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

    // A section with one track in each of these languages.
    fn spoken(languages: &[&str]) -> Files {
        let rows = languages.iter().map(|language| Row {
            language: language.to_string(),
            detail: "AC3 5.1".into(),
            role: "",
            plays: false,
        });
        Files {
            blocks: vec![Block {
                name: String::new(),
                aside: String::new(),
                picture: String::new(),
                groups: vec![Group {
                    label: "Sound",
                    rows: rows.collect(),
                }],
                plays: false,
            }],
        }
    }

    #[test]
    fn the_column_of_the_languages_fits_the_longest_name() {
        for ink in [Ink::black(), pale()] {
            let face = ink.muted.face(ROW);
            for language in ["English", "Swiss German", "Church Slavic", "日本語"] {
                let column = language_column(&ink, &spoken(&["English", language]));
                let taken = text::measured(language, face);
                assert!(taken + LANGUAGE_GAP <= column, "{language}: {taken}");
            }
            let long = "W".repeat(60);
            assert_eq!(language_column(&ink, &spoken(&[&long])), MOST_LANGUAGE);
            assert_eq!(language_column(&ink, &spoken(&["Thai"])), LEAST_LANGUAGE);
        }
    }

    const PAGE: Color = Color::from_rgb8(0xd6, 0xd0, 0xc0);

    // The ink of a page this pale, whose small words are semibold.
    fn pale() -> Ink {
        Ink::on(&PageColor {
            pale: true,
            top: PAGE,
            foot: PAGE,
            hue: 1.5,
            chroma: 0.02,
        })
    }

    #[test]
    fn every_track_reads_on_a_light_page() {
        let page = PAGE;
        let ink = pale();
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
