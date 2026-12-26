//! A bracket connects the parts of an instrument to its audio return.
use super::{Canvas, Sheet, pen::Side::*, rows::Row};
use crate::{
    look::{self, muted},
    score::{Staff, View},
};

impl Sheet<'_> {
    pub fn labels(&self, f: &mut Canvas, row: &Row) {
        let r = &row.input;
        let secondary = self.blend(muted());
        let ink = self.blend(self.ink);
        let tall = if r.instrument.is_some() {
            row.height
        } else {
            row.height + 8.
        };
        let size = if tall >= 100. {
            42.
        } else if r.instrument.is_some() {
            36f32.min(tall - 12.)
        } else {
            36f32.min(tall - 2.)
        };
        let base = row.y + row.height / 2. + size * 0.33;
        let fault = if row.fault {
            self.blend(look::amber())
        } else {
            ink
        };
        self.text(f, (64., base), &r.numbers, 26f32.min(size), secondary, Left);
        self.name(f, (134., base), &r.name, size, fault, 208.);
        let y = row.base();
        let rule = self.blend(look::RULE);
        if self.p.slide > 0. {
            self.rect(f, 352., y, 440., 1., rule);
        }
        self.rect(f, self.left, y, self.now - self.left, 1., rule);

        let Some(index) = r.instrument else { return };
        let ins = &self.p.fixed.instruments[index];
        let single = ins.parts.is_empty();
        let total = row.played;
        let mut label = if single {
            ins.bank.clone()
        } else {
            ins.selection.clone()
        }
        .unwrap_or_else(|| ins.name.clone());
        if total > row.staves.len() {
            label.push_str(&format!(", {} of {total}", row.staves.len()));
        }
        let title = row.top + 29.;
        self.name(f, (104., title), &label, 28., secondary, 238.);
        if !single {
            self.text(f, (self.now + 46., title), "L", 24., secondary, Center);
            self.text(f, (self.right - 6., title), "R", 24., secondary, Center);
        }
        for staff in &row.staves {
            let size = if staff.small { 22. } else { 32. };
            let base = staff.y + staff.height.min(64.) / 2. + size * 0.33;
            let part = ins.parts.iter().find(|p| p.channel == staff.channel);
            let name = part
                .map(|p| p.patch.as_str())
                .or(ins.selection.as_deref())
                .unwrap_or(&ins.name);
            self.name(f, (104., base), name, size, ink, 240.);
            if !single {
                self.text(
                    f,
                    (64., base),
                    staff.channel.to_string(),
                    size.min(26.),
                    secondary,
                    Left,
                );
                if let Some(p) = part {
                    let y = (staff.y + staff.height / 2.).round();
                    let x = self.now + 46.;
                    let pan = (p.pan as f32 + 64.).clamp(0., 127.);
                    let h = ((staff.height - 2.).min(30.) * p.level as f32 / 127.).max(6.);
                    self.rect(f, x, y, 88., 1., rule);
                    self.rect(f, x + 88. * pan / 127. - 2.5, y - h / 2., 5., h, ink);
                }
            }
            let mut y = staff.y + staff.height + 20.;
            for (lane, on) in [("pedal", staff.pedal), ("wheel", staff.wheel)] {
                if on {
                    self.text(f, (340., y), lane, 24., secondary, Right);
                    y += 24.;
                }
            }
        }
        let color = look::faded(secondary, 0.8);
        let bottom = row.y + row.height;
        self.rect(f, 51., row.top + 6., 3., bottom - row.top - 6., color);
        for y in [row.top + 6., bottom - 3.] {
            self.rect(f, 54., y, 6., 3., color);
        }
    }

    pub fn music(&self, f: &mut Canvas, row: &Row, session: bool) {
        let view = View {
            unit: self.layout.unit,
            left: self.left,
            right: self.now,
            fade: self.p.fade,
            now: self.p.now,
            span: self.p.fixed.span,
            start: self.p.start,
            background: self.ground,
        };
        let score = &self.studio.history.score;
        let voices = score.parts(&row.input.name);
        for staff in &row.staves {
            let Some(voice) = voices.iter().find(|p| p.channel == staff.channel) else {
                continue;
            };
            let staff = Staff {
                y: staff.y,
                height: staff.height,
                title: row.top + 29.,
                pedal: staff.pedal,
                wheel: staff.wheel,
            };
            if session {
                voice.session(f, view, staff);
            } else {
                voice.detail(f, view, staff);
            }
        }
        if !session
            && let Some(start) = self.p.start
            && let Some(first) = row.staves.first()
        {
            // The staff is already dim before the first sample. Use that
            // same tone for later intervals heard only by the listener.
            for &(from, to) in score.live(&row.input.name) {
                let left = self.x(from.max(start)).max(self.left);
                let right = self.x(to.unwrap_or(self.p.now));
                self.rect(
                    f,
                    left,
                    first.y,
                    right - left,
                    row.y - first.y,
                    look::faded(self.ground, 0.55),
                );
            }
        }
    }
}
