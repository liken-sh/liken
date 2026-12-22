//! The values that more than one screen draws with.

use iced_widget::core::{Color, Point, Rectangle, Size};
use liken_iced::palette;
use liken_iced::screen::*;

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

#[test]
fn the_type_sizes_fill_the_line_boxes_of_the_players_display() {
    assert_eq!(LABEL, type_size(40.0).round());
    assert_eq!(SMALL, type_size(SMALL_BOX).round());
    assert_eq!(TINY, type_size(28.0).round());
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
