//! The font that draws each character that the brand's font does not have.
//!
//! Each test builds a font system from the embedded faces and the small
//! fonts of `tests/fonts/`, so the fonts of the machine have no part in it.

use iced_widget::graphics::text::cosmic_text::fontdb::{Database, Source};
use iced_widget::graphics::text::cosmic_text::{
    Attrs, Buffer, FontSystem, Metrics, Shaping, Style, Weight,
};
use iced_widget::graphics::text::to_attributes;
use liken_iced::font;

const JAPANESE: &str = "Noto Sans CJK JP";
const KOREAN: &str = "Noto Sans CJK KR";
const EMOJI: &str = "Noto Color Emoji";
const LAST_RESORT: &str = "Unifont";

// The embedded faces, and every font of tests/fonts/.
fn database() -> Database {
    let mut database = Database::new();
    for file in [font::REGULAR_TTF, font::ITALIC_TTF, font::SEMIBOLD_TTF] {
        database.load_font_data(file.to_vec());
    }
    database.load_fonts_dir(concat!(env!("CARGO_MANIFEST_DIR"), "/tests/fonts"));
    database
}

// The family and the glyph of each character as the shaper sets it. Glyph 0
// is the empty box of a character that the font does not have.
fn shaped(fonts: &mut FontSystem, content: &str, attributes: &Attrs) -> Vec<(String, u16)> {
    let mut buffer = Buffer::new(fonts, Metrics::new(20.0, 28.0));
    buffer.set_text(fonts, content, attributes, Shaping::Advanced, None);
    buffer.shape_until_scroll(fonts, false);

    buffer
        .layout_runs()
        .flat_map(|run| run.glyphs)
        .map(|glyph| {
            let face = fonts.db().face(glyph.font_id).expect("the glyph's face");
            (face.families[0].0.clone(), glyph.glyph_id)
        })
        .collect()
}

// The families that draw this text, or the word "missing" for a character
// that draws as an empty box.
fn families(content: &str, attributes: &Attrs) -> Vec<String> {
    let mut families: Vec<String> =
        shaped(&mut font::with_fallback(database()), content, attributes)
            .into_iter()
            .map(|(family, glyph)| if glyph == 0 { "missing".into() } else { family })
            .collect();
    families.dedup();
    families
}

// Every text here draws from one font in the regular, the italic, and the
// semibold face.
#[test]
fn each_text_draws_from_the_font_of_its_script_in_every_face() {
    let cases = [
        ("Nosferatu", font::FAMILY),
        ("Носферату", font::FAMILY),
        ("東京物語", JAPANESE),
        ("あア", JAPANESE),
        ("기생충", KOREAN),
        ("रामायण", "Noto Sans Devanagari"),
        ("ᠮ", "Noto Sans Mongolian"),
        // The Mongolian font has the brackets too, and they are of no script.
        ("「", JAPANESE),
        ("、", JAPANESE),
        ("✓", "Noto Sans Symbols 2"),
        ("😀", EMOJI),
        // Noto Sans Symbols 2 has this one as an outline.
        ("🎬", EMOJI),
    ];
    let faces = [font::REGULAR, font::ITALIC, font::SEMIBOLD];

    for (content, family) in cases {
        for face in faces {
            assert_eq!(
                families(content, &to_attributes(face)),
                [family],
                "{content} in {face:?}"
            );
        }
    }
}

// Unifont has र, 東, and ✓ as well, and the other fonts do not have ⿰.
#[test]
fn unifont_draws_only_what_no_other_font_has() {
    for face in [font::REGULAR, font::ITALIC, font::SEMIBOLD] {
        let attributes = to_attributes(face);

        assert_eq!(families("⿰", &attributes), [LAST_RESORT], "{face:?}");
        assert!(!families("र東✓", &attributes).contains(&LAST_RESORT.to_string()));
    }
}

// 直 and 骨 have one code point each and two drawings. The Chinese font has
// both characters, so this fails if it comes first.
#[test]
fn a_han_character_draws_in_its_japanese_form() {
    for face in [font::REGULAR, font::ITALIC, font::SEMIBOLD] {
        assert_eq!(families("直骨", &to_attributes(face)), [JAPANESE]);
    }
}

// The brand has no bold and no oblique face, and the shaper panics when it
// finds no face at all.
#[test]
fn a_face_that_the_brand_does_not_have_draws_in_one_that_it_has() {
    let brand = to_attributes(font::REGULAR);

    assert_eq!(
        families("The General", &brand.clone().weight(Weight::BOLD)),
        [font::FAMILY]
    );
    assert_eq!(
        families("The General", &brand.style(Style::Oblique)),
        [font::FAMILY]
    );
}

// The default font of iced names a family that the images do not have.
#[test]
fn text_in_a_family_that_is_not_installed_draws_in_the_brands_font() {
    assert_eq!(families("The General", &Attrs::new()), [font::FAMILY]);
}

// A distribution's package of Noto Sans can be older than the embedded
// files, with other widths and another line box.
#[test]
fn an_installed_copy_of_the_brands_font_does_not_replace_the_embedded_one() {
    let mut installed = Database::new();
    installed
        .load_font_file(concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../fonts/NotoSans-Regular.ttf"
        ))
        .expect("the file of the regular face");
    installed.load_font_data(font::REGULAR_TTF.to_vec());

    let fonts = font::with_fallback(installed);

    let sources: Vec<bool> = fonts
        .db()
        .faces()
        .map(|face| matches!(face.source, Source::Binary(_)))
        .collect();
    assert_eq!(sources, [true]);
}
