//! Shapes text of every script against the fonts that the images ship.
//!
//! `make test` skips this, because the fonts are a download of the `fonts`
//! component. Run it by hand with `make test-fonts`.

use std::collections::BTreeMap;
use std::env;
use std::path::PathBuf;

use iced_widget::core::Font;
use iced_widget::graphics::text::cosmic_text::skrifa::{FontRef, MetadataProvider};
use iced_widget::graphics::text::cosmic_text::{
    Buffer, FontSystem, Metrics, Shaping, fontdb::Database,
};
use iced_widget::graphics::text::to_attributes;
use liken_iced::font;
use unicode_script::UnicodeScript;

// The number of characters that stand for one script.
const SAMPLE: usize = 24;

// The scripts that no font of the fonts component has. Remove a script from this
// list when a release of the fonts adds it.
const IN_NO_FONT: [&str; 1] = ["Proto_Cuneiform"];

// Words whose letters join, reorder, or draw as one glyph, which a single
// character does not show.
const WORDS: [(&str, &str); 14] = [
    ("Arabic", "لا إله"),
    ("Bengali", "বাংলা ক্ষেত্র"),
    ("Devanagari", "रामायण क्षत्रिय"),
    ("Hebrew", "שָׁלוֹם"),
    ("Khmer", "ភាសាខ្មែរ"),
    ("Myanmar", "မြန်မာဘာသာ"),
    ("Sinhala", "ශ්‍රී ලංකා"),
    ("Tamil", "தமிழ்"),
    ("Thai", "ภาษาไทยน้ำ"),
    ("Tibetan", "བོད་སྐད"),
    ("Japanese", "「東京物語」、がぎぐ。"),
    ("Korean", "기생충 한국어"),
    ("a flag and a keycap", "🇯🇵 1\u{FE0F}\u{20E3}"),
    (
        "emoji of one person and more",
        "👩\u{200D}🚀 👨\u{200D}👩\u{200D}👧 👍🏽 ❤\u{FE0F}",
    ),
];

// The brand's three faces, and the fonts of the directory in FONTS.
fn database() -> Database {
    let directory = PathBuf::from(env::var("FONTS").expect("FONTS, the directory of the fonts"));
    let mut database = Database::new();
    database.load_fonts_dir(&directory);
    assert!(!database.is_empty(), "no font in {}", directory.display());

    for file in [font::REGULAR_TTF, font::ITALIC_TTF, font::SEMIBOLD_TTF] {
        database.load_font_data(file.to_vec());
    }
    database
}

// Whether a font other than Unifont has the character, for each character
// that any font has.
fn covered(database: &Database) -> BTreeMap<char, bool> {
    let mut covered = BTreeMap::new();
    for face in database.faces() {
        let good = !face.families[0].0.starts_with("Unifont");
        let characters: Vec<char> = database
            .with_face_data(face.id, |data, index| {
                let font = FontRef::from_index(data, index).expect("a font file");
                font.charmap()
                    .mappings()
                    .filter_map(|(code, _)| char::from_u32(code))
                    .collect()
            })
            .expect("the data of a face");
        for character in characters {
            *covered.entry(character).or_insert(false) |= good;
        }
    }
    covered
}

// The characters that some font has, by the name of their script, and an
// empty list for a script that no font has. Up to SAMPLE of each, evenly
// spaced through the script.
fn samples(covered: &BTreeMap<char, bool>) -> BTreeMap<&'static str, Vec<char>> {
    let mut scripts: BTreeMap<&str, Vec<char>> = BTreeMap::new();
    for character in ('\0'..=char::MAX).filter(|character| !character.is_control()) {
        let script = scripts.entry(character.script().full_name()).or_default();
        if covered.contains_key(&character) {
            script.push(character);
        }
    }
    for characters in scripts.values_mut() {
        let step = characters.len().div_ceil(SAMPLE).max(1);
        *characters = characters.iter().copied().step_by(step).collect();
    }
    scripts
}

// What draws the text: each family, with an empty box as "missing".
fn drawn_by(fonts: &mut FontSystem, text: &str, face: Font) -> Vec<String> {
    let mut buffer = Buffer::new(fonts, Metrics::new(20.0, 28.0));
    buffer.set_text(fonts, text, &to_attributes(face), Shaping::Advanced, None);
    buffer.shape_until_scroll(fonts, false);
    buffer
        .layout_runs()
        .flat_map(|run| run.glyphs)
        .map(|glyph| match glyph.glyph_id {
            0 => "missing".into(),
            _ => fonts.db().face(glyph.font_id).expect("a face").families[0]
                .0
                .clone(),
        })
        .collect()
}

// The fonts component has a second font of Arabic, with a shorter line box,
// for the player's subtitles. A screen sizes text by the em, so it draws all
// the Arabic of a line from one font, with its comma and its marks.
#[test]
#[ignore = "needs the fonts of the fonts component: make test-fonts"]
fn arabic_draws_from_its_first_font() {
    let mut fonts = font::with_fallback(database());

    for text in ["لا إله", "بَيْتٌ، بِئْرٌ؟", "سنة ٣٤"] {
        for face in [font::REGULAR, font::ITALIC, font::SEMIBOLD] {
            let families = drawn_by(&mut fonts, text, face);
            let others = families
                .iter()
                .any(|family| family != "Noto Sans Arabic" && family != font::FAMILY);
            assert!(!others, "{text} {face:?}: {families:?}");
        }
    }
}

#[test]
#[ignore = "needs the fonts of the fonts component: make test-fonts"]
fn every_script_draws_in_every_face_with_unifont_last() {
    let database = database();
    let covered = covered(&database);
    let samples = samples(&covered);
    let mut fonts = font::with_fallback(database);

    let without: Vec<&str> = samples
        .iter()
        .filter(|(_, characters)| characters.is_empty())
        .map(|(script, _)| *script)
        .collect();
    assert_eq!(without, IN_NO_FONT);

    let characters = samples
        .into_iter()
        .flat_map(|(script, characters)| characters.into_iter().map(move |one| (script, one)))
        .map(|(script, one)| (script, one.to_string()));
    let words = WORDS.iter().map(|(name, words)| (*name, words.to_string()));

    let mut faults: BTreeMap<&str, Vec<String>> = BTreeMap::new();
    for (name, text) in characters.chain(words) {
        // Whether Unifont is the only font that can draw a part of the text.
        let last_resort = text.chars().any(|one| covered.get(&one) == Some(&false));
        for face in [font::REGULAR, font::ITALIC, font::SEMIBOLD] {
            let families = drawn_by(&mut fonts, &text, face);
            let missing = families.iter().any(|family| family == "missing");
            let early = families.iter().any(|family| family.starts_with("Unifont"));
            if missing || (early && !last_resort) {
                faults.entry(name).or_default().push(format!(
                    "{} {:?} {:?}: {families:?}",
                    text.escape_unicode(),
                    face.weight,
                    face.style
                ));
            }
        }
    }

    assert!(faults.is_empty(), "{faults:#?}");
}
