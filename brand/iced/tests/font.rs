// Reads the embedded fonts with the font database that `iced` uses.

use iced_widget::core::alignment::Vertical;
use iced_widget::core::font::{Family, Style, Weight};
use iced_widget::core::text::{Alignment, LineHeight, Paragraph as _, Shaping, Text, Wrapping};
use iced_widget::core::{Font, Pixels, Size};
use iced_widget::graphics::text::Paragraph;
use iced_widget::graphics::text::cosmic_text::fontdb;
use iced_widget::graphics::text::font_system;
use liken_iced::font;

// The single face that a font file contains.
fn face(bytes: &'static [u8]) -> fontdb::FaceInfo {
    let mut database = fontdb::Database::new();
    database.load_font_data(bytes.to_vec());

    database
        .faces()
        .next()
        .expect("the embedded file holds no face")
        .clone()
}

fn families(info: &fontdb::FaceInfo) -> Vec<String> {
    info.families.iter().map(|(name, _)| name.clone()).collect()
}

#[test]
fn the_embedded_regular_file_is_the_family_in_the_normal_style() {
    let info = face(font::REGULAR_TTF);

    assert!(families(&info).contains(&font::FAMILY.to_string()));
    assert_eq!(info.style, fontdb::Style::Normal);
}

#[test]
fn the_embedded_italic_file_is_the_family_in_the_italic_style() {
    let info = face(font::ITALIC_TTF);

    assert!(families(&info).contains(&font::FAMILY.to_string()));
    assert_eq!(info.style, fontdb::Style::Italic);
}

#[test]
fn the_embedded_semibold_file_is_the_family_upright_at_the_semibold_weight() {
    let info = face(font::SEMIBOLD_TTF);

    assert!(families(&info).contains(&font::FAMILY.to_string()));
    assert_eq!(info.style, fontdb::Style::Normal);
    assert_eq!(info.weight, fontdb::Weight::SEMIBOLD);
}

#[test]
fn load_adds_the_three_faces_to_the_shared_font_system() {
    font::load();

    let mut fonts = font_system()
        .write()
        .expect("locking the shared font system for writing");
    let faces: Vec<(fontdb::Style, fontdb::Weight)> = fonts
        .raw()
        .db()
        .faces()
        .filter(|info| info.families.iter().any(|(name, _)| name == font::FAMILY))
        .map(|info| (info.style, info.weight))
        .collect();

    assert!(faces.contains(&(fontdb::Style::Normal, fontdb::Weight::NORMAL)));
    assert!(faces.contains(&(fontdb::Style::Italic, fontdb::Weight::NORMAL)));
    assert!(faces.contains(&(fontdb::Style::Normal, fontdb::Weight::SEMIBOLD)));
}

const PROSE: &str = "Under orders from an evil magician, a sleepwalker is sent out at night \
                     to commit murder in a small town at the edge of the mountains. A spy goes \
                     to the city, meets a priest who reads the cards, and learns that one man \
                     runs the trade.";

// The width that the shaper sets this text at in this font, as a share of
// the font size.
fn width(content: &str, font: Font) -> f32 {
    let size = 25.0;
    let line = Paragraph::with_text(Text {
        content,
        bounds: Size::INFINITE,
        size: Pixels(size),
        line_height: LineHeight::default(),
        font,
        align_x: Alignment::Left,
        align_y: Vertical::Top,
        shaping: Shaping::Advanced,
        wrapping: Wrapping::None,
    });
    line.min_width() / size
}

#[test]
fn the_average_advances_are_those_of_prose() {
    font::load();
    let characters = PROSE.chars().count() as f32;

    let regular = width(PROSE, font::REGULAR) / characters;
    let semibold = width(PROSE, font::SEMIBOLD) / characters;

    assert!((font::ADVANCE / regular - 1.0).abs() < 0.02, "{regular}");
    assert!(
        (font::SEMIBOLD_ADVANCE / semibold - 1.0).abs() < 0.02,
        "{semibold}"
    );
}

// The programs that never ask for the semibold face load it too. Each of the
// three fonts has its own widths, so a font that took another one's face
// would have that one's width.
#[test]
fn each_font_draws_its_own_face_with_all_three_loaded() {
    font::load();

    let regular = width(PROSE, font::REGULAR);
    assert!(width(PROSE, font::SEMIBOLD) > regular * 1.02);
    assert!(width(PROSE, font::ITALIC) < regular * 0.99);
}

#[test]
fn the_three_fonts_share_a_family_and_differ_in_style_or_weight() {
    assert_eq!(font::REGULAR.family, Family::Name(font::FAMILY));
    assert_eq!(font::ITALIC.family, Family::Name(font::FAMILY));
    assert_eq!(font::REGULAR.style, Style::Normal);
    assert_eq!(font::ITALIC.style, Style::Italic);
    assert_eq!(font::ITALIC.weight, font::REGULAR.weight);
    assert_eq!(font::ITALIC.stretch, font::REGULAR.stretch);
    assert_eq!(font::SEMIBOLD.family, Family::Name(font::FAMILY));
    assert_eq!(font::SEMIBOLD.style, Style::Normal);
    assert_eq!(font::SEMIBOLD.stretch, font::REGULAR.stretch);
    assert_eq!(font::REGULAR.weight, Weight::Normal);
    assert_eq!(font::SEMIBOLD.weight, Weight::Semibold);
}
