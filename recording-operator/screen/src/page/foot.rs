//! Sentences under the page. A session and its sound don't wait for them, so
//! they have the smallest place, and never push a row away.
use iced_winit::core::{Color, Point, Size};

use super::{
    Canvas, Layout, Sheet,
    lane::LEFT,
    pen::{self, Side::Left},
};
use crate::{
    look,
    words::{Sentence, Tone},
};

const SIZE: f32 = 26.;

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
    let line = look::line_box(SIZE);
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

impl Sheet<'_> {
    pub fn written(&self, f: &mut Canvas) {
        let u = self.layout.unit;
        for sentence in self.p.fixed.written(&self.layout) {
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
