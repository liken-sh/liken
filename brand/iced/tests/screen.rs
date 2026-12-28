//! The values that more than one screen draws with.

use iced_widget::core::{Color, Point, Rectangle, Size};
use iced_widget::graphics::text::cosmic_text::skrifa::FontRef;
use iced_widget::graphics::text::cosmic_text::skrifa::raw::TableProvider;
use liken_iced::screen::*;
use liken_iced::{font, palette};

#[test]
fn the_canvas_is_1080_high_and_as_wide_as_the_surface_makes_it() {
    let cases = [
        ((1920, 1080), 1920.0),
        ((3840, 2160), 1920.0),
        ((2560, 1080), 2560.0),
        ((1280, 400), 3456.0),
        // A surface has no size until the compositor gives it one.
        ((0, 1080), 1920.0),
        ((1920, 0), 1920.0),
    ];
    for (surface, width) in cases {
        assert_eq!(canvas_width(surface), width, "{surface:?}");
    }
}

#[test]
fn a_type_size_and_its_line_box_convert_to_each_other() {
    assert!((type_size(line_box(SMALL)) - SMALL).abs() < 0.001);
}

// libass measures the box of a line from the same three numbers.
#[test]
fn the_line_box_is_the_one_that_each_font_file_states() {
    for file in [font::REGULAR_TTF, font::ITALIC_TTF, font::SEMIBOLD_TTF] {
        let face = FontRef::new(file).expect("the embedded font file");
        let os2 = face.os2().expect("the OS/2 table");
        let em = face.head().expect("the head table").units_per_em();
        let height = os2.us_win_ascent() + os2.us_win_descent();

        assert_eq!(FACE_METRIC, f32::from(height) / f32::from(em));
    }
}

#[test]
fn the_colors_come_from_the_palette() {
    assert_eq!(text(), palette::dark().ink);
    assert_eq!(muted(), palette::dark().ink_muted);
    assert_eq!(fill(), palette::dark().link);
    assert_eq!(track(), palette::light().link);
}

#[test]
fn a_bars_fill_is_brighter_than_its_track() {
    assert!(fill().relative_luminance() > track().relative_luminance());
}

#[test]
fn fading_changes_the_opacity_and_keeps_the_color() {
    assert_eq!(
        faded(Color::WHITE, 0.5),
        Color::from_rgba(1.0, 1.0, 1.0, 0.5)
    );
}

#[test]
fn a_radius_is_capped_at_half_the_shape() {
    let bar = Rectangle::new(Point::new(10.0, 20.0), Size::new(4.0, 12.0));
    let drawn = |radius| format!("{:?}", rounded(bar, radius));

    assert_eq!(drawn(3.0), drawn(2.0));
    assert_ne!(drawn(2.0), drawn(1.0));
}
