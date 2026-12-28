//! The brand's font family, Noto Sans, embedded in the binary as an upright
//! face, an italic face, and a semibold upright face, and the order of the
//! fonts that draw what it does not have.
//!
//! Noto Sans has the Latin, Greek, and Cyrillic scripts. The fonts of every
//! other script are files in the image of the program, from the `fonts`
//! component, because one copy of them is too large for each binary. The
//! shaper finds them among the installed fonts, and [`load`] tells it which
//! one to take for each script.

use std::borrow::Cow;
use std::collections::BTreeSet;
use std::mem;
use std::sync::Once;

use iced_widget::core::Font;
use iced_widget::core::font::{Style, Weight};
use iced_widget::graphics::text::cosmic_text::{self, Fallback, FontSystem};
use iced_widget::graphics::text::font_system;
use unicode_script::Script;

use cosmic_text::fontdb::{Database, FaceInfo, ID, Source};

/// The name of the font family that the `liken` look uses.
pub const FAMILY: &str = "Noto Sans";

/// The upright face, selected by family name.
pub const REGULAR: Font = Font::with_name(FAMILY);

/// The italic face.
pub const ITALIC: Font = Font {
    style: Style::Italic,
    ..Font::with_name(FAMILY)
};

/// The semibold upright face, for small dark text on a pale ground. The
/// renderer blends the edges of letters in linear light, which thins dark
/// strokes on a pale ground.
pub const SEMIBOLD: Font = Font {
    weight: Weight::Semibold,
    ..Font::with_name(FAMILY)
};

/// The width of an average character of English prose in the upright face, as
/// a share of the font size. A program that needs the width of a line before
/// it shapes one can estimate it from this. A line of wide letters is wider,
/// so a program that must not run out of room adds its own.
pub const ADVANCE: f32 = 0.47;

/// The width of an average character of English prose in the semibold face,
/// as a share of the font size.
pub const SEMIBOLD_ADVANCE: f32 = 0.49;

// The font files are statics, because `iced` tells by its address whether it
// has loaded a file, and each crate that reads a constant can get a copy at
// an address of its own.

/// The font file of the upright face, version 2.015.
pub static REGULAR_TTF: &[u8] = include_bytes!("../../fonts/NotoSans-Regular.ttf").as_slice();

/// The font file of the italic face, version 2.015.
pub static ITALIC_TTF: &[u8] = include_bytes!("../../fonts/NotoSans-Italic.ttf").as_slice();

/// The font file of the semibold upright face, version 2.015.
pub static SEMIBOLD_TTF: &[u8] = include_bytes!("../../fonts/NotoSans-SemiBold.ttf").as_slice();

/// Loads the three faces into the font system that every `iced` renderer in
/// the process shares, and gives that system the order of [`with_fallback`].
/// `iced` shapes any text from before the call again. A second call changes
/// nothing.
pub fn load() {
    static ORDERED: Once = Once::new();

    let mut fonts = font_system()
        .write()
        .expect("locking the shared font system for writing");

    // `iced` skips a borrowed file that it has already loaded. It shapes old
    // text again after it loads a font, so the new order below reaches that
    // text because these loads and the order share one lock.
    for file in [REGULAR_TTF, ITALIC_TTF, SEMIBOLD_TTF] {
        fonts.load_font(Cow::Borrowed(file));
    }

    // The fallback of a font system is set when it is built, so the system
    // is built again around the same database.
    ORDERED.call_once(|| {
        let empty = FontSystem::new_with_locale_and_db(LOCALE.into(), Database::new());
        let (_, database) = mem::replace(fonts.raw(), empty).into_locale_and_db();
        *fonts.raw() = with_fallback(database);
    });
}

// Chinese and Japanese share the code points of characters that they draw
// differently, and one line of text does not say which it is. These screens
// draw the Japanese form.
const LOCALE: &str = "ja";
const HAN: &str = "Noto Sans CJK JP";

const HANGUL: &str = "Noto Sans CJK KR";

/// Builds a font system that draws in the brand's faces, and draws a
/// character that they do not have in the first of these fonts that has it:
///
/// 1. the Noto family of the character's script
/// 2. the families of [`EARLY`], in their order
/// 3. the other Noto families, by name
/// 4. any other installed family, by name
/// 5. GNU Unifont, a bitmap font that has nearly every script
///
/// `database` holds the three embedded faces and the installed fonts. A
/// test gives one that has only its own fonts. [`load`] gives the one of
/// the shared font system. The names of the families stay in memory for the
/// life of the process, because the shaper takes only static strings, so
/// build one system and keep it.
pub fn with_fallback(mut database: Database) -> FontSystem {
    remove_installed_brand(&mut database);
    offer_in_every_face(&mut database);
    let order = Order::new(&database);
    FontSystem::new_with_locale_and_db_and_fallback(LOCALE.into(), database, order)
}

// Removes every copy of the brand's family that came from a file, because the
// shaper takes the first of two equal faces. An installed copy can be of
// another version, with other widths and another line box.
fn remove_installed_brand(database: &mut Database) {
    let installed: Vec<ID> = database
        .faces()
        .filter(|face| family(face) == FAMILY && !matches!(face.source, Source::Binary(_)))
        .map(|face| face.id)
        .collect();
    for id in installed {
        database.remove_face(id);
    }
}

// Offers each upright regular face as an italic one and as a semibold one
// too. The shaper only falls back to a face of the style and the weight of
// the text, and most scripts have neither. The text draws upright and
// regular. A face shares the file of the one it copies.
//
// The brand's family has its own italic and semibold.
fn offer_in_every_face(database: &mut Database) {
    let upright: Vec<FaceInfo> = database
        .faces()
        .filter(|face| face.style == cosmic_text::Style::Normal)
        .filter(|face| face.weight == cosmic_text::Weight::NORMAL)
        .filter(|face| family(face) != FAMILY)
        .cloned()
        .collect();
    for face in upright {
        database.push_face_info(FaceInfo {
            style: cosmic_text::Style::Italic,
            ..face.clone()
        });
        database.push_face_info(FaceInfo {
            weight: cosmic_text::Weight::SEMIBOLD,
            ..face
        });
    }
}

// The name of a face's family in English, which fontdb puts first.
fn family(face: &FaceInfo) -> &str {
    face.families.first().map_or("", |(name, _)| name)
}

/// The families that come before the other Noto families, for a character of
/// no script, such as a bracket, an arrow, or an emoji.
///
/// Many fonts have the brackets and the comma of Japanese, and the first of
/// them by name is a Mongolian one. Noto Sans Symbols 2 has an outline of
/// some emoji and not of others, so the emoji come before it. The brand's
/// own family is first for text that asks for a family that is not
/// installed.
const EARLY: [&str; 6] = [
    FAMILY,
    HAN,
    "Noto Color Emoji",
    "Noto Sans Symbols",
    "Noto Sans Symbols 2",
    "Noto Sans Math",
];

// The order of the installed families, by name. The shaper tries every
// family of `order`, so its own search of the installed fonts, in the order
// of their files, has nothing left to find.
struct Order {
    order: Vec<&'static str>,
    // Every family but the brand's, to keep the shaper's own search to the
    // brand. That search draws text in a weight that no face has, such as
    // bold, and the shaper panics when it finds nothing.
    listed: Vec<&'static str>,
}

impl Order {
    fn new(database: &Database) -> Self {
        let names: BTreeSet<&str> = database.faces().map(family).collect();
        let mut order: Vec<&'static str> = names
            .into_iter()
            .map(|name| &*String::from(name).leak())
            .collect();
        // The sort is stable, so the families of one rank stay in the order
        // of their names.
        order.sort_by_key(|name| rank(name));

        let listed = order
            .iter()
            .copied()
            .filter(|name| *name != FAMILY)
            .collect();
        Self { order, listed }
    }
}

// The place of a family in the order. A lower one comes first.
fn rank(name: &str) -> usize {
    let last = EARLY.len();
    match EARLY.iter().position(|early| *early == name) {
        Some(place) => place,
        None if name.starts_with("Unifont") => last + 2,
        None if name.starts_with("Noto ") => last,
        None => last + 1,
    }
}

impl Fallback for Order {
    fn common_fallback(&self) -> &[&'static str] {
        &self.order
    }

    fn forbidden_fallback(&self) -> &[&'static str] {
        &self.listed
    }

    fn script_fallback(&self, script: Script, _locale: &str) -> &[&'static str] {
        match script {
            Script::Han | Script::Hiragana | Script::Katakana | Script::Bopomofo => &[HAN],
            Script::Hangul => &[HANGUL],
            _ => self
                .order
                .iter()
                .position(|name| is_family_of(name, script))
                .map_or(&[], |place| &self.order[place..=place]),
        }
    }
}

// Whether a Noto family is named for the script, as `Noto Sans Old Turkic`
// is for `Old_Turkic`. The two differ in spaces and in case for some
// scripts, such as `Noto Sans NKo` and `Nko`. A script with a sans family
// and a serif one takes the sans, which sorts first.
fn is_family_of(name: &str, script: Script) -> bool {
    let plain = |name: &str| name.replace([' ', '_'], "").to_lowercase();
    ["Noto Sans ", "Noto Serif "]
        .iter()
        .filter_map(|prefix| name.strip_prefix(prefix))
        .any(|named| plain(named) == plain(script.full_name()))
}
