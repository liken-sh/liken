//! Text on a canvas: measuring it, cutting it to a width, and drawing it.

use iced_wgpu::Renderer;
use iced_widget::canvas::{Frame, Text};
use iced_widget::graphics::text::Paragraph;
use iced_winit::core::alignment::Vertical;
use iced_winit::core::text::{self, Alignment, LineHeight, Paragraph as _, Shaping, Wrapping};
use iced_winit::core::{Color, Pixels, Point, Size};
use liken_iced::font;

use crate::look;

/// Shapes a text the way the canvas draws it, in lines of at most `width`.
fn shape(content: &str, size: f32, width: f32) -> Paragraph {
    Paragraph::with_text(text::Text {
        content,
        bounds: Size::new(width, f32::INFINITY),
        size: Pixels(size),
        line_height: LineHeight::Absolute(Pixels(look::leading(size))),
        font: font::REGULAR,
        align_x: Alignment::Left,
        align_y: Vertical::Top,
        shaping: Shaping::Advanced,
        wrapping: Wrapping::Word,
    })
}

/// The size of `content` when it is broken into lines of at most `width`.
pub fn measure(content: &str, size: f32, width: f32) -> Size {
    shape(content, size, width).min_bounds()
}

/// How far the baseline of the first line is below the top of a text. A
/// Japanese or a Korean font has it lower than the brand's, so a name in one
/// of them needs its own to be on one line with the text beside it.
pub fn baseline(content: &str, size: f32) -> f32 {
    let line = shape(content, size, f32::INFINITY);
    let first = line.buffer().layout_runs().next();
    first.map_or(size, |line| line.line_y)
}

/// The largest of these sizes at which `content` fits into `room`, or the
/// smallest when none does.
pub fn fit(content: &str, sizes: &[f32], room: Size) -> f32 {
    let smallest = sizes.last().copied().unwrap_or_default();
    sizes
        .iter()
        .find(|size| fits(content, **size, room))
        .copied()
        .unwrap_or(smallest)
}

fn fits(content: &str, size: f32, room: Size) -> bool {
    let needed = measure(content, size, room.width);
    needed.height <= room.height && needed.width <= room.width
}

/// As much of the start of `content` as fits into `room`, with an ellipsis
/// in place of the rest. A sentence has its most important part first.
pub fn start(content: &str, size: f32, room: Size) -> String {
    if content.is_empty() || fits(content, size, room) {
        return content.into();
    }
    let short = |end: usize| format!("{}…", content[..end].trim_end());
    let ends: Vec<usize> = content.char_indices().map(|(at, _)| at).collect();
    let fitting = ends.partition_point(|end| fits(&short(*end), size, room));
    short(ends[fitting.saturating_sub(1)])
}

/// `content` on one line of at most `width`, with an ellipsis in place of
/// what doesn't fit. It cuts the middle, because the names of tracks and
/// directories often differ only at the end.
pub fn cut(content: &str, size: f32, width: f32) -> String {
    let fits = |text: &str| measure(text, size, f32::INFINITY).width <= width;
    if fits(content) {
        return content.into();
    }
    let letters: Vec<char> = content.chars().collect();
    let shortened = |kept: usize| {
        let start: String = letters[..kept.div_ceil(2)].iter().collect();
        let end: String = letters[letters.len() - kept / 2..].iter().collect();
        format!("{start}…{end}")
    };
    let mut low = 0;
    let mut high = letters.len();
    while low + 1 < high {
        let mid = (low + high) / 2;
        if fits(&shortened(mid)) {
            low = mid;
        } else {
            high = mid;
        }
    }
    if low == 0 {
        String::new()
    } else {
        shortened(low)
    }
}

/// The edge of the text that its position gives.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Side {
    Left,
    Right,
    Center,
}

/// Draws text with its top at `at.y`, broken into lines of at most `width`.
pub fn write(
    frame: &mut Frame<Renderer>,
    content: impl Into<String>,
    at: Point,
    side: Side,
    size: f32,
    width: f32,
    color: Color,
) {
    let text = Text {
        content: content.into(),
        position: at,
        max_width: width,
        color,
        size: Pixels(size),
        line_height: LineHeight::Absolute(Pixels(look::leading(size))),
        font: font::REGULAR,
        align_x: match side {
            Side::Left => Alignment::Left,
            Side::Right => Alignment::Right,
            Side::Center => Alignment::Center,
        },
        align_y: Vertical::Top,
        shaping: Shaping::Advanced,
    };
    // Repeat the mask to strengthen thin strokes at a distance.
    // Leave translucent text alone during fades.
    if color.a == 1. {
        frame.fill_text(text.clone());
    }
    frame.fill_text(text);
}

pub fn width(text: &str, size: f32) -> f32 {
    measure(text, size, f32::INFINITY).width
}

/// The cursor of a name that somebody types.
const CURSOR: f32 = 3.;

/// The width with the spaces at the end, which `width` leaves out.
pub fn typed_width(text: &str, size: f32) -> f32 {
    width(&format!("{text}."), size) - width(".", size)
}

/// The end of a text, as much of it as fits.
fn tail(text: &str, size: f32, room: f32) -> &str {
    let starts = text.char_indices().map(|(at, _)| &text[at..]);
    starts
        .chain([""])
        .find(|text| typed_width(text, size) <= room)
        .unwrap_or_default()
}

impl super::Sheet<'_> {
    /// Draws one line of text with its baseline at `position.1`.
    pub fn text(
        &self,
        frame: &mut super::Canvas,
        position: (f32, f32),
        content: impl Into<String>,
        size: f32,
        color: Color,
        side: Side,
    ) {
        let u = self.layout.unit;
        let content = content.into();
        let top = position.1 * u - baseline(&content, size * u);
        write(
            frame,
            content,
            Point::new(position.0 * u, top),
            side,
            size * u,
            f32::INFINITY,
            color,
        );
    }

    pub fn name(
        &self,
        frame: &mut super::Canvas,
        position: (f32, f32),
        text: &str,
        size: f32,
        color: Color,
        room: f32,
    ) {
        self.name_from(frame, position, text, (24., size), color, room);
    }

    /// A name that somebody types, with a cursor after it. A long one loses its
    /// start, so that the last characters are in sight. Returns where it ends.
    pub fn typed(
        &self,
        frame: &mut super::Canvas,
        (x, base): (f32, f32),
        text: &str,
        size: f32,
        room: f32,
    ) -> f32 {
        let text = tail(text, size, room - CURSOR - 3.);
        let end = x + typed_width(text, size) + 3.;
        self.text(frame, (x, base), text, size, look::text(), Side::Left);
        self.cursor(frame, (end, base), size);
        end + CURSOR
    }

    pub fn cursor(&self, frame: &mut super::Canvas, (x, base): (f32, f32), size: f32) {
        let (top, height) = (base - 0.82 * size, 1.05 * size);
        self.rect(frame, x, top, CURSOR, height, look::text());
    }

    /// A name in the largest size that fits, from `least` on. Below that it
    /// loses its middle.
    pub fn name_from(
        &self,
        frame: &mut super::Canvas,
        position: (f32, f32),
        text: &str,
        (least, size): (f32, f32),
        color: Color,
        room: f32,
    ) {
        let wide = width(text, size);
        let size = if wide > room {
            (size * room / wide).floor().max(least).min(size)
        } else {
            size
        };
        let text = if wide > room {
            cut(text, size, room)
        } else {
            text.into()
        };
        self.text(frame, position, text, size, color, Side::Left);
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    use iced_widget::graphics::text::font_system;

    fn width(text: &str) -> f32 {
        measure(text, 20.0, f32::INFINITY).width
    }

    /// A line has the same space above and below its font. Of 1000, Noto Sans has 1069
    /// above the baseline and 293 below it, and the Japanese font has 1160 and 288.
    #[test]
    fn a_line_has_the_baseline_of_its_tallest_font() {
        let subset = include_bytes!("../../../../brand/iced/tests/fonts/NotoSansCJKjp-subset.otf");
        let mut fonts = font_system().write().unwrap();
        fonts.load_font(subset.as_slice().into());
        drop(fonts);
        font::load();
        let middle = |above: f32, below: f32| (look::leading(1.) + above - below) / 2.;
        let [latin, japanese] = [middle(1.069, 0.293), middle(1.16, 0.288)];
        let both = middle(1.16, 0.293);
        for (text, want) in [
            ("bass 8", latin),
            ("東京物語", japanese),
            ("東京物語 8", both),
        ] {
            for size in [20., 36., 218.] {
                let got = baseline(text, size) / size;
                assert!((got - want).abs() < 0.002, "{text}: {got} is not {want}");
            }
        }
    }

    #[test]
    fn a_text_that_fits_is_not_cut() {
        font::load();
        assert_eq!(cut("overhead-left", 20.0, 400.0), "overhead-left");
    }

    #[test]
    fn a_long_name_keeps_its_start_and_its_end() {
        font::load();
        let name = "second-guitar-amplifier-microphone-left";
        let short = cut(name, 20.0, 150.0);

        assert!(width(&short) <= 150.0, "{short:?} is wider than its room");
        assert!(short.starts_with("second"), "{short:?}");
        assert!(short.ends_with("left"), "{short:?}");
    }

    #[test]
    fn a_long_name_that_somebody_types_keeps_its_end() {
        font::load();
        let name = "second guitar amplifier, microphone at the left ";
        let end = tail(name, 20.0, 150.0);
        assert!(typed_width(end, 20.0) <= 150.0, "{end:?} is too wide");
        assert!(end.ends_with("left "), "{end:?}");
        assert_eq!(tail("lead", 20.0, 150.0), "lead");
        assert_eq!(tail("lead", 20.0, 1.0), "");
        assert!(typed_width("lead ", 20.0) > typed_width("lead", 20.0) + 3.);
    }

    #[test]
    fn a_text_with_no_room_is_empty() {
        font::load();
        assert_eq!(cut("vocal", 20.0, 1.0), "");
    }

    #[test]
    fn a_long_sentence_keeps_its_start() {
        font::load();
        let room = Size::new(400.0, 60.0);
        assert_eq!(start("Short", 20.0, room), "Short");

        let long = "The session é isn't saved yet. ".repeat(20);
        let short = start(&long, 20.0, room);
        assert!(fits(&short, 20.0, room), "{short:?} doesn't fit");
        assert!(short.starts_with("The session é isn't"), "{short:?}");
        assert!(short.ends_with('…'), "{short:?}");
        assert_eq!(start(&long, 20.0, Size::new(400.0, 1.0)), "…");
    }

    #[test]
    fn a_text_takes_the_largest_size_that_fits() {
        font::load();
        let room = Size::new(400.0, 60.0);
        assert_eq!(fit("Short", &[40.0, 20.0], room), 40.0);
        let long = "A message that needs more than one line at the larger size";
        assert_eq!(fit(long, &[40.0, 20.0], room), 20.0);
        assert_eq!(fit(&long.repeat(9), &[40.0, 20.0], room), 20.0);
    }
}
