//! Sentences under the page. A session and its sound don't wait for them, so
//! they have the smallest place, and never push a row away.
use iced_winit::core::{Color, Point, Size};

use super::{
    Canvas, Sheet,
    lane::LEFT,
    pen::{self, Side::Left},
};
use crate::{look, words::Tone};

const SIZE: f32 = 26.;

/// The color of a sentence of this tone.
fn color(tone: Tone) -> Color {
    match tone {
        Tone::Warning => look::amber(),
        Tone::Quiet => look::muted(),
        _ => look::text(),
    }
}

impl Sheet<'_> {
    /// Writes the sentences below this line. With room for only one line
    /// they follow each other in it, and the most important one is first.
    pub fn foot(&self, f: &mut Canvas, top: f32) {
        let u = self.layout.unit;
        let bottom = self.layout.size.height / u - 32.;
        let line = look::line_box(SIZE);
        let lines = ((bottom - top + 0.1) / line) as usize;
        let sentences = &self.p.fixed.words.sentences;
        let (mut x, mut y) = (LEFT, bottom - lines as f32 * line);
        for sentence in sentences {
            let room = Size::new(self.layout.right() - x, bottom - y + 0.1);
            if room.width < 200. || room.height < line {
                break;
            }
            let text = pen::start(&sentence.text, SIZE, room);
            let size = pen::measure(&text, SIZE, room.width);
            pen::write(
                f,
                text,
                Point::new(x * u, y * u),
                Left,
                SIZE * u,
                (room.width + 1.) * u,
                color(sentence.tone),
            );
            if lines < sentences.len() {
                x += size.width + 40.;
            } else {
                y += (size.height / line).ceil() * line;
            }
        }
    }

    /// The sentences of the quiet page, which are larger. Gives the edge
    /// above them.
    pub fn notices(&self, f: &mut Canvas) -> f32 {
        let u = self.layout.unit;
        let mut bottom = self.layout.size.height / u - 36.;
        let width = (self.layout.right() - LEFT).min(1792.);
        for sentence in self.p.fixed.words.sentences.iter().rev() {
            let one = Size::new(width, 44.);
            let size = pen::fit(&sentence.text, &[32., 30., 28., 26.], one);
            let room = Size::new(width, 2. * look::line_box(size) + 0.1);
            let text = pen::start(&sentence.text, size, room);
            bottom -= pen::measure(&text, size, width).height + 6.;
            pen::write(
                f,
                text,
                Point::new(LEFT * u, bottom * u),
                Left,
                size * u,
                (width + 1.) * u,
                color(sentence.tone),
            );
        }
        bottom
    }
}
