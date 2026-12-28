//! Japanese and Korean text draws with no empty box in the face that each
//! view uses.
//!
//! The font system here is the embedded faces and the small fonts that the
//! brand's own tests use, so the fonts of the machine have no part in it.

use iced_wgpu::graphics::text::cosmic_text::fontdb::Database;
use iced_wgpu::graphics::text::cosmic_text::{Buffer, Metrics, Shaping};
use iced_wgpu::graphics::text::to_attributes;
use iced_winit::core::Color;
use liken_iced::font;
use liken_iced::screen::FACE_METRIC;
use media_browser::look::{self, Pen, Typeface};

fn database() -> Database {
    let mut database = Database::new();
    for file in [font::REGULAR_TTF, font::ITALIC_TTF, font::SEMIBOLD_TTF] {
        database.load_font_data(file.to_vec());
    }
    database.load_fonts_dir(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../brand/iced/tests/fonts"
    ));
    database
}

// How many glyphs draw this text in this face, and how many of them are glyph
// 0, the empty box of a character that no font has.
fn glyphs(content: &str, face: Typeface) -> (usize, usize) {
    let mut fonts = font::with_fallback(database());
    let line = face.size * FACE_METRIC;
    let mut buffer = Buffer::new(&mut fonts, Metrics::new(face.size, line));
    let attributes = to_attributes(face.font);
    buffer.set_text(&mut fonts, content, &attributes, Shaping::Advanced, None);
    buffer.shape_until_scroll(&mut fonts, false);
    let drawn: Vec<u16> = buffer
        .layout_runs()
        .flat_map(|run| run.glyphs)
        .map(|glyph| glyph.glyph_id)
        .collect();
    (
        drawn.len(),
        drawn.iter().filter(|glyph| **glyph == 0).count(),
    )
}

#[test]
fn japanese_and_korean_text_draws_whole_in_the_face_of_every_view() {
    let dark = Pen::regular(Color::WHITE);
    let pale = Pen::semibold(Color::BLACK);
    let views = [
        ("tagline of a page", Typeface::italic(look::TAGLINE)),
        ("title of a page", Typeface::regular(look::TITLE)),
        ("title under a card", dark.face(look::CAPTION)),
        (
            "title under a card on a pale page",
            pale.face(look::CAPTION),
        ),
        ("name of the cast", dark.face(look::FACE)),
        ("name of the cast on a pale page", pale.face(look::FACE)),
        ("role under a name", Typeface::italic(look::FACE)),
        ("name of an episode", dark.face(look::NAME)),
        ("name of an episode on a pale page", pale.face(look::NAME)),
    ];

    for (view, face) in views {
        for content in ["「東京物語、直骨。」", "기생충"] {
            let (drawn, empty) = glyphs(content, face);
            assert_eq!(drawn, content.chars().count(), "{view}: {content}");
            assert_eq!(empty, 0, "{view}: {content}");
        }
    }
}
