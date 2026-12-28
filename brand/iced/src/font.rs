//! The brand's font family, Source Sans 3, embedded in the binary as an
//! upright face, an italic face, and a semibold upright face. A program
//! loads them into the shared font system of `iced` and does not depend on
//! the fonts installed on the machine, so every `liken` display draws the
//! same typeface.

use std::borrow::Cow;

use iced_widget::core::Font;
use iced_widget::core::font::{Style, Weight};
use iced_widget::graphics::text::font_system;

/// The name of the font family that the `liken` look uses.
pub const FAMILY: &str = "Source Sans 3";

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

/// The font file of the upright face, from the 3.052 release.
pub const REGULAR_OTF: &[u8] = include_bytes!("../../fonts/SourceSans3-Regular.otf").as_slice();

/// The font file of the italic face, from the 3.052 release.
pub const ITALIC_OTF: &[u8] = include_bytes!("../../fonts/SourceSans3-It.otf").as_slice();

/// The font file of the semibold upright face, from the 3.052 release.
pub const SEMIBOLD_OTF: &[u8] = include_bytes!("../../fonts/SourceSans3-Semibold.otf").as_slice();

/// Loads the three faces into the font system that every `iced` renderer in the
/// process shares. Call it before any text is shaped. A second call loads
/// nothing, because `iced` skips a borrowed slice whose address it has
/// already loaded.
pub fn load() {
    let mut fonts = font_system()
        .write()
        .expect("locking the shared font system for writing");

    fonts.load_font(Cow::Borrowed(REGULAR_OTF));
    fonts.load_font(Cow::Borrowed(ITALIC_OTF));
    fonts.load_font(Cow::Borrowed(SEMIBOLD_OTF));
}
