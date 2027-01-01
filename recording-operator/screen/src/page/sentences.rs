//! The pages that have only sentences, Unknown and Not ready, and the
//! sentences that need more room than the foot has. Nobody can play into a
//! studio without inputs, or record one that the screen can't see.
use iced_winit::core::{Point, Rectangle, Size};

use super::{
    Canvas, Sheet,
    foot::{Written, color},
    lane::LEFT,
    pads,
    pen::{self, Side::Left},
};
use crate::{
    look::{self, muted, text},
    words::{Sentence, Tone},
};

/// The sizes of sentences that have a place of their own.
const SIZES: [f32; 4] = [32., 30., 28., 26.];

/// The least and the usual space between two sentences.
const CLOSE: f32 = 4.;
const APART: f32 = 14.;

/// Writes the sentences below each other in this place, in the largest size at
/// which it has room for all of them. When it has none for all, each one keeps
/// at least a line.
pub fn fill(sentences: &[Sentence], place: Rectangle) -> Vec<Written> {
    let height = |text: &str, size: f32| pen::measure(text, size, place.width).height;
    let gaps = sentences.len().saturating_sub(1) as f32;
    // The space that a size leaves for each gap.
    let left = |size: f32| {
        let heights = sentences.iter().map(|one| height(&one.text, size));
        (place.height - heights.sum::<f32>()) / gaps.max(1.)
    };
    let least = if gaps > 0. { CLOSE } else { 0. };
    let size = SIZES.into_iter().find(|size| left(*size) >= least);
    let size = size.unwrap_or(SIZES[3]);
    let apart = left(size).clamp(CLOSE, APART);
    let line = look::leading(size) + apart;
    let mut y = place.y;
    let written = sentences.iter().enumerate().map(|(i, sentence)| {
        let after = line * (sentences.len() - i - 1) as f32;
        let room = Size::new(place.width, place.y + place.height - y - after + 0.1);
        let text = pen::start(&sentence.text, size, room);
        let at = Point::new(place.x, y);
        y += height(&text, size) + apart;
        Written {
            text,
            at,
            size,
            width: place.width,
            tone: sentence.tone,
        }
    });
    written.collect()
}

impl Sheet<'_> {
    /// Nobody knows what the inputs do, so the page has only what that means
    /// for the people in the room.
    pub fn unknown(&self, f: &mut Canvas) {
        let u = self.layout.unit;
        let bottom = self.layout.size.height / u - 60.;
        let width = (self.layout.right() - LEFT).min(1630.);
        let mut top = self.layout.size.height / u / 2. - 64.;
        for sentence in &self.p.fixed.words.sentences {
            let room = Size::new(width, (bottom - top).max(0.));
            let size = match sentence.tone {
                Tone::Loud => 64.,
                _ => pen::fit(&sentence.text, &[36., 26.], room),
            };
            let content = pen::start(&sentence.text, size, room);
            let height = pen::measure(&content, size, width).height;
            let color = match sentence.tone {
                Tone::Quiet => muted(),
                _ => text(),
            };
            let at = Point::new(LEFT * u, top * u);
            pen::write(f, content, at, Left, size * u, (width + 1.) * u, color);
            top += height + 14.;
        }
    }

    /// The space bar can't start a session. Says why at the end of the page,
    /// larger than below the rows.
    pub fn blocked(&self, f: &mut Canvas) {
        let u = self.layout.unit;
        // The keys have the foot, because the songs are there also without a mixer.
        let hints = self
            .p
            .fixed
            .hints
            .as_ref()
            .filter(|hints| !hints.is_empty());
        if hints.is_some() {
            self.keys_at_the_foot(f, &self.p.fixed.below(&[], &self.layout));
        }
        let below = match hints {
            Some(_) if self.p.fixed.has_squares() => pads::TOP + 12.,
            Some(_) => 108.,
            None => 36.,
        };
        let mut bottom = self.layout.size.height / u - below;
        let width = (self.layout.right() - LEFT).min(1792.);
        for sentence in self.p.fixed.words.sentences.iter().rev() {
            let one = Size::new(width, 44.);
            let size = pen::fit(&sentence.text, &SIZES, one);
            let room = Size::new(width, 2. * look::leading(size) + 0.1);
            let text = pen::start(&sentence.text, size, room);
            bottom -= pen::measure(&text, size, width).height + 6.;
            let at = Point::new(LEFT * u, bottom * u);
            let ink = color(sentence.tone);
            pen::write(f, text, at, Left, size * u, (width + 1.) * u, ink);
        }
    }
}
