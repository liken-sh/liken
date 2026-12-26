//! The tuner: the note of one player with its error, and beside it the notes
//! of the last seconds on the time axis of the page.
mod closeness;

use iced_widget::canvas::Path;
use iced_winit::core::Color;

use super::{
    Canvas, Sheet,
    lane::{LEFT, Lane},
    note::{self, Accidental},
    pen::{self, Side::*},
    sound::stroke,
};
use crate::{
    history::{ATTACK, Note, Pitch, Reading},
    look::{self, mix, muted, text},
};
use closeness::{Closeness, closeness};

/// How far from the middle the lines with a number are, in cents.
const LINE: f64 = 20.;

/// Up to here all cents have the same height. Beyond it they are lower.
const EVEN: f64 = 25.;

/// The part of the page that the tuner has.
struct Place {
    top: f32,
    dense: bool,
    middle: f32,
    /// The height of a cent, and how many of them fit at that height.
    cent: f32,
    most: f64,
    /// The baseline of the reading.
    base: f32,
}

impl Place {
    fn of((top, height): (f32, f32), dense: bool) -> Self {
        let (below, edge, most) = if dense {
            (0., 6., 35.)
        } else {
            (14., 24., 30.)
        };
        let middle = top + height / 2. + below;
        Self {
            top,
            dense,
            middle,
            cent: (height / 2. - edge) / most,
            most: f64::from(most),
            base: middle + if dense { 8. } else { 90. },
        }
    }

    /// The page has room for a whole half step and a wide vibrato.
    fn y(&self, cents: f64) -> f32 {
        let beyond = (cents.abs() - EVEN).clamp(0., 100. - EVEN);
        let near = cents.abs().min(EVEN) + beyond * (self.most - EVEN) / (100. - EVEN);
        self.middle - (near * cents.signum()) as f32 * self.cent
    }
}

/// What the reading says now.
struct Said {
    who: String,
    reading: Reading,
    closeness: Closeness,
    /// The note is over.
    last: bool,
    /// Nobody else plays.
    alone: bool,
}

/// A number of cents with its sign.
fn signed(cents: f64) -> String {
    match cents.round() as i32 {
        0 => "0".into(),
        n if n < 0 => format!("−{}", -n),
        n => format!("+{n}"),
    }
}

/// The word under the number. It is never at odds with the box.
fn word(cents: Option<f64>, closeness: &Closeness) -> &'static str {
    match cents.map(f64::round) {
        Some(_) if closeness.solid => "in tune",
        Some(cents) if cents > 0. => "cents sharp",
        Some(cents) if cents < 0. => "cents flat",
        _ => "",
    }
}

impl Sheet<'_> {
    fn tuner_place(&self) -> Place {
        let grid = &self.p.fixed.grid;
        Place::of(grid.tuner, grid.dense)
    }

    fn player(&self) -> Option<(&str, &Pitch)> {
        let history = &self.studio.history;
        let name = history.turn.holder.as_deref()?;
        Some((name, &history.tracks.get(name)?.pitch))
    }

    fn said(&self) -> Option<Said> {
        let (name, pitch) = self.player()?;
        let reading = pitch.reading(self.p.now)?;
        let rows = &self.p.fixed.rows;
        let track = |row: &&super::rows::Row| {
            let tracks = &self.studio.line().tracks;
            let mut names = row.tracks.iter().filter_map(|i| tracks.get(*i));
            names.any(|track| track.name == name)
        };
        let playing = |row: &&super::rows::Row| row.notes.is_none() && row.bright;
        Some(Said {
            who: rows.iter().find(track).map_or(name, |row| &row.name).into(),
            reading,
            closeness: closeness(pitch.notes.back()?),
            last: !pitch.sounds(),
            alone: rows.iter().filter(playing).count() < 2,
        })
    }

    /// The parts of the tuner that move.
    pub fn tuner(&self, f: &mut Canvas) {
        let place = self.tuner_place();
        let lane = Lane::whole(&self.layout, self.p.now);
        let Some((_, pitch)) = self.player() else {
            return self.level(f, &place, &lane, look::RULE);
        };
        let shown = |note: &&Note| note.last() > lane.first();
        if !pitch.notes.iter().any(|note| shown(&note)) {
            return self.level(f, &place, &lane, look::RULE);
        }
        let faint = mix(muted(), self.ground, 0.17);
        let (above, below) = (place.y(5.), place.y(-5.));
        self.rect(
            f,
            lane.from,
            above,
            lane.to - lane.from,
            below - above,
            faint,
        );
        for cents in [LINE, -LINE] {
            let y = place.y(cents);
            self.rect(f, lane.from, y, lane.to - lane.from, 1., look::RULE);
            if !place.dense {
                self.text(f, (lane.from, y - 7.), signed(cents), 26., muted(), Left);
            }
        }
        for note in pitch.notes.iter().filter(shown) {
            self.trace(f, &place, &lane, note);
        }
        self.level(f, &place, &lane, mix(muted(), self.ground, 0.8));
        if !place.dense {
            self.names(f, &place, &lane, pitch);
        }
        if let Some(said) = self.said() {
            self.reading(f, &place, &lane, &said);
        }
    }

    /// The line of a note that is in tune.
    fn level(&self, f: &mut Canvas, place: &Place, lane: &Lane, color: Color) {
        self.rect(
            f,
            lane.from,
            place.middle - 0.75,
            lane.to - lane.from,
            1.5,
            color,
        );
    }

    fn trace(&self, f: &mut Canvas, place: &Place, lane: &Lane, note: &Note) {
        let sounds = note.end.is_none();
        let from = note.points.partition_point(|(at, _)| *at <= lane.first());
        let mut points: Vec<(f64, f64)> = note.points[from.saturating_sub(1)..].to_vec();
        if sounds && let Some((_, cents)) = points.last().copied() {
            points.push((self.p.now, cents));
        }
        let point = |at: f64, cents: f64| lane.point(lane.within(at), place.y(cents));
        let middle: Vec<_> = points
            .iter()
            .filter_map(|(at, _)| Some(point(*at, note.middle(*at)?)))
            .collect();
        let [first, .., last] = middle.as_slice() else {
            return;
        };
        let u = self.layout.unit;
        let area = Path::new(|path| {
            path.move_to(iced_winit::core::Point::new(first.x, place.middle * u));
            for point in &middle {
                path.line_to(*point);
            }
            path.line_to(iced_winit::core::Point::new(last.x, place.middle * u));
            path.close();
        });
        let error = if sounds { 0.5 } else { 0.3 };
        f.fill(&area, mix(muted(), self.ground, error));
        // The attack slides far, and nobody hears it as a pitch.
        let held = points.iter().filter(|(at, _)| *at > note.start() + ATTACK);
        let pitch: Vec<_> = held.map(|(at, cents)| point(*at, *cents)).collect();
        if !pitch.is_empty() {
            stroke(f, &pitch, 1.5 * u, mix(text(), self.ground, 0.75));
        }
        let width = if place.dense { 3.5 } else { 5. };
        let ink = if sounds { 1. } else { 0.6 };
        stroke(f, &middle, width * u, mix(text(), self.ground, ink));
    }

    /// Names every note that has room for its name, the newest first.
    fn names(&self, f: &mut Canvas, place: &Place, lane: &Lane, pitch: &Pitch) {
        let base = place.top + 22.;
        let mut end = lane.to;
        for note in pitch.notes.iter().rev().filter(|n| n.last() > lane.first()) {
            let sounds = note.end.is_none();
            if note.last() - note.start() < 0.45 {
                continue;
            }
            let cents = note.result().map(|cents| format!(" {}", signed(cents)));
            let cents = cents.unwrap_or_default();
            let width = note::width(note.key, 26.) + pen::width(&cents, 26.);
            let x = lane.within(note.start()).min(lane.to - width);
            if x + width > end {
                continue;
            }
            end = x - 14.;
            let color = if sounds { text() } else { muted() };
            let after = self.note(f, (x, base), note.key, 26., color);
            self.text(f, (after, base), cents, 26., color, Left);
        }
    }

    fn reading(&self, f: &mut Canvas, place: &Place, lane: &Lane, said: &Said) {
        let color = match said {
            Said { last: true, .. } => mix(muted(), self.ground, 0.75),
            Said { alone: true, .. } => text(),
            _ => muted(),
        };
        self.letter(f, place, said, color);
        let cents = said.reading.cents;
        let number = cents.map(signed).unwrap_or_default();
        let word = word(cents, &said.closeness);
        let (top, base) = (place.top + 22., place.base);
        if place.dense {
            self.text(f, (lane.number, base), number, 64., color, Right);
            self.text(f, (lane.number, base + 40.), word, 26., color, Right);
            self.name(f, (LEFT, base + 40.), &said.who, 26., color, 200.);
            if said.last {
                self.text(f, (lane.number, base - 60.), "last", 26., text(), Right);
            }
        } else {
            self.text(f, (lane.number, base - 52.), number, 64., color, Right);
            self.text(f, (lane.number, base), word, 36., color, Right);
            self.name(f, (LEFT, top), &said.who, 36., color, 320.);
            if said.last {
                self.text(f, (lane.number, top), "last", 36., text(), Right);
            }
        }
    }

    /// The letter and the octave in the box that shows how close the note is.
    fn letter(&self, f: &mut Canvas, place: &Place, said: &Said, color: Color) {
        // In company the letter is smaller, and nothing else moves.
        let k = if said.alone { 1. } else { 0.6 };
        let (size, small, over, under, width) = if place.dense {
            (64., 36., 54., 12., 110.)
        } else {
            let small = if said.alone { 64. } else { 36. };
            (
                272. * k,
                small,
                196. * k,
                16. * k,
                216f32.min(216. * k + 14.),
            )
        };
        let (left, top) = (LEFT - 14., place.base - over);
        let height = over + under;
        let closeness = &said.closeness;
        let ink = if closeness.solid {
            self.rect(f, left, top, width, height, color);
            self.ground
        } else {
            let filled = (height * closeness.fill).round();
            let from = if closeness.sharp {
                top
            } else {
                top + height - filled
            };
            let grey = match said {
                Said { last: true, .. } => 0.3,
                Said { alone: true, .. } => 0.5,
                _ => 0.38,
            };
            let outline = mix(muted(), self.ground, if said.last { 0.45 } else { 0.75 });
            self.rect(
                f,
                left,
                from,
                width,
                filled,
                mix(muted(), self.ground, grey),
            );
            for (x, y, w, h) in [
                (left, top, width, 2.),
                (left, top + height - 2., width, 2.),
                (left, top, 2., height),
                (left + width - 2., top, 2., height),
            ] {
                self.rect(f, x, y, w, h, outline);
            }
            if said.last { color } else { text() }
        };
        let (letter, accidental, octave) = note::parts(said.reading.key);
        let (begins, ends) = note::ink(letter);
        self.text(
            f,
            (LEFT - begins * size, place.base),
            letter,
            size,
            ink,
            Left,
        );
        let gap = if place.dense { 6. } else { 12. * k };
        let mut x = LEFT + (ends - begins) * size + gap;
        if place.dense {
            self.accidental(f, (x, place.base), accidental, size * 0.8, ink);
            if accidental != Accidental::None {
                x += 0.37 * size * 0.8 + 5.;
            }
        } else {
            // The accidental is above the octave, so both are near the letter.
            self.accidental(
                f,
                (x, place.base - 0.42 * size),
                accidental,
                1.3 * small,
                ink,
            );
        }
        self.text(f, (x, place.base), octave, small, ink, Left);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_word_agrees_with_the_box() {
        let solid = Closeness {
            solid: true,
            ..Closeness::default()
        };
        let open = Closeness::default();
        for (cents, closeness, want) in [
            (Some(6.4), &solid, "in tune"),
            (Some(6.4), &open, "cents sharp"),
            (Some(-3.), &open, "cents flat"),
            (Some(0.2), &open, ""),
            (None, &open, ""),
        ] {
            assert_eq!(word(cents, closeness), want, "{cents:?}");
        }
    }

    #[test]
    fn a_wide_vibrato_stays_on_the_page_and_keeps_its_shape() {
        for dense in [false, true] {
            let place = Place::of((100., 240.), dense);
            let cents = [-100., -70., -50., -20., 0., 20., 50., 70., 100.];
            let y = cents.map(|cents| place.y(cents));
            assert!(y.array_windows().all(|[low, high]| low - high > 3.));
            assert!(y[8] > 100. && y[0] < 340.);
            assert_eq!(place.y(300.), y[8]);
        }
    }

    #[test]
    fn a_number_has_its_sign() {
        for (cents, want) in [(-0.4, "0"), (-14.2, "−14"), (4.6, "+5")] {
            assert_eq!(signed(cents), want);
        }
    }
}
