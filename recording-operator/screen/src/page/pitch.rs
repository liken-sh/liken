//! The pitch of an input above its sound. Each note runs along a middle
//! line, which is that note in tune, so a few cents are visible although a
//! melody spans octaves. The names say which note it is.
use iced_widget::canvas::{Path, path::Builder};
use iced_winit::core::{Color, Rectangle};

use super::{
    Canvas, Sheet, note,
    pen::{self, Side::*},
    rows::{self, Place, Row},
};
use crate::{
    history::{IN_TUNE, Note, Pitch, Reading},
    look::{self, mix, muted},
    score::View,
    studio::Status,
};

/// The left edge of the trace. The reading is at its left, in the column
/// that has the whole session for the sound. The overview has no pitch.
const LEFT: f32 = 836.;
const READING: f32 = 352.;

/// The cents that have a line and a number.
const MARKS: [f64; 6] = [50., 20., 10., -10., -20., -50.];

/// The parts of one staff.
#[derive(Clone, Copy)]
struct Scale {
    middle: f32,
    /// The height of 50 cents.
    half: f32,
    /// The baseline and the size of the names of the notes.
    names: (f32, f32),
}

impl Scale {
    fn of(y: f32, height: f32) -> Self {
        let size = if height < 110. { 22. } else { 26. };
        let head = size + 6.;
        let half = (height - head) / 2.;
        Self {
            middle: y + head + half,
            half,
            names: (y + size * 0.8, size),
        }
    }

    /// The last few cents are the ones that a player works on, so they get
    /// more of the height. This is linear near 0 and then logarithmic.
    fn y(&self, cents: f64) -> f32 {
        let along = (cents.clamp(-55., 55.) / 10.).asinh() / 5f64.asinh();
        self.middle - self.half * along as f32
    }
}

/// The number of a reading, with its sign.
fn signed(cents: f64) -> String {
    match cents.round() as i32 {
        0 => "0".into(),
        n if n < 0 => format!("−{}", -n),
        n => format!("+{n}"),
    }
}

fn word(cents: f64, in_tune: bool) -> &'static str {
    match () {
        () if in_tune => "in tune",
        () if cents < 0. => "flat",
        () => "sharp",
    }
}

/// How much of its ink a reading has. It dims when its note is over, and
/// goes at the end of its time.
fn strength(quiet: f64) -> f32 {
    let step = |from: f64| ((quiet - from) / 0.4).clamp(0., 1.) as f32;
    1. - 0.5 * step(0.) - 0.5 * step(7.6)
}

/// Goes on through the places of a trace as a Catmull-Rom curve. A vibrato
/// has fewer than four values in each turn, and straight lines between them
/// would look like a fault.
fn through(path: &mut Builder, trace: &[(f32, f32)], view: View) {
    let at = |i: usize| trace[i.min(trace.len() - 1)];
    for i in 0..trace.len() - 1 {
        let [(ax, ay), (bx, by), (cx, cy), (dx, dy)] =
            [at(i.saturating_sub(1)), at(i), at(i + 1), at(i + 2)];
        path.bezier_curve_to(
            view.point(bx + (cx - ax) / 6., by + (cy - ay) / 6.),
            view.point(cx - (dx - bx) / 6., cy - (dy - by) / 6.),
            view.point(cx, cy),
        );
    }
}

/// The parts of a trace with whether each was saved. They share the places
/// where they meet.
fn runs(trace: &[(f32, f32)], unsaved: impl Fn(f32) -> bool) -> Vec<(&[(f32, f32)], bool)> {
    let mut runs = Vec::new();
    let mut from = 0;
    for i in 1..trace.len() {
        let last = i + 1 == trace.len();
        if last || unsaved(trace[i].0) != unsaved(trace[i + 1].0) {
            runs.push((&trace[from..=i], !unsaved(trace[i].0)));
            from = i;
        }
    }
    runs
}

impl Sheet<'_> {
    /// The lines of the staff, and the numbers when it is tall.
    pub fn pitch_scale(&self, f: &mut Canvas, row: &Row) {
        let Some(Place::Above(y, height)) = row.pitch else {
            return;
        };
        let scale = Scale::of(y, height);
        if scale.half < 8. {
            return;
        }
        let rule = |part| self.blend(mix(look::RULE, self.ground, part));
        let width = self.now - LEFT;
        let top = scale.y(IN_TUNE);
        self.rect(f, LEFT, top, width, scale.y(-IN_TUNE) - top, rule(0.65));
        for cents in MARKS {
            if scale.half < 50. && cents.abs() < 50. {
                continue;
            }
            let y = scale.y(cents);
            self.rect(f, LEFT, y, width, 1., rule(1.));
            if scale.half > 75. {
                let place = (LEFT - 8., y + 8.);
                self.text(f, place, signed(cents), 22., self.blend(muted()), Right);
            }
        }
    }

    /// The names over the staff and the reading beside it. They come after
    /// the marks that cross the page, so that each stays legible.
    pub fn pitch(&self, f: &mut Canvas, row: &Row) {
        let Some(pitch) = rows::pitch(self.studio, &row.input) else {
            return;
        };
        match row.pitch {
            Some(Place::Above(y, height)) if height > 40. => {
                self.names(f, pitch, &Scale::of(y, height));
                self.reading(f, pitch, y, height);
            }
            Some(Place::Within) => self.reading_within(f, pitch, row),
            _ => {}
        }
    }

    /// The notes that are on the page.
    fn seen<'a>(&self, pitch: &'a Pitch) -> impl Iterator<Item = &'a Note> + use<'a> {
        let first = self.p.now - f64::from(self.now - LEFT) / 80.;
        let gone = |n: &Note| n.end.is_some_and(|t| t <= first);
        pitch.notes.iter().skip(pitch.notes.partition_point(gone))
    }

    fn names(&self, f: &mut Canvas, pitch: &Pitch, scale: &Scale) {
        let gaps: Vec<_> = self
            .p
            .start
            .into_iter()
            .flat_map(|start| self.gaps(start).map(move |(t, d)| (start + t, d)))
            .map(|(t, d)| (self.x(t), self.x(t + d)))
            .collect();
        let notes: Vec<&Note> = self.seen(pitch).collect();
        for (i, note) in notes.iter().enumerate() {
            let left = self.x(note.start()).max(LEFT);
            let next = notes.get(i + 1).map_or(self.now, |n| self.x(n.start()));
            // A gap covers everything in it, and so also the names.
            if gaps.iter().any(|(from, to)| left >= *from && left < *to) {
                continue;
            }
            let starts = gaps.iter().map(|(from, _)| *from);
            let right = starts.filter(|x| *x > left).fold(next, f32::min);
            self.name_of(f, note, scale, left, right);
        }
    }

    pub fn trace(&self, f: &mut Canvas, row: &Row) {
        let Some(Place::Above(y, height)) = row.pitch else {
            return;
        };
        let Some(pitch) = rows::pitch(self.studio, &row.input).filter(|_| height > 40.) else {
            return;
        };
        let (view, scale) = (self.view(), &Scale::of(y, height));
        let first = self.p.now - f64::from(self.now - LEFT) / 80.;
        let notes: Vec<&Note> = self.seen(pitch).collect();
        let traces: Vec<_> = notes.iter().map(|n| self.places(n, first, scale)).collect();
        let error = mix(look::RULE, self.ground, 0.95 * self.p.fade);
        for trace in &traces {
            let shape = Path::new(|path| {
                path.move_to(view.point(trace[0].0, scale.middle));
                path.line_to(view.point(trace[0].0, trace[0].1));
                through(path, trace, view);
                path.line_to(view.point(trace[trace.len() - 1].0, scale.middle));
                path.close();
            });
            f.fill(&shape, view.fading(error));
        }
        let middle = self.blend(mix(muted(), self.ground, 0.7));
        self.rect(f, LEFT, scale.middle - 1., self.now - LEFT, 2., middle);
        for (note, trace) in notes.iter().zip(&traces) {
            let part = if note.end.is_some() { 0.7 } else { 1. };
            for (run, saved) in runs(trace, |x| self.unsaved(x)) {
                let line = Path::new(|path| {
                    path.move_to(view.point(run[0].0, run[0].1));
                    through(path, run, view);
                });
                let part = if saved { part } else { 0.45 * part };
                view.line(f, &line, if scale.half < 50. { 3. } else { 4. }, part);
            }
        }
    }

    /// Whether the sound at this place, after the start of a session, wasn't
    /// saved. The trace is then as dim as the notes of an instrument.
    fn unsaved(&self, x: f32) -> bool {
        let spans = &self.studio.history.unsaved;
        self.p.start.is_some()
            && spans
                .iter()
                .any(|&(from, end)| x > self.x(from) && end.is_none_or(|end| x <= self.x(end)))
    }

    /// The visible part of a note as places on the canvas.
    fn places(&self, note: &Note, first: f64, scale: &Scale) -> Vec<(f32, f32)> {
        let points = &note.points;
        let next = points.partition_point(|(t, _)| *t <= first);
        let mut trace = Vec::with_capacity(points.len() - next + 2);
        if next > 0 {
            let (a, from) = points[next - 1];
            let edge = points
                .get(next)
                .map_or(from, |(b, to)| from + (to - from) * (first - a) / (b - a));
            trace.push((LEFT, scale.y(edge)));
        }
        trace.extend(
            points[next..]
                .iter()
                .map(|(t, c)| (self.x(*t), scale.y(*c))),
        );
        let end = self.x(note.end.unwrap_or(self.p.now));
        if let Some(&(x, y)) = trace.last()
            && end > x
        {
            trace.push((end, y));
        }
        trace
    }

    /// Writes a name where the note begins, and how far off the note was, as
    /// long as they fit before the next one. The line at the start of a
    /// session has a gap there.
    fn name_of(&self, f: &mut Canvas, n: &Note, scale: &Scale, left: f32, right: f32) {
        let (base, size) = scale.names;
        let end = left + note::width(n.key, size);
        if end + 6. > right {
            return;
        }
        let result = n
            .result()
            .map(|cents| (signed(cents), end + 9.))
            .map(|(result, x)| (x + pen::width(&result, size), result, x))
            .filter(|(end, ..)| end + 6. <= right);
        let whole = result.as_ref().map_or(end, |(end, ..)| *end);
        let top = base - 0.8 * size;
        self.rect(f, left - 4., top, whole - left + 8., size, self.ground);
        let ink = self.blend(self.ink);
        let color = if n.end.is_none() {
            ink
        } else {
            self.blend(muted())
        };
        self.note(f, (left, base), n.key, size, color, color);
        if let Some((_, result, x)) = result {
            self.text(f, (x, base), result, size, ink, Left);
        }
    }

    /// The note now, large, and at the end of the trace how far it is off.
    fn reading(&self, f: &mut Canvas, pitch: &Pitch, y: f32, height: f32) {
        // The marks of the session have nothing to say about a pitch.
        self.rect(f, READING - 8., y - 6., 450., height + 10., self.ground);
        let Some((reading, quiet)) = pitch.reading(self.p.now) else {
            return;
        };
        let dim = |color| mix(self.blend(color), self.ground, strength(quiet));
        let (ink, secondary) = (dim(self.ink), dim(muted()));
        let scale = Scale::of(y, height);
        if let Some(note) = pitch.notes.back()
            && note.end.is_none()
            && let Some((_, cents)) = note.points.last()
        {
            let x = self.now + 6.;
            // Grey like the levels below it while nothing is saved.
            let saving = self.p.status() == Status::Recording;
            let ink = if saving { ink } else { secondary };
            if reading.in_tune {
                self.rect(f, x, scale.middle - 3., self.right - x, 6., ink);
            } else {
                let y = scale.y(*cents);
                let tall = (y - scale.middle).abs().max(3.);
                self.rect(f, x, y.min(scale.middle), 14., tall, ink);
            }
        }
        let middle = y + height / 2.;
        if height >= 150. {
            let size = (0.95 * height).min(300.);
            let base = middle + 0.33 * size;
            let place = (READING - 0.02 * size, base);
            self.note(f, place, reading.key, size, ink, secondary);
            let small = (0.34 * size).min(84.);
            self.judgement(
                f,
                reading,
                [(636., base - 0.4 * size), (636., base)],
                [small, 0.58 * small],
                ink,
            );
        } else {
            let size = 0.9 * height;
            let base = middle + 0.33 * size;
            self.note(f, (READING, base), reading.key, size, ink, secondary);
            let small = (0.6 * size).max(36.);
            let x = READING + 0.92 * size.max(60.) + 16.;
            self.judgement(
                f,
                reading,
                [(x, base), (x + 1.75 * small, base)],
                [small, (0.8 * small).max(34.)],
                ink,
            );
        }
    }

    /// The cents and the word for them. In tune, the word is dark on a
    /// plate, which is a change that needs no color.
    fn judgement(
        &self,
        f: &mut Canvas,
        reading: Reading,
        [number, place]: [(f32, f32); 2],
        [large, small]: [f32; 2],
        ink: Color,
    ) {
        let Some(cents) = reading.cents else { return };
        let word = word(cents, reading.in_tune);
        self.text(f, number, signed(cents), large, ink, Left);
        if reading.in_tune {
            self.plate(f, place, pen::width(word, small), small, ink);
        }
        let color = if reading.in_tune { self.ground } else { ink };
        self.text(f, place, word, small, color, Left);
    }

    fn plate(&self, f: &mut Canvas, (x, base): (f32, f32), wide: f32, size: f32, color: Color) {
        let u = self.layout.unit;
        let plate = Rectangle {
            x: (x - 0.16 * size) * u,
            y: (base - 0.87 * size) * u,
            width: (wide + 0.32 * size) * u,
            height: 1.13 * size * u,
        };
        f.fill(&look::rounded(plate, 0.13 * size * u), color);
    }

    /// The name and the cents in a row that has no room for a staff.
    fn reading_within(&self, f: &mut Canvas, pitch: &Pitch, row: &Row) {
        let Some((reading, quiet)) = pitch.reading(self.p.now) else {
            return;
        };
        let ink = mix(self.blend(self.ink), self.ground, strength(quiet));
        let tall = (row.height + 8.).min(44.);
        let size = 32f32.min(tall - 4.);
        let middle = row.y + row.height / 2.;
        let base = middle + 0.33 * size;
        // The widest name and number, so that the box stays as it is.
        let box_wide = 3.6 * size;
        self.rect(
            f,
            self.left,
            middle - tall / 2.,
            box_wide,
            tall,
            self.ground,
        );
        self.note(f, (self.left, base), reading.key, size, ink, ink);
        let Some(cents) = reading.cents else { return };
        let (cents, x) = (signed(cents), self.left + 1.7 * size);
        if reading.in_tune {
            self.plate(f, (x, base), pen::width(&cents, size), size, ink);
        }
        let color = if reading.in_tune { self.ground } else { ink };
        self.text(f, (x, base), cents, size, color, Left);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_reading_has_a_sign_and_a_word() {
        for (cents, in_tune, number, says) in [
            (-12.4, false, "−12", "flat"),
            (14.6, false, "+15", "sharp"),
            (-2.4, false, "−2", "flat"),
            (1.2, true, "+1", "in tune"),
            (-0.4, true, "0", "in tune"),
        ] {
            assert_eq!(
                (signed(cents).as_str(), word(cents, in_tune)),
                (number, says)
            );
        }
    }

    #[test]
    fn a_reading_dims_after_its_note_and_then_goes() {
        let steps = [0., 0.2, 0.4, 7.6, 7.8, 8.].map(strength);
        for (got, want) in steps.into_iter().zip([1., 0.75, 0.5, 0.5, 0.25, 0.]) {
            assert!((got - want).abs() < 1e-3, "{got}, want {want}");
        }
    }

    #[test]
    fn a_trace_has_a_part_for_each_change_between_saved_and_unsaved() {
        let trace: Vec<_> = (0..10).map(|x| (x as f32, 0.)).collect();
        let parts = |unsaved: fn(f32) -> bool| -> Vec<(f32, f32, bool)> {
            let runs = runs(&trace, unsaved);
            runs.iter()
                .map(|(run, saved)| (run[0].0, run[run.len() - 1].0, *saved))
                .collect()
        };
        assert_eq!(parts(|_| false), [(0., 9., true)]);
        assert_eq!(parts(|x| x > 6.), [(0., 6., true), (6., 9., false)]);
        let gap = [(0., 3., true), (3., 5., false), (5., 9., true)];
        assert_eq!(parts(|x| x > 3. && x <= 5.), gap);
        assert!(runs(&trace[..1], |_| false).is_empty());
    }

    #[test]
    fn the_scale_has_room_for_the_last_cents_and_ends() {
        let scale = Scale::of(0., 332.);
        let off = |cents| scale.middle - scale.y(cents);
        assert!((off(50.) - scale.half).abs() < 0.01);
        assert!((off(-20.) + off(20.)).abs() < 0.01);
        assert!(off(2.) > scale.half / 50. * 4.);
        assert_eq!(off(1e300), off(55.));
    }
}
