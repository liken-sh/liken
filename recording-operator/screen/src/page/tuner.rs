//! The tuner: the note of one player with its error and its level, and beside
//! it the way that the pitch took on the time axis of the page.
mod lean;
mod level;

use iced_winit::core::Color;

use super::{
    Canvas, Sheet,
    grid::Grid,
    lane::{LEFT, Lane},
    note::{self, Accidental},
    pen::Side::*,
    sound::stroke,
};
use crate::{
    contract::Count,
    history::{ATTACK, DROPOUT, Note, Pitch, Reading, Tuned},
    look::{self, mix, muted, text},
};

/// How far the band around the middle reaches, in cents.
const BAND: f64 = 5.;

/// Up to here all cents have the same height. Beyond it they are lower.
const EVEN: f64 = 25.;

/// How long the line of a note that is over takes to fade, in seconds.
const FADES: f64 = 1.5;

/// A shorter note has no line, in seconds. A run of fast notes would only
/// flicker.
const SHORT: f64 = 0.25;

/// The size of the letter of a high tuner and of a low one. The number of a count-in
/// has the same size in a high one.
const LETTER: f32 = 260.;
const LOW_LETTER: f32 = 75.;

/// The size of the number of cents, and of the name and the words of a high tuner.
const CENTS: f32 = 58.;
const WORDS: f32 = 33.;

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
    /// The top of the bar with the level.
    bar: f32,
}

impl Place {
    fn of((top, height): (f32, f32), dense: bool) -> Self {
        let (below, edge, most) = if dense {
            (0., 6., 35.)
        } else {
            (14., 24., 30.)
        };
        let middle = top + height / 2. + below;
        // The name in a low tuner is below the letter and not above it.
        let (base, bar) = if dense { (8., 62.) } else { (90., 118.) };
        Self {
            top,
            dense,
            middle,
            cent: (height / 2. - edge) / most,
            most: f64::from(most),
            base: middle + base,
            bar: middle + bar,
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
    /// The color of the letter while the note sounds.
    letter: Color,
    /// The note is over.
    last: bool,
}

/// How many cents a note is off, with the sign. A note in tune has no number.
fn error(reading: &Reading) -> String {
    let off = reading.tuned.is_some_and(|tuned| tuned != Tuned::In);
    match reading
        .cents
        .filter(|_| off)
        .map(|cents| cents.round() as i32)
    {
        None => String::new(),
        Some(n) if n < 0 => format!("−{}", -n),
        Some(n) => format!("+{n}"),
    }
}

/// How much of its color the line of a note has, this many seconds after its
/// end. A line that sounds has all of it, and a dropout of a moment is no end.
fn strength(over: Option<f64>) -> f32 {
    match over.filter(|ago| *ago >= DROPOUT) {
        None => 1.,
        Some(ago) => 0.5 * (1. - ago / FADES).clamp(0., 1.) as f32,
    }
}

/// The baseline of what is large in the tuner.
pub fn base(grid: &Grid) -> f32 {
    Place::of(grid.tuner, grid.dense).base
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

    fn said(&self, name: &str, pitch: &Pitch) -> Option<Said> {
        let reading = pitch.reading(self.p.now)?;
        let line = self.studio.line();
        let mut inputs = super::rows::mixer(line).into_iter();
        let input = inputs.find(|input| {
            let mut names = input.tracks.iter().filter_map(|i| line.tracks.get(*i));
            names.any(|track| track.name == name)
        });
        Some(Said {
            who: input.map_or(name.into(), |input| input.name),
            reading,
            letter: lean::letter(pitch.notes.back()?, &reading),
            last: pitch.over(self.p.now),
        })
    }

    /// Draws the chart and the track of the level, and the player in them. Nothing of
    /// it moves to another place. The level is away while the clock runs, because below
    /// a beat it looks like the way through the bar.
    pub fn tuner(&self, f: &mut Canvas) {
        let place = self.tuner_place();
        let lane = Lane::whole(&self.layout, self.p.now);
        if !self.p.fixed.raised {
            self.chart(f, &place, &lane);
        }
        let player = self.player().filter(|_| !self.p.still);
        if self.p.beat.is_none() {
            self.level(f, &place, &lane, player.map(|(name, _)| name));
        }
        let Some((name, pitch)) = player else {
            return;
        };
        for note in &pitch.notes {
            self.trace(f, &place, &lane, note);
        }
        if self.p.count.is_some() || self.p.beat.is_some() {
            return;
        }
        if let Some(said) = self.said(name, pitch) {
            self.reading(f, &place, &lane, &said);
        }
    }

    /// The number of a count-in, in the place of the letter. A player looks
    /// there before a take.
    pub fn count(&self, f: &mut Canvas, count: &Count) {
        let place = self.tuner_place();
        let lane = Lane::whole(&self.layout, self.p.now);
        let (number, words) = match count.dim {
            true => (mix(muted(), self.ground, 0.75), muted()),
            false => (text(), text()),
        };
        let (large, small) = if place.dense {
            (64., 26.)
        } else {
            (LETTER, WORDS)
        };
        let digits = count.number.to_string();
        self.text(f, (LEFT, place.base), digits, large, number, Left);
        self.text(
            f,
            (lane.number, place.base),
            &*count.words,
            small,
            words,
            Right,
        );
    }

    /// The line of a note that is in tune, and the band around it.
    fn chart(&self, f: &mut Canvas, place: &Place, lane: &Lane) {
        let width = lane.to - lane.from;
        let (above, below) = (place.y(BAND), place.y(-BAND));
        let faint = |amount: f32| mix(muted(), self.ground, amount);
        self.rect(f, lane.from, above, width, below - above, faint(0.17));
        self.rect(f, lane.from, place.middle - 0.75, width, 1.5, faint(0.4));
    }

    /// The middle of the pitch of one note, in the color of its error at each
    /// place.
    fn trace(&self, f: &mut Canvas, place: &Place, lane: &Lane, note: &Note) {
        let ink = strength(note.end.map(|end| self.p.now - end));
        if ink == 0. || note.last() - note.start() < SHORT {
            return;
        }
        // The attack slides far, and nobody hears it as a pitch.
        let from = lane.first().max(note.start() + ATTACK);
        let from = note.points.partition_point(|(at, _)| *at <= from);
        let points = &note.points[from.saturating_sub(1)..];
        let mut middle: Vec<(f64, f64)> = points
            .iter()
            .filter_map(|(at, _)| Some((*at, note.middle(*at)?)))
            .collect();
        if note.end.is_none()
            && let Some((_, cents)) = middle.last().copied()
        {
            middle.push((self.p.now, cents));
        }
        let point = |(at, cents): &(f64, f64)| lane.point(lane.within(*at), place.y(*cents));
        let line: Vec<_> = middle.iter().map(point).collect();
        let cents: Vec<f64> = middle.iter().map(|(_, cents)| *cents).collect();
        let width = if place.dense { 3.5 } else { 4. } * self.layout.unit;
        for (color, part) in lean::shades(&cents) {
            // It lets the band through, and so is never darker than the band.
            stroke(f, &line[part], width, Color { a: ink, ..color });
        }
    }

    fn reading(&self, f: &mut Canvas, place: &Place, lane: &Lane, said: &Said) {
        let (letter, color) = if said.last {
            let dim = mix(muted(), self.ground, 0.75);
            (dim, dim)
        } else {
            (said.letter, text())
        };
        self.letter(f, place, said.reading.key, letter);
        let (top, base) = (place.top + 22., place.base);
        let number = error(&said.reading);
        self.text(f, (lane.number, base), number, CENTS, color, Right);
        if place.dense {
            self.name(f, (LEFT, base + 40.), &said.who, 26., color, 200.);
            if said.last {
                self.text(f, (lane.number, base - 60.), "last", 26., text(), Right);
            }
        } else {
            self.name(f, (LEFT, top), &said.who, WORDS, color, 320.);
            if said.last {
                self.text(f, (lane.number, top), "last", WORDS, text(), Right);
            }
        }
    }

    /// The letter with its accidental and its octave. It has the same size
    /// whoever else plays.
    fn letter(&self, f: &mut Canvas, place: &Place, key: u8, color: Color) {
        let (size, small, gap) = if place.dense {
            (LOW_LETTER, 42., 7.)
        } else {
            (LETTER, 60., 12.)
        };
        let base = place.base;
        let (letter, accidental, octave) = note::parts(key);
        let (begins, ends) = note::ink(letter);
        let left = LEFT - begins * size;
        self.text(f, (left, base), letter, size, color, Left);
        let mut x = LEFT + (ends - begins) * size + gap;
        if place.dense {
            self.accidental(f, (x, base), accidental, size * 0.8, color);
            if accidental != Accidental::None {
                x += 0.37 * size * 0.8 + 5.;
            }
        } else {
            // The accidental is above the octave, so both are near the letter. The top
            // of a flat is level with the top of the letter.
            let sign = 1.3 * small;
            let above = base - look::CAPITAL * size + note::FLAT * sign;
            self.accidental(f, (x, above), accidental, sign, color);
        }
        self.text(f, (x, base), octave, small, color, Left);
    }
}

#[cfg(test)]
mod tests {
    use super::{super::grid, *};

    #[test]
    fn a_line_is_gone_a_second_and_a_half_after_its_note() {
        assert_eq!(strength(None), 1.);
        assert_eq!(strength(Some(0.1)), 1., "a dropout");
        let fading = [0.2, 0.5, 1., 1.4].map(|ago| strength(Some(ago)));
        assert!(fading.is_sorted_by(|a, b| a > b), "{fading:?}");
        assert!(fading[0] < 1. && fading[3] > 0., "{fading:?}");
        assert_eq!(strength(Some(1.5)), 0.);
        assert_eq!(strength(Some(9.)), 0.);
    }

    #[test]
    fn the_bar_is_between_the_words_and_the_first_row() {
        let studios = [
            (vec![None; 3], 1080.),
            (vec![None; 18], 1080.),
            (vec![None; 32], 1080.),
            (
                vec![None; 30].into_iter().chain([Some(16)]).collect(),
                1080.,
            ),
            (vec![None; 3], 2560.),
            (vec![None; 80], 2560.),
        ];
        for (studio, height) in studios {
            let grid = grid::lay(&studio, None, 0, height);
            let place = Place::of(grid.tuner, grid.dense);
            let words = place.base + if grid.dense { 40. } else { 0. };
            let descent = if grid.dense { 8. } else { 11. };
            let name = format!("{} inputs on {height}", studio.len());
            assert!(words + descent < place.bar, "{name}");
            assert!(place.bar + level::HEIGHT + 6. < grid.rows[0].top, "{name}");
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
    fn only_a_note_that_is_off_has_a_number() {
        for (cents, want) in [(-14.2, "−14"), (-2.4, ""), (0., ""), (2.4, ""), (4.6, "+5")] {
            let reading = Reading {
                key: 69,
                since: 0.,
                cents: Some(cents),
                tuned: Some(Tuned::of(cents, None)),
            };
            assert_eq!(error(&reading), want, "{cents}");
        }
    }
}
