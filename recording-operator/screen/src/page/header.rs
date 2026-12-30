//! The state, the clock and the key, and the frame that they belong to.
//!
//! A closed solid frame means that sound is being saved. No other state has
//! one, so the frame alone answers that from across the room.
use iced_winit::core::{Color, Rectangle, Size};

use super::{
    Canvas, Layout, Sheet,
    lane::{FROM, LEFT},
    pen::{self, Side::*},
};
use crate::{
    look::{self, amber, muted, text},
    studio::Status,
    words::{Tile, Tone, Words},
};

/// The height of the header, and the width of the frame's other sides.
const BAND: f32 = 96.;
const SIDE: f32 = 28.;

/// The width of a frame that says only that the room is being saved.
const THIN: f32 = 8.;

/// The least space between the state and the clock.
const APART: f32 = 32.;

/// The length of a dash with the gap after it, and the part that is filled.
const DASH: f32 = 160.;
const FILLED: f32 = 0.6;

/// The left edge of the clock, over the start of the time axis.
const CLOCK: f32 = FROM;

/// The dashes along a side of this length. Both ends have one, so that the
/// corners are filled.
fn dashes(length: f32) -> Vec<(f32, f32)> {
    let count = (length / DASH).round().max(1.);
    let step = length / (count - 1. + FILLED);
    (0..count as usize)
        .map(|i| (i as f32 * step, step * FILLED))
        .collect()
}

/// The size of the state and the clock, and of the key with what it does.
const STATE: f32 = 58.;
const KEY: f32 = 33.;

/// The sizes of the sentence beside the state, and of the tiles.
const FACT: [f32; 3] = [33., 30., 26.];
const TILES: [f32; 2] = [33., 26.];

/// The width of a tile with the gap beside it.
fn tile(tile: &Tile, size: f32) -> f32 {
    pen::width(&tile.text, size) + 56.
}

/// The left edges of the label and of the space bar. The pad that does the same is
/// between them.
fn key(right: f32, action: &str, pad: Option<&str>) -> (f32, f32) {
    let label = right - pen::width(action, KEY);
    let pad = pad.map_or(0., |pad| pen::width(pad, KEY) + 14.);
    (label, label - pad - pen::width("space", KEY) - 48.)
}

/// Moves the tiles that the header has no room for into the sentences below
/// the page, and gives the size of the others. The state and what it means
/// always have their room.
pub fn arrange(words: &mut Words, clock: Option<&str>, layout: &Layout) -> f32 {
    let right = match &words.action {
        Some(action) => key(layout.right(), action, words.pad.as_deref()).1 - 40.,
        None => layout.right(),
    };
    let clock = clock.map_or(0., |clock| pen::width(clock, STATE) + 40.);
    // What became of the last session can lose its middle.
    let fact = words.fact.as_ref().filter(|fact| fact.tone != Tone::Quiet);
    let fact = fact.map_or(0., |fact| pen::width(&fact.text, FACT[0]) + 40.);
    let room = right - CLOCK - clock - fact;
    let fits = |size: f32| {
        let mut width = 0.;
        let fits = |shown: &&Tile| {
            width += tile(shown, size);
            width <= room
        };
        words.tiles.iter().take_while(fits).count()
    };
    let sizes = TILES.map(|size| (size, fits(size)));
    let (size, count) = match sizes {
        [large, small] if small.1 > large.1 => small,
        [large, _] => large,
    };
    let below = words.tiles.split_off(count);
    let below = below.iter().filter_map(Tile::sentence);
    words.sentences.splice(..0, below.collect::<Vec<_>>());
    size
}

impl Sheet<'_> {
    pub fn frame(&self, f: &mut Canvas) {
        let u = self.layout.unit;
        let (width, height) = (self.layout.size.width / u, self.layout.size.height / u);
        match self.p.status() {
            Status::Ready | Status::Starting => {}
            Status::Recording if self.p.fixed.words.between => {
                for x in [0., width - THIN] {
                    self.rect(f, x, 0., THIN, height, look::RED);
                }
                for y in [0., height - THIN] {
                    self.rect(f, 0., y, width, THIN, look::RED);
                }
            }
            Status::Recording => {
                let red = look::RED;
                self.rect(f, 0., 0., width, BAND, red);
                self.rect(f, 0., height - SIDE, width, SIDE, red);
                for x in [0., width - SIDE] {
                    self.rect(f, x, BAND, SIDE, height - BAND - SIDE, red);
                }
            }
            Status::Interrupted => self.rect(f, 0., 0., width, BAND, amber()),
            Status::Stopping => self.dashed(f, (width, height), look::RED),
            Status::Unknown(_) => self.dashed(f, (width, height), amber()),
        }
    }

    fn dashed(&self, f: &mut Canvas, (width, height): (f32, f32), color: Color) {
        for (x, long) in dashes(width) {
            self.rect(f, x, 0., long, SIDE, color);
            self.rect(f, x, height - SIDE, long, SIDE, color);
        }
        for (y, long) in dashes(height) {
            self.rect(f, 0., y, SIDE, long, color);
            self.rect(f, width - SIDE, y, SIDE, long, color);
        }
    }

    pub fn header(&self, f: &mut Canvas) {
        let fixed = &self.p.fixed;
        let words = &fixed.words;
        // The ground of the header, and the colors of its text.
        let (ground, ink, soft) = match words.status {
            Status::Recording if !words.between => (look::RED, Color::WHITE, Color::WHITE),
            Status::Interrupted => (amber(), self.ground, self.ground),
            _ => (self.ground, text(), muted()),
        };
        let dashed = matches!(words.status, Status::Stopping | Status::Unknown(_));
        let base = if dashed { 86. } else { 70. };
        let mut left = LEFT;
        if ground == look::RED {
            let u = self.layout.unit;
            let dot = Rectangle {
                x: LEFT * u,
                y: (base - look::CAPITAL / 2. * STATE - 15.) * u,
                width: 30. * u,
                height: 30. * u,
            };
            f.fill(&look::rounded(dot, 15. * u), ink);
            left += 44.;
        }
        let state = if words.blocked { amber() } else { ink };
        // A state that control wrote can be longer than those of the screen.
        let room = CLOCK - APART - left;
        self.name(f, (left, base), &words.state, STATE, state, room);

        let right = match &words.action {
            Some(action) => self.key(f, action, base - 11., (ground, ink, soft)) - 40.,
            None => self.layout.right(),
        };
        let mut x = CLOCK;
        if let Some(clock) = &fixed.clock {
            self.text(f, (x, base), clock, STATE, ink, Left);
            x += pen::width(clock, STATE) + 40.;
        }
        let end = self.tiles(f, right, base - 22.);
        if let Some(fact) = &words.fact {
            let color = match fact.tone {
                Tone::Warning => amber(),
                Tone::Quiet => soft,
                _ => ink,
            };
            let room = Size::new(end - x, f32::INFINITY);
            let size = pen::fit(&fact.text, &FACT, room);
            self.name(f, (x, base), &fact.text, size, color, end - x);
        }
    }

    /// Draws the space bar with what it does, and gives its left edge.
    fn key(
        &self,
        f: &mut Canvas,
        action: &str,
        base: f32,
        (ground, ink, soft): (Color, Color, Color),
    ) -> f32 {
        let u = self.layout.unit;
        let pad = self.p.fixed.words.pad.as_deref();
        let (label, x) = key(self.layout.right(), action, pad);
        let end = x + pen::width("space", KEY) + 32.;
        if let Some(pad) = pad {
            // A ground with a color has only one ink.
            let ink = if ground == self.ground {
                look::HAND
            } else {
                ink
            };
            self.text(f, (end + 16., base), pad, KEY, ink, Left);
        }
        self.text(f, (label, base), action, KEY, soft, Left);
        let cap = Rectangle {
            x: x * u,
            y: (base - 34.) * u,
            width: (end - x) * u,
            height: 48. * u,
        };
        self.cap(f, cap, (8., 2.5), soft, ground);
        self.text(f, (x + 16., base), "space", KEY, ink, Left);
        x
    }

    /// Draws the outline of a key on a ground, with this radius and width.
    pub fn cap(
        &self,
        f: &mut Canvas,
        cap: Rectangle,
        (radius, width): (f32, f32),
        edge: Color,
        ground: Color,
    ) {
        let u = self.layout.unit;
        let line = (width * u).max(1.);
        f.fill(&look::rounded(cap, radius * u), edge);
        f.fill(&look::rounded(cap.shrink(line), (radius - 2.) * u), ground);
    }

    /// Draws the tiles before the key, and gives the left edge of the last.
    /// The most important one is at the right.
    fn tiles(&self, f: &mut Canvas, right: f32, middle: f32) -> f32 {
        let size = self.p.fixed.tile;
        let dark = look::background(Status::Recording);
        let mut x = right;
        for shown in &self.p.fixed.words.tiles {
            let width = tile(shown, size) - 16.;
            let u = self.layout.unit;
            let shape = Rectangle {
                x: (x - width) * u,
                y: (middle - 32.) * u,
                width: width * u,
                height: 64. * u,
            };
            let (ground, ink) = match shown.over {
                true => (dark, amber()),
                false => (amber(), dark),
            };
            // An amber tile needs an edge in an amber header.
            f.fill(&look::rounded(shape, 6. * u), dark);
            let line = (4. * u).max(1.);
            f.fill(&look::rounded(shape.shrink(line), 3. * u), ground);
            let base = look::centered(middle, size);
            self.text(f, (x - width / 2., base), &shown.text, size, ink, Center);
            x -= width + 16.;
        }
        x
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{stream::Heard, studio::Studio};

    /// The state wins. The first faults are in the header as far as it has room, and
    /// the next one is at the start of the foot.
    #[test]
    fn a_fault_is_in_the_header_or_below_the_page() {
        liken_iced::font::load();
        let studio = |state: &str, muted: bool| {
            let line = format!(
                r#"{{"state":"{state}","session":{{"name":"a","seconds":4300,"gaps":3,
                "free_seconds":1200}},"message":"The cable is out","muted":{muted},
                "instruments":[{{"name":"organ","saving":false}}]}}"#
            );
            let mut studio = Studio::default();
            studio.hear(&Heard::Line(line), 0.0);
            studio
        };
        let time = "1:11:40";
        // The number of tiles that the header has room for.
        for ((width, height, state, muted, [without, with]), pad) in [
            (1920., 1080., "recording", false, [3, 2]),
            (1920., 1080., "recording", true, [2, 2]),
            (1920., 1080., "interrupted", false, [1, 1]),
            (1366., 768., "interrupted", false, [1, 1]),
            (1080., 1920., "interrupted", false, [0, 0]),
            (1080., 1920., "stopping", false, [0, 0]),
        ]
        .into_iter()
        .flat_map(|case| [(case, None), (case, Some("pad 5"))])
        {
            let studio = studio(state, muted);
            let layout = Layout::new(Size::new(width, height));
            let mut all = Words::of(&studio, 0.5);
            all.pad = pad.map(Into::into);
            let mut words = all.clone();
            let size = arrange(&mut words, Some(time), &layout);
            let name = format!("{state} at {width} with {pad:?}: {words:?}");

            let shown = words.tiles.len();
            assert_eq!(shown, if pad.is_some() { with } else { without }, "{name}");
            assert_eq!(words.tiles, all.tiles[..shown], "{name}");
            let below = all.tiles[shown..].iter().filter_map(Tile::sentence);
            let foot: Vec<_> = below.chain(all.sentences.clone()).collect();
            assert_eq!(words.sentences, foot, "{name}");

            // What is in the header, from the right to the left.
            let key = words.action.as_deref();
            let right = key.map_or(layout.right(), |does| {
                self::key(layout.right(), does, pad).1
            });
            let left = |tiles: &[Tile], size: f32| {
                right - tiles.iter().map(|one| tile(one, size)).sum::<f32>()
            };
            let fact = words.fact.as_ref().filter(|fact| fact.tone != Tone::Quiet);
            let fact = fact.map_or(0., |fact| pen::width(&fact.text, FACT[0]));
            let end = CLOCK + pen::width(time, STATE) + fact;
            assert!(
                shown == 0 || end + 40. <= left(&words.tiles, size),
                "{name}"
            );
            if let Some(more) = all.tiles.get(..=shown) {
                assert!(
                    end + 100. > left(more, TILES[1]),
                    "room for one more: {name}"
                );
            }
        }
    }

    #[test]
    fn a_dashed_side_reaches_both_of_its_ends() {
        for length in [1080., 1600., 1920., 3456.] {
            let dashes = dashes(length);
            let (at, long) = dashes[dashes.len() - 1];
            assert_eq!(dashes[0].0, 0.);
            assert!((at + long - length).abs() < 0.01, "{length}");
            assert!(dashes.len() > 2);
        }
    }
}
