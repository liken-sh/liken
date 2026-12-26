//! Reserve room for warnings before dividing up the staves.
use super::{
    Canvas, Sheet,
    pen::{self, Side::Left},
};
use crate::{
    look,
    studio::Status,
    words::{Tone, Words},
};
use iced_winit::core::{Color, Point, Size};

#[derive(Clone, PartialEq)]
pub struct Notice {
    text: String,
    size: f32,
    color: Color,
    pub lines: usize,
}

pub fn notices(words: &Words, table: bool, width: f32) -> Vec<Notice> {
    if matches!(words.status, Status::Unknown(_)) {
        return vec![];
    }
    let fact = words
        .fact
        .as_ref()
        .filter(|_| !table && words.status == Status::Ready);
    words
        .sentences
        .iter()
        .filter(|s| s.names.is_empty())
        .chain(fact)
        .map(|s| {
            let warning = s.tone == Tone::Warning || words.status == Status::Interrupted;
            let color = if warning { look::amber() } else { look::text() };
            (&s.text, color, 2.)
        })
        .chain(words.tuner.iter().map(|why| (why, look::muted(), 1.)))
        .map(|(text, color, most)| {
            let size = pen::fit(text, &[32., 30., 28., 26., 24.], Size::new(width, 44.));
            let room = Size::new(width, most * look::line_box(size) + 0.1);
            let text = pen::start(text, size, room);
            let lines = if pen::measure(&text, size, width).height > 44. {
                2
            } else {
                1
            };
            Notice {
                text,
                size,
                lines,
                color,
            }
        })
        .collect()
}

impl Sheet<'_> {
    pub fn foot(&self, f: &mut Canvas) {
        let u = self.layout.unit;
        let mut base = 1026.;
        for n in self.p.fixed.notes.iter().rev() {
            base -= 44. * (n.lines - 1) as f32;
            pen::write(
                f,
                &n.text,
                Point::new(64. * u, (base - n.size) * u),
                Left,
                n.size * u,
                self.layout.foot() * u,
                n.color,
            );
            base -= 44.;
        }
        let silent = &self.p.rows.silent;
        if silent.is_empty() || self.p.fade == 0. {
            return;
        }
        let c = self.blend(if self.p.fixed.early {
            look::text()
        } else {
            look::muted()
        });
        self.text(f, (64., base), "Silent", 28., c, Left);
        let mut x = 174.;
        for (i, r) in silent.iter().enumerate() {
            let remaining = self.right - x;
            let room = (remaining / (silent.len() - i) as f32).max(98.);
            if remaining < 200. && silent.len() - i > 1 {
                self.text(
                    f,
                    (x, base),
                    format!("{} more", silent.len() - i),
                    28.,
                    c,
                    Left,
                );
                break;
            }
            let w = pen::width(&r.numbers, 24.);
            self.text(f, (x, base), &r.numbers, 24., c, Left);
            self.name(f, (x + w + 9., base), &r.name, 28., c, room - w - 16.);
            x += (w + 43. + pen::width(&r.name, 28.)).min(room);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{stream::Heard, studio::Studio};

    #[test]
    fn a_long_warning_keeps_two_lines_and_its_opening_words() {
        liken_iced::font::load();
        let mut studio = Studio::default();
        let line = serde_json::json!({"state":"ready","message":"Check the mixer. ".repeat(55)});
        studio.hear(&Heard::Line(line.to_string()), 0.);
        let words = Words::of(&studio, 0.);
        let note = &notices(&words, true, 1792.)[0];
        assert_eq!(note.lines, 2);
        assert!(note.text.starts_with("Check the mixer."));
        assert!(note.text.ends_with('…'));
    }
}
