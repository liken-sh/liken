//! The caps of keys, and the badges of a row that somebody muted or soloed.
use iced_widget::canvas::{LineCap, LineJoin, Path, Stroke};
use iced_winit::core::{Color, Point, Rectangle};

use super::{
    Canvas, Sheet,
    pen::{self, Side::*},
};
use crate::look::{self, mix, muted, text};

/// A name of the live view and one of a song are larger than this. The names of rows
/// that are low aren't.
const MAIN: f32 = 32.;
const LOW: f32 = 26.;

/// The names of the live view are larger than this when its rows are high.
const LARGE: f32 = 34.;

/// The cap at the left end of a row, for a text of this size.
fn small(size: f32) -> f32 {
    match size {
        _ if size > MAIN => 26.,
        _ if size > LOW => 25.6,
        _ => 20.8,
    }
}

/// How far the caps push the names of the rows to the right.
pub fn indent(size: f32) -> f32 {
    if size > MAIN { 48. } else { 40. }
}

/// The key that `⇧1` means together with shift.
fn shifted(key: &str) -> Option<&str> {
    key.strip_prefix('⇧')
}

/// A key as its cap has it.
fn printed(key: &str) -> String {
    if key.chars().count() == 1 {
        key.to_uppercase()
    } else {
        key.into()
    }
}

/// Which way an arrow key points.
fn direction(key: &str) -> Option<(f32, f32)> {
    Some(match key {
        "←" => (-1., 0.),
        "→" => (1., 0.),
        "↑" => (0., -1.),
        "↓" => (0., 1.),
        _ => return None,
    })
}

/// The space between two caps.
const APART: f32 = 6.;

/// The width of one key of a hint, in a text of this size.
fn wide(key: &str, size: f32) -> f32 {
    if key == "–" {
        return pen::width(key, size);
    }
    if direction(key).is_some() {
        return 1.42 * size;
    }
    if let Some(key) = shifted(key) {
        return pen::width(&printed(key), size) + 1.7 * size;
    }
    (pen::width(&printed(key), size) + 0.88 * size).max(1.42 * size)
}

/// The width of a key without a cap.
pub fn bare(key: &str, size: f32) -> f32 {
    if direction(key).is_some() {
        return 1.1 * size;
    }
    pen::width(&printed(key), size)
}

/// The width of the keys of a hint, such as `← →` or `1 – 4`.
pub fn width(keys: &str, size: f32) -> f32 {
    let widths = keys.split(' ').map(|key| wide(key, size) + APART);
    widths.sum::<f32>() - APART
}

/// The size of a badge's text beside a name of this size.
fn badge(size: f32) -> f32 {
    match size {
        _ if size > LARGE => 26.,
        _ if size > MAIN => 24.,
        _ if size > LOW => 21.,
        _ => 18.,
    }
}

/// The badges of a row. A row that has room for both has a column for each, so
/// that they are below each other on the page.
#[derive(Debug, Clone, Copy, PartialEq, Default)]
pub struct Badges {
    pub muted: bool,
    pub soloed: bool,
    /// The rows of the page can be soloed.
    pub solos: bool,
    /// The badges are single letters, as on a mixer. Two columns of rows have no
    /// room for a word beside a name.
    pub short: bool,
}

impl Badges {
    fn words(&self) -> [&'static str; 2] {
        if self.short {
            ["M", "S"]
        } else {
            ["mute", "solo"]
        }
    }

    /// The width of one badge. Both have the same.
    fn one(&self, size: f32) -> f32 {
        let size = badge(size);
        let widths = self.words().map(|word| pen::width(word, size));
        widths[0].max(widths[1]) + if self.short { 12. } else { 16. }
    }

    /// The room that they take at the right of a label, with the space before
    /// them.
    pub fn width(&self, size: f32) -> f32 {
        let one = self.one(size);
        match (self.muted, self.soloed) {
            (true, _) if self.solos => 2. * one + APART + 10.,
            (false, false) => 0.,
            _ => one + 10.,
        }
    }
}

impl Sheet<'_> {
    /// The digit of a row of the live view. It has no cap: every row has a digit, and
    /// a box around each of them would say nothing more.
    pub fn digit(&self, f: &mut Canvas, (x, base): (f32, f32), key: &str, name: f32, ink: Color) {
        let size = if name > LOW { 26. } else { 20. };
        let shift = shifted(key);
        if shift.is_some() {
            self.shift(f, (x + 5., base - 0.65 * size), 0.22 * size, ink);
        }
        let middle = x + if shift.is_some() { 0.8 * size } else { 12. };
        self.text(f, (middle, base), shift.unwrap_or(key), size, ink, Center);
    }

    /// The key of a row of a song, with its text on the line of the name. The ground
    /// is the one of the row.
    pub fn row_key(
        &self,
        f: &mut Canvas,
        (x, base): (f32, f32),
        key: &str,
        size: f32,
        (ink, ground): (Color, Color),
    ) {
        let size = small(size);
        let edge = mix(ink, ground, 0.55);
        self.little_key(f, (x, base), key, size, (ink, edge, ground));
    }

    /// Draws a key as small as the text beside it, and gives its width.
    pub fn little_key(
        &self,
        f: &mut Canvas,
        (x, base): (f32, f32),
        key: &str,
        size: f32,
        (ink, edge, ground): (Color, Color, Color),
    ) -> f32 {
        let u = self.layout.unit;
        let shift = shifted(key);
        let width = if shift.is_some() { 1.62 } else { 1.24 } * size;
        let shape = Rectangle {
            x: x * u,
            y: (base - 0.86 * size) * u,
            width: width * u,
            height: 1.12 * size * u,
        };
        self.cap(f, shape, (4., 1.5), edge, ground);
        let middle = match shift {
            Some(_) => {
                self.shift(f, (x + 0.5 * size, base - 0.62 * size), 0.27 * size, ink);
                1.16 * size
            }
            None => width / 2.,
        };
        let letter = printed(shift.unwrap_or(key));
        self.text(f, (x + middle, base), letter, 0.76 * size, ink, Center);
        width
    }

    /// The arrow of the shift key, as on the key itself.
    fn shift(&self, f: &mut Canvas, (x, y): (f32, f32), wide: f32, ink: Color) {
        let corners = [
            (0., 0.),
            (1., 1.),
            (0.45, 1.),
            (0.45, 2.),
            (-0.45, 2.),
            (-0.45, 1.),
            (-1., 1.),
        ];
        let corner = |(dx, dy): (f32, f32)| self.at(x + dx * wide, y + dy * wide);
        let path = Path::new(|path| {
            path.move_to(corner(corners[0]));
            for one in &corners[1..] {
                path.line_to(corner(*one));
            }
            path.close();
        });
        f.stroke(&path, self.pen(1.5, ink));
    }

    fn at(&self, x: f32, y: f32) -> Point {
        Point::new(x * self.layout.unit, y * self.layout.unit)
    }

    fn pen(&self, width: f32, color: Color) -> Stroke<'static> {
        Stroke::default()
            .with_color(color)
            .with_width((width * self.layout.unit).max(1.))
            .with_line_join(LineJoin::Round)
            .with_line_cap(LineCap::Round)
    }

    /// The keys of a hint, each with a cap of its own. Gives their right end.
    pub fn hint_keys(&self, f: &mut Canvas, (x, base): (f32, f32), keys: &str, size: f32) -> f32 {
        let u = self.layout.unit;
        let edge = mix(muted(), self.ground, 0.6);
        let mut x = x;
        for key in keys.split(' ') {
            let wide = wide(key, size);
            if key == "–" {
                self.text(f, (x, base), key, size, muted(), Left);
                x += wide + APART;
                continue;
            }
            let height = 1.42 * size;
            let shape = Rectangle {
                x: x * u,
                y: (base - 1.03 * size) * u,
                width: wide * u,
                height: height * u,
            };
            self.cap(f, shape, (6., 2.), edge, self.ground);
            let middle = x + wide / 2.;
            if let Some(way) = direction(key) {
                let center = (middle, base - 1.03 * size + height / 2.);
                self.arrow(f, center, way, 0.3 * size, text());
            } else if let Some(key) = shifted(key) {
                let top = (x + 0.8 * size, base - 0.7 * size);
                self.shift(f, top, 0.3 * size, text());
                self.text(
                    f,
                    (middle + 0.45 * size, base),
                    printed(key),
                    size,
                    text(),
                    Center,
                );
            } else {
                self.text(f, (middle, base), printed(key), size, text(), Center);
            }
            x += wide + APART;
        }
        x - APART
    }

    /// A key without a cap, on a square that is one itself.
    pub fn bare_key(
        &self,
        f: &mut Canvas,
        (x, base): (f32, f32),
        key: &str,
        size: f32,
        ink: Color,
    ) {
        if let Some(way) = direction(key) {
            let center = (x + bare(key, size) / 2., base - look::CAPITAL / 2. * size);
            return self.arrow(f, center, way, 0.4 * size, ink);
        }
        self.text(f, (x, base), printed(key), size, ink, Left);
    }

    fn arrow(
        &self,
        f: &mut Canvas,
        (x, y): (f32, f32),
        (dx, dy): (f32, f32),
        long: f32,
        ink: Color,
    ) {
        // Along the arrow, and across it.
        let point = |along: f32, across: f32| {
            self.at(
                x + (dx * along - dy * across) * long,
                y + (dy * along + dx * across) * long,
            )
        };
        let path = Path::new(|path| {
            path.move_to(point(-1., 0.));
            path.line_to(point(1., 0.));
            path.move_to(point(0.2, -0.75));
            path.line_to(point(1., 0.));
            path.line_to(point(0.2, 0.75));
        });
        f.stroke(&path, self.pen(2., ink));
    }

    /// Mute is dark with light letters and solo is light with dark ones. An
    /// outline would look like a key.
    pub fn badges(
        &self,
        f: &mut Canvas,
        (right, base): (f32, f32),
        badges: Badges,
        size: f32,
        ground: Color,
    ) {
        let (wide, small) = (badges.one(size), badge(size));
        let [mute, solo] = badges.words();
        let light = mix(text(), ground, 0.8);
        let u = self.layout.unit;
        let mut one = |right: f32, label: &str, (fill, ink): (Color, Color)| {
            let shape = Rectangle {
                x: (right - wide) * u,
                y: (base - 0.84 * small - 2.) * u,
                width: wide * u,
                height: (1.12 * small + 4.) * u,
            };
            f.fill(&look::rounded(shape, 4. * u), fill);
            self.text(f, (right - wide / 2., base), label, small, ink, Center);
        };
        if badges.soloed {
            one(right, solo, (light, ground));
        }
        if badges.muted {
            let beside = if badges.solos { wide + APART } else { 0. };
            let dark = mix(muted(), ground, 0.42);
            one(right - beside, mute, (dark, light));
        }
    }

    /// The band behind the lit row.
    pub fn band(&self, f: &mut Canvas, (left, right): (f32, f32), top: f32, height: f32) {
        let u = self.layout.unit;
        let shape = Rectangle {
            x: left * u,
            y: (top + 1.) * u,
            width: (right - left) * u,
            height: (height - 2.) * u,
        };
        f.fill(&look::rounded(shape, 6. * u), look::lit(self.ground));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_key_of_a_row_fits_before_the_name() {
        for size in [26., 29., 33.] {
            let wide = 1.62 * small(size);
            assert!(wide <= indent(size) + 2., "{wide} at {size}");
        }
    }

    #[test]
    fn a_letter_is_printed_as_on_its_key() {
        for (key, want) in [("m", "M"), ("/", "/"), ("enter", "enter"), ("−", "−")] {
            assert_eq!(printed(key), want);
        }
        assert_eq!(shifted("⇧4"), Some("4"));
        assert_eq!(shifted("4"), None);
    }

    #[test]
    fn two_badges_have_a_column_each() {
        liken_iced::font::load();
        let badges = |muted, soloed, solos| {
            let badges = Badges {
                muted,
                soloed,
                solos,
                short: false,
            };
            badges.width(29.)
        };
        assert_eq!(badges(false, false, true), 0.);
        assert_eq!(badges(true, false, true), badges(true, true, true));
        assert_eq!(badges(true, false, false), badges(false, true, true));
        assert!(badges(true, true, true) < 160.);
    }
}
