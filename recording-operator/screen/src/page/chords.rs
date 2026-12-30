//! The chord loop of the clock, on one line below the tuner: its bars share the width of the
//! chart. The bar that plays is on a lit ground and the next chord is brighter than the
//! others, so a player finds both without reading.
//!
//! Nothing here moves. The light goes on to the next bar.
use super::{
    Canvas, Sheet,
    grid::Grid,
    lane::Lane,
    note::Accidental,
    pen::{self, Side::*},
    tuner,
};
use crate::{
    contract::{ChordPlace, Loop},
    look::{self, muted, text},
};
use iced_winit::core::{Color, Rectangle};

/// The most bars on the line, and how many there are when the names need more room. Two are
/// the bar that plays and the next one.
const MOST: usize = 8;
const FEWER: [usize; 3] = [MOST, 4, 2];

/// Below this size, nobody reads a chord across the room.
const LEGIBLE: f32 = 30.;
const LEAST: f32 = 20.;

/// The number of a bar that nobody knows yet, and the words beside a long loop.
const SMALL: f32 = 26.;

/// The space between two bars, inside a bar before its chord, and between two chords.
const GAP: f32 = 6.;
const INSIDE: f32 = 18.;
const APART: f32 = 14.;

/// The place that the words beside a long loop take from its bars.
const BESIDE: f32 = 136.;

/// Where the line is, and the largest size of its text.
pub struct Line {
    pub top: f32,
    height: f32,
    size: f32,
}

impl Line {
    pub fn of(grid: &Grid) -> Self {
        let line = tuner::line(grid);
        // It ends above the first row, whose light begins at the end of the tuner.
        let (above, below, size) = if grid.dense {
            (44., 11., 44.)
        } else {
            (54., 6., 48.)
        };
        Self {
            top: line - above,
            height: above + below,
            size,
        }
    }
}

/// A piece of the name of a chord.
#[derive(Debug, Clone, PartialEq)]
enum Piece {
    Letters(String),
    Sign(Accidental),
}

/// The pieces of a name such as F#m7b5. No name has a `b` that isn't a flat.
fn pieces(name: &str) -> Vec<Piece> {
    let mut pieces = Vec::new();
    for letter in name.chars() {
        match (letter, pieces.last_mut()) {
            ('#', _) => pieces.push(Piece::Sign(Accidental::Sharp)),
            ('b', _) => pieces.push(Piece::Sign(Accidental::Flat)),
            (letter, Some(Piece::Letters(before))) => before.push(letter),
            (letter, _) => pieces.push(Piece::Letters(letter.into())),
        }
    }
    pieces
}

/// The width of a sharp or a flat with the space around it, for a size of 1.
const SIGN: f32 = 0.43;

fn width(name: &str, size: f32) -> f32 {
    wide(name, size, pen::width)
}

/// The width with the spaces at the end of a text that somebody still types.
fn typed_width(text: &str, size: f32) -> f32 {
    wide(text, size, pen::typed_width)
}

fn wide(name: &str, size: f32, letters_width: fn(&str, f32) -> f32) -> f32 {
    let wide = |piece: &Piece| match piece {
        Piece::Letters(letters) => letters_width(letters, size),
        Piece::Sign(_) => SIGN * size,
    };
    pieces(name).iter().map(wide).sum()
}

/// The bars on the line, and the size of their chords.
#[derive(Debug, Clone, PartialEq)]
struct Window {
    /// The places of the bars in the loop, from 0.
    bars: Vec<usize>,
    size: f32,
    /// Not all of the loop is there.
    part: bool,
}

/// What a bar of this width has: names, or the text that somebody types into it.
struct Bars<'a> {
    names: &'a [Vec<String>],
    typed: Option<&'a str>,
}

impl Bars<'_> {
    /// The largest size at which each chord has room. The second one of a bar begins in the
    /// middle, as it does in the music.
    fn fit(&self, wide: f32, most: f32) -> f32 {
        let wide = wide - GAP;
        let half = wide / 2.;
        let names = self.names.iter().flat_map(|names| {
            let first = if names.len() > 1 { half } else { wide };
            let rooms = [first - INSIDE - APART, half - APART];
            names.iter().map(|name| width(name, 1.)).zip(rooms)
        });
        // A text is drawn from the start of the bar to its cursor.
        let typed = self
            .typed
            .map(|text| (typed_width(text, 1.), wide - INSIDE - APART));
        let sizes = names
            .chain(typed)
            .map(|(name, room)| room / name.max(f32::EPSILON));
        sizes.fold(most, f32::min).max(LEAST)
    }
}

impl Window {
    /// All bars, or the ones around the bar at this place. They go on by half of the line at
    /// once, so the next bar is always there and the line stays the same for some bars.
    fn of(bars: &Bars, count: usize, at: usize, wide: f32, most: f32) -> Self {
        let size = |shown: usize, wide: f32| bars.fit(wide / shown as f32, most);
        let whole = size(count, wide);
        if count <= 2 || count <= MOST && whole >= LEGIBLE {
            return Self {
                bars: (0..count).collect(),
                size: whole,
                part: false,
            };
        }
        let wide = wide - BESIDE;
        let shown = FEWER
            .into_iter()
            .filter(|shown| *shown < count)
            .find(|shown| size(*shown, wide) >= LEGIBLE)
            .unwrap_or(2);
        let from = at - at % (shown / 2);
        Self {
            bars: (from..from + shown).map(|i| i % count).collect(),
            size: size(shown, wide),
            part: true,
        }
    }
}

impl Sheet<'_> {
    pub fn chords(&self, f: &mut Canvas, chords: &Loop) {
        let line = Line::of(&self.p.fixed.grid);
        let lane = Lane::whole(&self.layout, self.p.now);
        let typed = chords.typing.as_ref();
        let count = chords.bars.len().max(typed.map_or(0, |typed| typed.bar));
        if count == 0 {
            return;
        }
        let place = |one: Option<ChordPlace>| one.map(|one| one.bar);
        let at = typed.map(|typed| typed.bar).or(place(chords.now));
        let at = at.or(place(chords.next)).unwrap_or(1).saturating_sub(1) % count;
        let all = lane.to - lane.from;
        let bars = Bars {
            names: &chords.bars,
            typed: typed.map(|typed| typed.text.as_str()),
        };
        let window = Window::of(&bars, count, at, all, line.size);
        // The lines of the time axis end above the chords.
        self.rect(f, lane.from, line.top, all + 1., line.height, self.ground);

        let room = all - if window.part { BESIDE } else { 0. };
        let wide = room / window.bars.len() as f32;
        let mut before_lit = true;
        for (i, bar) in window.bars.iter().enumerate() {
            let x = lane.from + i as f32 * wide;
            let plays = place(chords.now) == Some(bar + 1);
            let typed = typed.filter(|typed| typed.bar == bar + 1);
            let is_lit = plays || typed.is_some();
            if is_lit {
                self.tile(f, (x, line.top), (wide - GAP, line.height), typed.is_some());
            } else if !before_lit {
                let (top, height) = (line.top + 0.2 * line.height, 0.6 * line.height);
                self.rect(f, x - GAP / 2. - 0.75, top, 1.5, height, look::RULE);
            }
            before_lit = is_lit;
            let base = look::centered(line.top + line.height / 2., window.size);
            if let Some(typed) = typed {
                let end = self.chord(f, (x + INSIDE, base), &typed.text, window.size, text());
                self.cursor(f, (end + 3., base), window.size);
                continue;
            }
            let names = chords.bars.get(*bar).map_or(&[][..], Vec::as_slice);
            if names.is_empty() {
                let ink = match () {
                    () if plays => text(),
                    () if place(chords.next) == Some(bar + 1) => look::HAND,
                    () => look::DIM,
                };
                let base = look::centered(line.top + line.height / 2., SMALL);
                self.text(
                    f,
                    (x + INSIDE, base),
                    (bar + 1).to_string(),
                    SMALL,
                    ink,
                    Left,
                );
            }
            for (i, name) in names.iter().take(2).enumerate() {
                let x = x + if i == 0 { INSIDE } else { (wide - GAP) / 2. };
                let here = Some(ChordPlace {
                    bar: bar + 1,
                    chord: i + 1,
                });
                let ink = if chords.off {
                    look::OUT
                } else if chords.now == here {
                    text()
                } else if chords.next == here || chords.taught {
                    look::HAND
                } else {
                    look::DIM
                };
                let end = self.chord(f, (x, base), name, window.size, ink);
                if chords.off {
                    let middle = line.top + line.height / 2. - 1.;
                    self.rect(f, x - 4., middle, end - x + 8., 2., look::OUT);
                }
            }
        }
        if window.part {
            let words = beside(typed.map(|typed| typed.bar), place(chords.now), count);
            let base = look::centered(line.top + line.height / 2., SMALL);
            self.text(f, (lane.to, base), words, SMALL, muted(), Right);
        }
    }

    /// The ground of the bar that plays. The one that somebody changes has an outline.
    fn tile(&self, f: &mut Canvas, (x, y): (f32, f32), (w, h): (f32, f32), typed: bool) {
        let u = self.layout.unit;
        let mut one = |edge: f32, color: Color| {
            let shape = Rectangle {
                x: (x + edge) * u,
                y: (y + edge) * u,
                width: (w - 2. * edge) * u,
                height: (h - 2. * edge) * u,
            };
            f.fill(&look::rounded(shape, (6. - edge) * u), color);
        };
        if typed {
            one(0., muted());
            one(2., self.ground);
        } else {
            one(0., look::mix(muted(), self.ground, 0.24));
        }
    }

    /// Draws the name of a chord with real sharps and flats. Gives where it ends.
    fn chord(
        &self,
        f: &mut Canvas,
        (mut x, base): (f32, f32),
        name: &str,
        size: f32,
        color: Color,
    ) -> f32 {
        for piece in pieces(name) {
            match piece {
                Piece::Letters(letters) => {
                    let wide = pen::typed_width(&letters, size);
                    self.text(f, (x, base), letters, size, color, Left);
                    x += wide;
                }
                Piece::Sign(sign) => {
                    self.accidental(f, (x + 0.05 * size, base), sign, size, color);
                    x += SIGN * size;
                }
            }
        }
        x
    }
}

/// Where the line is in a loop that doesn't fit: at the open bar, or at the one that plays.
fn beside(open: Option<usize>, plays: Option<usize>, count: usize) -> String {
    match open.or(plays) {
        Some(bar) => format!("{bar} of {count}"),
        None => format!("{count} bars"),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn bars(text: &str) -> Vec<Vec<String>> {
        let names = |bar: &str| bar.split_whitespace().map(Into::into).collect();
        text.split('|').map(names).collect()
    }

    const WIDE: f32 = 1300.;

    fn names(bars: &[Vec<String>]) -> Bars<'_> {
        Bars {
            names: bars,
            typed: None,
        }
    }

    #[test]
    fn a_short_loop_is_there_as_a_whole() {
        liken_iced::font::load();
        for text in ["Am", "Am|F|C G|G", "Am7|D7|Gmaj7|Cmaj7|F#m7b5|B7|Em|Em"] {
            let bars = bars(text);
            let window = Window::of(&names(&bars), bars.len(), 0, WIDE, 44.);
            assert_eq!(window.bars.len(), bars.len(), "{text}");
            assert!(!window.part && window.size >= LEGIBLE, "{text}: {window:?}");
        }
    }

    /// Two long chords in each of eight bars would be too small to read.
    #[test]
    fn a_loop_with_long_names_has_fewer_bars_on_the_line() {
        liken_iced::font::load();
        let bars = bars(&["F#m7b5 B7#5"; 8].join("|"));
        let window = Window::of(&names(&bars), 8, 5, WIDE, 44.);
        assert_eq!(window.bars, [4, 5, 6, 7]);
        assert!(window.part && window.size >= LEAST, "{window:?}");
    }

    /// Somebody sees the bar that plays and the next one, however long their names are.
    #[test]
    fn a_short_loop_with_long_names_shows_two_bars() {
        liken_iced::font::load();
        let bars = bars("F#m7b5/C# Bbmaj7#11/Eb|Am|F#mmaj7/A# G#maj7#5/D#|G");
        for at in 0..4 {
            let window = Window::of(&names(&bars), 4, at, WIDE, 48.);
            assert_eq!(window.bars, [at, (at + 1) % 4]);
            assert!(window.part && window.size >= LEGIBLE, "{window:?}");
        }
    }

    /// Typed letters stay in their bar, also in one that the loop doesn't have yet.
    #[test]
    fn what_somebody_types_has_room() {
        liken_iced::font::load();
        for (loops, typed) in [
            ("Am|F|C|G", "F#m7b5 Bbmaj7#11"),
            ("Am|F|C|G|Am|F|C|G", "F#m7b5 "),
            ("Am", "F#mmaj7/C# Bbmaj7#11/Eb"),
        ] {
            let bars = bars(loops);
            let typing = Bars {
                names: &bars,
                typed: Some(typed),
            };
            let window = Window::of(&typing, bars.len(), 0, WIDE, 48.);
            let room = WIDE - if window.part { BESIDE } else { 0. };
            let bar = room / window.bars.len() as f32 - GAP;
            let ends = INSIDE + typed_width(typed, window.size);
            assert!(ends + 6. < bar, "{typed:?} ends at {ends} of {bar}");
            assert!(window.size >= LEGIBLE, "{window:?}");
        }
    }

    #[test]
    fn the_next_bar_of_a_long_loop_is_always_there() {
        liken_iced::font::load();
        for count in [9, 12, 16, 31, 32] {
            let bars = bars(&vec!["Am"; count].join("|"));
            for at in 0..count {
                let window = Window::of(&names(&bars), count, at, WIDE, 44.);
                let place = window.bars.iter().position(|bar| *bar == at);
                let next = window.bars.get(place.unwrap() + 1);
                assert_eq!(next, Some(&((at + 1) % count)), "bar {at} of {count}");
            }
        }
    }

    /// The words belong to the bars on the line, which are the ones around the open bar.
    #[test]
    fn the_words_name_the_bar_that_the_line_is_about() {
        assert_eq!(beside(Some(20), Some(3), 32), "20 of 32");
        assert_eq!(beside(None, Some(3), 32), "3 of 32");
        assert_eq!(beside(None, None, 32), "32 bars");
    }

    #[test]
    fn a_name_has_its_signs() {
        use Piece::*;
        let letters = |text: &str| Letters(text.into());
        for (name, want) in [
            ("Am", vec![letters("Am")]),
            (
                "F#m7",
                vec![letters("F"), Sign(Accidental::Sharp), letters("m7")],
            ),
            ("Bb", vec![letters("B"), Sign(Accidental::Flat)]),
            ("C/Eb", vec![letters("C/E"), Sign(Accidental::Flat)]),
        ] {
            assert_eq!(pieces(name), want, "{name}");
        }
    }
}
