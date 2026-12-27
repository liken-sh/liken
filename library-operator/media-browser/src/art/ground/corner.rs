// The top right corner of a title's page, where the browser's strip draws the
// clock, the glass, and the people over the art. The strip is at one place on
// every screen, so the art gives way to it and not the other way around.
//
// The words there are light or dark. Where the art reads with neither, the art
// behind the words gives up what is in their way, and only that. Behind light
// words the bright parts come down, and behind dark words the dark parts come
// up, each in its own color and by no more than the words need. The rest of
// the art stays as it is, so a flat color beside a hard shape has no cloud on
// it. The change runs out softly around the words, and the words take the
// color whose change shows least. About half of all art needs no change. The
// change is a part of the picture and not a layer over it, so nothing adds to
// it.

use std::ops::Range;

use image::RgbImage;

use super::Shape;
use super::layout::{FRAME, Layout, ramp};
use super::readable::contrast;
use super::scale::{Part, Rows};
use super::tone::{self, Light, Roots};

// The rows the strip's parts stand on, and the columns they take, counted from
// the right edge of the frame, in logical pixels. The columns hold the clock,
// the glass, and two people. A person's circle is a disc of its own and reads
// over anything, so a third one can stand past them.
const DOWN: Range<f32> = 88.0..126.0;
const IN: Range<f32> = 90.0..390.0;

// How far past those columns and rows the change runs out.
const ACROSS: f32 = 330.0;
const BELOW: f32 = 160.0;

// The luminance of the light words and of the dark ones, as `look::Ink` has
// them. A tint moves the dark ones by less than this rounds to.
const LIGHT: f32 = 0.807;
const DARK: f32 = 0.0106;

// The contrast that large text needs, and the share of the pixels behind the
// words that may miss it.
const CONTRAST: f32 = 3.0;
const MISSED: f32 = 0.01;

// The band of `OKLab` lightness next to the limit that takes the art past it.
// The art keeps its light and shade there, only flatter, where a plain limit
// would leave one flat color.
const BAND: f32 = 0.12;

// The most a limit moves. The words read on any art well before this.
const MOST: f32 = 0.7;

// How much more a lift of the dark parts shows than the same move of the
// bright ones. A dimmed light looks like less light, and a lifted black looks
// like fog.
const FOG: f32 = 1.6;

// Every second pixel each way is enough to read what is behind the words, and
// every tenth is enough to see how much of the picture a change shows on.
const EVERY: usize = 2;
const AROUND: usize = 10;

// The lightness the art behind the words may have.
#[derive(Clone, Copy, Debug, PartialEq)]
enum Limit {
    // Light words need art no lighter than this.
    Under(f32),
    // Dark words need art no darker than this.
    Over(f32),
}

impl Limit {
    // One color inside the limit. Darker is less light on the same thing, so
    // the hue and the strength of the color stay. Lighter is a veil of white
    // over it, which is all a black can take.
    #[inline]
    fn held(self, roots: Roots) -> Roots {
        let [light, ..] = tone::lab(roots);
        match self {
            Self::Under(most) if light > most - BAND => {
                let band = most - BAND;
                let held = band + (light - band) * BAND / (1.0 - band);
                roots.map(|root| root * held / light)
            }
            Self::Over(least) if light < least + BAND => {
                let held = least + light * BAND / (least + BAND);
                roots.map(|root| root + held - light)
            }
            _ => roots,
        }
    }
}

/// What the art behind the strip gives up.
pub(super) struct Corner {
    limit: Limit,
    // The page's width and the size of one logical pixel.
    width: f32,
    unit: f32,
}

impl Corner {
    /// The change this art needs, and nothing where the words read on it as it
    /// is. The corner is read at the frame's logical size, so a title has one
    /// answer on every panel.
    pub(super) fn of(
        art: &RgbImage,
        part: Part,
        layout: &Layout,
        (width, height): (f32, f32),
        shape: Shape,
    ) -> Option<Self> {
        if shape == Shape::Card {
            return None;
        }
        let unit = height / FRAME;
        let corner = Region {
            art,
            part,
            layout,
            unit,
        };
        let behind = corner.read(&IN, &DOWN, EVERY);
        let behind: Vec<Roots> = behind.into_iter().map(|(_, roots)| roots).collect();
        let around = corner.read(&(0.0..IN.end + ACROSS), &(0.0..DOWN.end + BELOW), AROUND);
        let under = |moved: f32| Limit::Under(1.0 - moved);
        let light = least(&behind, under, LIGHT);
        let dark = least(&behind, Limit::Over, DARK);
        if light == 0.0 || dark == 0.0 {
            return None;
        }
        let limits = [under(light), Limit::Over(dark)];
        let limit = limits
            .into_iter()
            .min_by(|one, other| showing(&around, *one).total_cmp(&showing(&around, *other)))?;
        Some(Self { limit, width, unit })
    }

    /// Change one row of the art, which starts at this column of the page.
    pub(super) fn soften(&self, row: &mut [Light], start: usize, y: usize) {
        let down = y as f32 / self.unit;
        if away(down, &DOWN) >= BELOW {
            return;
        }
        let reach = ((IN.end + ACROSS) * self.unit).min(self.width);
        let first = ((self.width - reach) as usize).saturating_sub(start);
        for (at, light) in row.iter_mut().enumerate().skip(first) {
            let right = (self.width - (start + at) as f32) / self.unit;
            let share = near(right, down);
            let roots = tone::roots(*light);
            let held = self.limit.held(roots);
            if share > 0.0 && held != roots {
                *light = tone::shown(toward(roots, held, share));
            }
        }
    }
}

// This share of the way from one color to another.
fn toward(from: Roots, to: Roots, share: f32) -> Roots {
    std::array::from_fn(|part| from[part] + (to[part] - from[part]) * share)
}

// How far this place is outside a range.
fn away(at: f32, range: &Range<f32>) -> f32 {
    (range.start - at).max(at - range.end).max(0.0)
}

// How much of the change a place takes: all of it behind the words, and less
// the further away it is.
fn near(right: f32, down: f32) -> f32 {
    let away = (away(right, &IN) / ACROSS).hypot(away(down, &DOWN) / BELOW);
    ramp(away, (1.0, 0.0))
}

// The art of a page, read at the frame's logical size.
struct Region<'a> {
    art: &'a RgbImage,
    part: Part,
    layout: &'a Layout,
    unit: f32,
}

impl Region<'_> {
    // The colors of the art in these columns, counted from the right edge, and
    // these rows, one for each block this many pixels wide and high. Each has
    // the share of the change that its place takes.
    fn read(&self, across: &Range<f32>, down: &Range<f32>, every: usize) -> Vec<(f32, Roots)> {
        let step = every as f32;
        let columns = ((across.end - across.start) / step) as usize;
        let rows = (self.layout.rows as f32 / self.unit / step).round() as usize;
        let source = self.part.width * self.unit / self.layout.columns.len() as f32;
        let part = Part {
            x: self.part.x + (self.part.width - across.end * source).max(0.0),
            width: (across.end - across.start) * source,
            ..self.part
        };
        let mut scaled = Rows::new(self.art, part, columns, rows);
        let mut read = Vec::new();
        for row in (down.start / step) as usize..((down.end / step) as usize).min(rows) {
            let place = (row as f32 + 0.5) * step;
            for (column, light) in scaled.row(row).as_chunks::<3>().0.iter().enumerate() {
                let right = across.end - (column as f32 + 0.5) * step;
                read.push((near(right, place), tone::roots(*light)));
            }
        }
        read
    }
}

// How much of the picture this limit changes: the distance each color moves in
// `OKLab`, by the share its place takes.
fn showing(around: &[(f32, Roots)], limit: Limit) -> f32 {
    let weight = match limit {
        Limit::Under(_) => 1.0,
        Limit::Over(_) => FOG,
    };
    let moved: f32 = around
        .iter()
        .map(|(share, roots)| {
            let [from, to] = [*roots, limit.held(*roots)].map(tone::lab);
            share * (to[0] - from[0]).hypot((to[1] - from[1]).hypot(to[2] - from[2]))
        })
        .sum();
    moved * weight
}

// The least move of a limit at which words of this luminance read on the art
// behind them. A stricter limit never reads worse, so each step halves the
// range.
fn least(behind: &[Roots], limit: impl Fn(f32) -> Limit, ink: f32) -> f32 {
    let reads = |moved: f32| {
        let limit = limit(moved);
        let missed = behind
            .iter()
            .filter(|roots| {
                let held = tone::shown(limit.held(**roots)).map(|part| part.clamp(0.0, 1.0));
                contrast(tone::luminance(held), ink) < CONTRAST
            })
            .count();
        missed as f32 <= MISSED * behind.len() as f32
    };
    if reads(0.0) {
        return 0.0;
    }
    let (mut low, mut high) = (0.0, MOST);
    for _ in 0..6 {
        let middle = (low + high) / 2.0;
        match reads(middle) {
            true => high = middle,
            false => low = middle,
        }
    }
    high
}

/// Whether the strip's words on this composed page are dark. It is read back
/// from the page's own pixels, as the page's color is, so the disk cache
/// stores nothing beside them.
pub(super) fn pale(rgba: &[u8], width: u32, height: u32) -> bool {
    let unit = height as f32 / FRAME;
    let (width, linear) = (width as usize, tone::linear());
    let row = |at: f32| (at * unit) as usize;
    let across = width.saturating_sub(row(IN.end))..width.saturating_sub(row(IN.start));
    let mut worst = [(0_usize, f32::MAX); 2];
    for line in rgba
        .chunks_exact(width * 4)
        .take(row(DOWN.end))
        .skip(row(DOWN.start))
        .step_by(EVERY)
    {
        for [red, green, blue, _] in line.as_chunks::<4>().0[across.clone()]
            .iter()
            .step_by(EVERY)
        {
            let light = tone::luminance([red, green, blue].map(|code| linear[*code as usize]));
            for ((read, least), ink) in worst.iter_mut().zip([LIGHT, DARK]) {
                let contrast = contrast(light, ink);
                *read += usize::from(contrast >= CONTRAST);
                *least = least.min(contrast);
            }
        }
    }
    let [light, dark] = worst;
    dark > light
}
