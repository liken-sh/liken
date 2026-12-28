//! What `font::load` does to the font system that a whole process shares.
//!
//! This is the only test of its file, because it needs a process in which
//! nothing has called `load` yet.

use std::borrow::Cow;

use iced_widget::core::alignment::Vertical;
use iced_widget::core::text::{
    Alignment, Difference, LineHeight, Paragraph as _, Shaping, Text, Wrapping,
};
use iced_widget::core::{Font, Pixels, Size};
use iced_widget::graphics::text::{Paragraph, font_system};
use liken_iced::font;

fn text(font: Font) -> Text<&'static str, Font> {
    Text {
        content: "東京物語",
        bounds: Size::INFINITE,
        size: Pixels(25.0),
        line_height: LineHeight::default(),
        font,
        align_x: Alignment::Left,
        align_y: Vertical::Top,
        shaping: Shaping::Advanced,
        wrapping: Wrapping::None,
    }
}

fn with_no_content(font: Font) -> Text<(), Font> {
    text(font).with_content(())
}

fn missing(paragraph: &Paragraph) -> usize {
    paragraph
        .buffer()
        .layout_runs()
        .flat_map(|run| run.glyphs)
        .filter(|glyph| glyph.glyph_id == 0)
        .count()
}

fn faces() -> usize {
    font_system()
        .write()
        .expect("the shared font system")
        .raw()
        .db()
        .len()
}

fn version() -> iced_widget::graphics::text::Version {
    font_system()
        .read()
        .expect("the shared font system")
        .version()
}

#[test]
fn load_reshapes_the_text_from_before_it_and_a_second_load_changes_nothing() {
    font_system()
        .write()
        .expect("the shared font system")
        .load_font(Cow::Borrowed(include_bytes!(
            "fonts/NotoSansCJKjp-subset.otf"
        )));
    let before = Paragraph::with_text(text(font::ITALIC));
    assert_eq!(
        before.compare(with_no_content(font::ITALIC)),
        Difference::None
    );

    font::load();

    assert_eq!(
        before.compare(with_no_content(font::ITALIC)),
        Difference::Shape
    );
    let after = Paragraph::with_text(text(font::ITALIC));
    assert_eq!(missing(&after), 0);

    let loaded = (faces(), version());
    font::load();
    assert_eq!((faces(), version()), loaded);
    assert_eq!(
        after.compare(with_no_content(font::ITALIC)),
        Difference::None
    );
}
