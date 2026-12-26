//! The pages without a trace: what a quiet studio has, and Unknown.
use iced_winit::core::{Point, Size};

use super::{
    Canvas, Sheet,
    lane::LEFT,
    pen::{self, Side::Left},
};
use crate::{
    look::{muted, text},
    words::Tone,
};

const TOP: f32 = 200.;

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

    /// The inputs with their numbers, and the instruments with their sounds,
    /// above this line.
    pub fn table(&self, f: &mut Canvas, bottom: f32) {
        let c = muted();
        let inputs = super::rows::mixer(self.studio.line());
        let instruments = &self.p.fixed.instruments;
        let x = if inputs.len() > 13 { 956. } else { 836. };
        let room = bottom - TOP;
        let per = if instruments.is_empty() {
            13.max(inputs.len().div_ceil(4))
        } else {
            13.max(inputs.len().div_ceil(2))
        };
        let pitch = 54f32.min(room / per as f32);
        for (i, r) in inputs.iter().enumerate() {
            let x = LEFT + 330. * (i / per) as f32;
            let y = TOP + pitch * (i % per) as f32;
            self.text(f, (x, y), &r.numbers, 26., c, Left);
            self.name(f, (x + 70., y), &r.name, 36f32.min(pitch - 2.), c, 250.);
        }
        let rows = instruments
            .iter()
            .map(|i| i.parts.len().max(1) as f32 + 1.5)
            .sum::<f32>();
        let pitch = 54f32.min(room / rows);
        let mut y = TOP;
        let size = 36f32.min(pitch - 2.);
        let right = self.layout.right();
        for ins in instruments {
            let title = ins
                .selection
                .as_ref()
                .map_or_else(|| ins.name.clone(), |s| format!("{}: {s}", ins.name));
            self.name(f, (x, y), &title, size, c, 405.);
            let ports = if ins.connected == Some(false) {
                "disconnected".into()
            } else if ins.played_from.is_empty() {
                String::new()
            } else {
                format!("played from {}", ins.played_from.join(", "))
            };
            self.name(f, (x + 420., y), &ports, 32., c, right - x - 420.);
            if ins.parts.is_empty()
                && let Some(bank) = &ins.bank
            {
                y += pitch;
                self.name(f, (x, y), bank, 32., c, 405.);
            }
            for part in &ins.parts {
                y += pitch;
                self.text(f, (x, y), part.channel.to_string(), 26., c, Left);
                self.name(f, (x + 46., y), &part.patch, size, c, 365.);
                self.name(f, (x + 420., y), &part.bank, 32., c, right - x - 420.);
            }
            y += pitch * 1.5;
        }
    }
}
