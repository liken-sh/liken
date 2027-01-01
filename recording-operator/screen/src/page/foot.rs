//! Sentences under the page. A session and its sound don't wait for them, so
//! they have the smallest place, and never push a row away.
use iced_winit::core::{Color, Point, Size};

use super::{
    Canvas, Layout, Sheet,
    hints::Foot,
    lane::LEFT,
    pen::{self, Side::Left},
};
use crate::{
    look,
    words::{Sentence, Tone},
};

pub const SIZE: f32 = 26.;

/// The color of a sentence of this tone.
pub fn color(tone: Tone) -> Color {
    match tone {
        Tone::Warning => look::amber(),
        Tone::Quiet => look::muted(),
        _ => look::text(),
    }
}

/// A sentence in its place, with as much of it as fits there.
#[derive(Debug, Clone, PartialEq)]
pub struct Written {
    pub text: String,
    pub at: Point,
    pub size: f32,
    pub width: f32,
    pub tone: Tone,
}

/// Whether all of these sentences are written, to their last word.
pub fn whole(written: &[Written], sentences: &[Sentence]) -> bool {
    let texts = written.iter().map(|written| &written.text);
    texts.eq(sentences.iter().map(|sentence| &sentence.text))
}

/// The sentences below this line. With room for only one line they follow each
/// other in it, and the most important one is first.
pub fn lay(sentences: &[Sentence], layout: &Layout, top: f32) -> Vec<Written> {
    let bottom = layout.height() - 32.;
    let line = look::leading(SIZE);
    let lines = ((bottom - top + 0.1) / line) as usize;
    let (mut x, mut y) = (LEFT, bottom - lines as f32 * line);
    let mut written = Vec::new();
    for sentence in sentences {
        let room = Size::new(layout.right() - x, bottom - y + 0.1);
        if room.width < 200. || room.height < line {
            break;
        }
        let text = pen::start(&sentence.text, SIZE, room);
        let size = pen::measure(&text, SIZE, room.width);
        written.push(Written {
            text,
            at: Point::new(x, y),
            size: SIZE,
            width: room.width,
            tone: sentence.tone,
        });
        if lines < sentences.len() {
            x += size.width + 40.;
        } else {
            y += (size.height / line).ceil() * line;
        }
    }
    written
}

/// The size of a sentence that needs two lines at the foot of a page with keys.
const SMALL: f32 = 20.;

/// The sentences of a page with keys, one after the other on the line with this
/// base, between these edges. When the first one is too long, it is smaller and
/// has up to this many lines for itself.
pub fn line(
    sentences: &[Sentence],
    (left, right): (f32, f32),
    base: f32,
    lines: usize,
) -> Vec<Written> {
    let mut x = left;
    let mut written = Vec::new();
    for sentence in sentences {
        let width = right - x;
        let one = Size::new(width, look::leading(SIZE) + 0.1);
        let two = Size::new(width, lines as f32 * look::leading(SMALL) + 0.1);
        let (size, room, first) = if pen::fit(&sentence.text, &[SIZE, SMALL], one) == SIZE {
            (SIZE, one, base)
        } else if written.is_empty() {
            // All lines together have the same middle as one large line.
            let middle = base - look::CAPITAL / 2. * SIZE;
            let text = pen::start(&sentence.text, SMALL, two);
            let count = pen::measure(&text, SMALL, width).height / look::leading(SMALL);
            let above = (count.round() - 1.).max(0.) * look::leading(SMALL) / 2.;
            let first = look::centered(middle, SMALL) - above;
            (SMALL, two, first)
        } else if width >= 200. {
            (SIZE, one, base)
        } else {
            break;
        };
        let text = pen::start(&sentence.text, size, room);
        let top = first - pen::baseline(&text, size);
        x += pen::measure(&text, size, width).width + 40.;
        written.push(Written {
            text,
            at: Point::new(right - width, top),
            size,
            width,
            tone: sentence.tone,
        });
    }
    written
}

impl Sheet<'_> {
    pub fn keys_at_the_foot(&self, f: &mut Canvas, foot: &Foot) {
        self.hints(f, &foot.hints);
        if let Some(pads) = &foot.pads {
            self.pads(f, pads);
        }
    }

    /// The sentences and the keys.
    pub fn foot(&self, f: &mut Canvas) {
        let u = self.layout.unit;
        let foot = self.p.fixed.foot(&self.layout);
        self.keys_at_the_foot(f, &foot);
        for sentence in foot.written {
            pen::write(
                f,
                sentence.text,
                Point::new(sentence.at.x * u, sentence.at.y * u),
                Left,
                sentence.size * u,
                (sentence.width + 1.) * u,
                color(sentence.tone),
            );
        }
    }
}
