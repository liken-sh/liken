//! What `font::load` does in a process that gave `iced` the font files
//! itself, as the `font` setting of an application does.
//!
//! This is the only test of its file, because it needs a process in which
//! nothing has called `load` yet.

use std::borrow::Cow;

use iced_widget::graphics::text::cosmic_text::{Style, fontdb};
use iced_widget::graphics::text::font_system;
use liken_iced::font;

#[test]
fn load_gives_the_order_of_the_fallback_after_iced_has_loaded_the_same_files() {
    let japanese = include_bytes!("fonts/NotoSansCJKjp-subset.otf").as_slice();
    for file in [
        font::REGULAR_TTF,
        font::ITALIC_TTF,
        font::SEMIBOLD_TTF,
        japanese,
    ] {
        font_system()
            .write()
            .expect("the shared font system")
            .load_font(Cow::Borrowed(file));
    }

    font::load();

    let mut fonts = font_system().write().expect("the shared font system");
    let italic = |face: &fontdb::FaceInfo| {
        face.families[0].0 == "Noto Sans CJK JP" && face.style == Style::Italic
    };
    assert!(fonts.raw().db().faces().any(italic));
}
