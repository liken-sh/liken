// The draw of the career axis: the line, the ticks and their years, the
// words at the left end and at a death, the bars of running series, the
// marks of the credits, the bright part of the line, and the label over
// the focused year. The draw makes no decision of its own: `Axis` decides
// what the axis holds, and `place` where it goes.

use std::f32::consts::PI;

use iced_wgpu::Renderer;
use iced_widget::canvas::{Frame, Path, Stroke, path::Arc};
use iced_winit::core::{Color, Point, Radians, Rectangle};

use super::place::DOT;
use super::{Axis, Mode, Start};
use crate::look::{self, Ink, Typeface};
use crate::screens::person::credit::{Credit, Seen};
use crate::views::{area, extent, pixels, text};

// The width of the ring of a credit nobody at the screen has seen. It is
// opaque and wide enough to read from a couch three meters away.
const RING: f32 = 2.5;

// The width of a bar's frame.
const FRAME: f32 = 2.0;

// How many steps the faded start of the line takes from clear to its
// full ink. The line is one pixel tall, so steps this short read as one
// fade.
const FADE_STEPS: usize = 24;

/// One frame's axis: the axis, the credits its years index into, where
/// the line is, the bright part of the line as this second draws it, the
/// label over the focused year with the `x` of its center, while the axis
/// holds focus, the credit whose poster holds focus, while one does, and
/// the year that holds focus, while the axis does.
pub struct Drawn<'a> {
    pub axis: &'a Axis,
    pub credits: &'a [Credit],
    pub line: Rectangle,
    pub window: Option<(f32, f32)>,
    pub label: Option<(String, f32)>,
    pub accented: Option<usize>,
    pub focused: Option<usize>,
}

/// Draw the axis.
pub fn draw(frame: &mut Frame<Renderer>, drawn: &Drawn) {
    let (axis, line) = (drawn.axis, drawn.line);
    lined(frame, axis, line);
    ticked(frame, axis, line);
    for from in &axis.runs {
        let run = axis.run(line, *from);
        pixels::fill(frame, pixels::level(run), look::axis_run());
    }
    if let Some((left, right)) = drawn.window {
        let window = area(left, line.y - 1.0, right - left, super::place::WINDOW);
        pixels::fill(frame, pixels::level(window), look::axis_window());
    }
    match axis.mode {
        Mode::Dots => dotted(frame, drawn),
        Mode::Bars => barred(frame, axis, line),
    }
    // In the bar mode a year's bar holds many credits, so the focused
    // poster's year takes a short stroke of the accent under its bar, and
    // the bar keeps the inks that say what was seen.
    if let Some(year) = drawn
        .accented
        .filter(|_| axis.mode == Mode::Bars)
        .and_then(|credit| axis.year_of(credit))
    {
        let mark = axis.bar_mark(line, year);
        pixels::fill(frame, pixels::level(mark), Ink::black().accent);
    }
    if let Some((words, middle)) = &drawn.label {
        let width = text::measured(words, Typeface::regular(look::CAPTION));
        let band = axis.label_band(line, *middle, width);
        text::shown(frame, words, band, look::CAPTION, Ink::black().text);
    }
}

// The line: faded in from clear where the axis does not start at a birth,
// at full ink through the life, and dimmer after a death inside the span.
fn lined(frame: &mut Frame<Renderer>, axis: &Axis, line: Rectangle) {
    let right = line.x + line.width;
    let died = axis
        .death
        .as_ref()
        .map(|(year, _)| axis.middle(line, *year))
        .unwrap_or(right);
    let solid = match axis.left {
        Start::Born => line.x,
        Start::Faded { .. } => {
            let faded = axis.x(line, axis.first as f32).min(died);
            let step = (faded - line.x) / FADE_STEPS as f32;
            for index in 0..FADE_STEPS {
                let share = (index as f32 + 0.5) / FADE_STEPS as f32;
                let ink = Color {
                    a: look::axis_line().a * share,
                    ..look::axis_line()
                };
                rule(frame, line.x + index as f32 * step, step, line.y, ink);
            }
            faded
        }
    };
    rule(frame, solid, died - solid, line.y, look::axis_line());
    rule(frame, died, right - died, line.y, look::axis_after_death());
}

// One stretch of the line.
fn rule(frame: &mut Frame<Renderer>, x: f32, width: f32, y: f32, ink: Color) {
    if width > 0.0 {
        pixels::fill(frame, pixels::level(area(x, y, width, 1.0)), ink);
    }
}

// The decade ticks and their years, the death's tick and its words, and
// the words at the left end. A decade's year whose words would run into
// the death's is left out, because the death is the rarer fact.
fn ticked(frame: &mut Frame<Renderer>, axis: &Axis, line: Rectangle) {
    let under = Axis::tick_labels(line);
    let death = axis.death.as_ref().map(|(year, words)| {
        let tick = axis.death_tick(line, *year);
        pixels::fill(frame, pixels::upright(tick), look::death_tick());
        let width = text::measured(words, Typeface::regular(look::FACE));
        let band = Axis::centered(line, tick.x, under, width, look::FACE);
        italic(frame, words, band);
        band
    });
    for year in axis.ticks() {
        let tick = axis.tick(line, year);
        pixels::fill(frame, pixels::upright(tick), look::axis_tick());
        let words = year.to_string();
        let width = text::measured(&words, Typeface::regular(look::FACE));
        let band = Axis::centered(line, tick.x, under, width, look::FACE);
        if death.is_some_and(|death| overlap(death, band)) {
            continue;
        }
        text::shown(frame, &words, band, look::FACE, Ink::black().faint);
    }
    let left = match &axis.left {
        Start::Born => Some("born"),
        Start::Faded { died } => died.as_deref(),
    };
    if let Some(words) = left {
        let width = text::measured(words, Typeface::regular(look::FACE));
        italic(
            frame,
            words,
            area(
                line.x,
                Axis::left_words(line),
                width,
                text::height(1, look::FACE),
            ),
        );
    }
}

// Whether two bands of words overlap along the line.
fn overlap(one: Rectangle, other: Rectangle) -> bool {
    one.x < other.x + other.width && other.x < one.x + one.width
}

// Words of the axis in the italic face: the left end's and a death's.
fn italic(frame: &mut Frame<Renderer>, words: &str, band: Rectangle) {
    text::faced(
        frame,
        words,
        band,
        Typeface::italic(look::FACE),
        Ink::black().faint.color,
    );
}

// One dot for each credit, stacked by year from the line up. The dot of
// the credit whose poster holds focus draws in the accent, and the dots of
// the year that holds focus draw bright over the underline.
fn dotted(frame: &mut Frame<Renderer>, drawn: &Drawn) {
    let (axis, line) = (drawn.axis, drawn.line);
    for (at, year) in axis.years.iter().enumerate() {
        for (stacked, index) in year.credits.iter().enumerate() {
            let center = axis.dot(line, year.year, stacked);
            let tone = match (drawn.accented == Some(*index), drawn.focused == Some(at)) {
                (true, _) => Tone::Accented,
                (false, true) => Tone::Focused,
                (false, false) => Tone::Plain,
            };
            dot(frame, center, Inks::of(drawn.credits[*index].seen, tone));
        }
    }
}

/// How one dot stands out: not at all, as a dot of the year that holds
/// focus, or as the dot of the poster that holds focus.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Tone {
    Plain,
    Focused,
    Accented,
}

/// The inks of one credit's dot. An open ring is a credit nobody has
/// seen, the ring with its left half filled is one that some of the
/// people at the screen have seen, and a full disc is one that all of them
/// have. The difference is a shape and not a color, so it reads for a
/// person who cannot tell the inks apart. The dot of the poster that holds
/// focus keeps its shape and draws it in the accent, so the axis shows
/// where the poster is in the career and what was seen of it. The dots of
/// the year that holds focus keep their shapes and draw their rings as
/// bright as their fills, so the year reads apart from the years beside
/// it without a box around it.
#[derive(Debug, Clone, Copy, PartialEq)]
struct Inks {
    ring: Option<Color>,
    half: Option<Color>,
    disc: Option<Color>,
}

impl Inks {
    fn of(seen: Seen, tone: Tone) -> Self {
        let ink = Ink::black();
        let (bright, ring) = match tone {
            Tone::Accented => (ink.accent, ink.accent),
            Tone::Focused => (ink.text.color, ink.text.color),
            Tone::Plain => (ink.text.color, ink.muted.color),
        };
        match seen {
            Seen::Everyone => Self {
                ring: None,
                half: None,
                disc: Some(bright),
            },
            Seen::Some => Self {
                ring: Some(ring),
                half: Some(bright),
                disc: None,
            },
            Seen::Nobody => Self {
                ring: Some(ring),
                half: None,
                disc: None,
            },
        }
    }
}

// One dot in its inks. A ring fills with the ground first, so a series'
// bar under it does not show through.
fn dot(frame: &mut Frame<Renderer>, center: Point, inks: Inks) {
    let radius = DOT / 2.0;
    let disc = Path::circle(center, radius);
    if let Some(ink) = inks.disc {
        frame.fill(&disc, ink);
        return;
    }
    frame.fill(&disc, look::BACKGROUND);
    if let Some(ink) = inks.half {
        let half = Path::new(|path| {
            path.move_to(Point::new(center.x, center.y + radius));
            path.arc(Arc {
                center,
                radius,
                start_angle: Radians(PI / 2.0),
                end_angle: Radians(3.0 * PI / 2.0),
            });
            path.close();
        });
        frame.fill(&half, ink);
    }
    if let Some(ink) = inks.ring {
        frame.stroke(
            &Path::circle(center, radius - RING / 2.0),
            Stroke::default().with_color(ink).with_width(RING),
        );
    }
}

// One bar for each year on one scale: a frame for every credit of the
// year, filled at the bottom for what everyone has seen and lighter over
// that for what some have seen.
fn barred(frame: &mut Frame<Renderer>, axis: &Axis, line: Rectangle) {
    for index in 0..axis.years.len() {
        let [outline, everyone, some] = axis.bar(line, index);
        frame.fill_rectangle(
            everyone.position(),
            extent(everyone),
            Ink::black().text.color,
        );
        frame.fill_rectangle(some.position(), extent(some), look::seen_by_some());
        let inset = area(
            outline.x + FRAME / 2.0,
            outline.y + FRAME / 2.0,
            outline.width - FRAME,
            outline.height - FRAME,
        );
        pixels::outline(frame, inset, FRAME, look::bar_frame());
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // The marks one dot draws: whether it has a ring, a left half, or a
    // full disc. The shape says the seen state, so the accent never
    // changes it.
    fn shape(inks: Inks) -> (bool, bool, bool) {
        (
            inks.ring.is_some(),
            inks.half.is_some(),
            inks.disc.is_some(),
        )
    }

    #[test]
    fn an_accented_dot_keeps_its_shape_and_takes_the_accent() {
        let cases = [
            (Seen::Nobody, (true, false, false)),
            (Seen::Some, (true, true, false)),
            (Seen::Everyone, (false, false, true)),
        ];
        for (seen, held) in cases {
            let plain = Inks::of(seen, Tone::Plain);
            let accented = Inks::of(seen, Tone::Accented);
            assert_eq!(shape(plain), held, "{seen:?}");
            assert_eq!(shape(accented), held, "{seen:?}");
            let inks = [accented.ring, accented.half, accented.disc];
            assert!(
                inks.into_iter()
                    .flatten()
                    .all(|ink| ink == Ink::black().accent),
                "{seen:?}"
            );
            let inks = [plain.ring, plain.half, plain.disc];
            assert!(
                inks.into_iter()
                    .flatten()
                    .all(|ink| ink != Ink::black().accent),
                "{seen:?}"
            );
        }
    }

    // A dot of the focused year keeps its shape and draws its ring as
    // bright as its fill, in the text's ink and not the accent.
    #[test]
    fn a_dot_of_the_focused_year_keeps_its_shape_and_draws_bright() {
        let cases = [
            (Seen::Nobody, (true, false, false)),
            (Seen::Some, (true, true, false)),
            (Seen::Everyone, (false, false, true)),
        ];
        for (seen, held) in cases {
            let focused = Inks::of(seen, Tone::Focused);
            assert_eq!(shape(focused), held, "{seen:?}");
            let inks = [focused.ring, focused.half, focused.disc];
            assert!(
                inks.into_iter()
                    .flatten()
                    .all(|ink| ink == Ink::black().text.color),
                "{seen:?}"
            );
        }
        assert_eq!(
            Inks::of(Seen::Nobody, Tone::Plain).ring,
            Some(Ink::black().muted.color)
        );
    }

    #[test]
    fn two_bands_of_words_overlap_only_where_they_share_some_of_the_line() {
        let band = |x: f32| area(x, 0.0, 50.0, 20.0);
        assert!(overlap(band(0.0), band(40.0)));
        assert!(!overlap(band(0.0), band(60.0)));
        assert!(!overlap(band(60.0), band(0.0)));
    }
}
