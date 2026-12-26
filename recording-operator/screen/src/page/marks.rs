//! Markers and gaps span the rows but never bridge the two time scales.
use super::{
    Canvas, Sheet, divide,
    pen::{self, Side::*},
};
use crate::look::{self, amber, muted, text};

impl Sheet<'_> {
    pub fn axes(&self, f: &mut Canvas, rules: bool) {
        let rows = &self.p.rows;
        let axis = rows.axis;
        let rule = self.blend(look::RULE);
        let muted = self.blend(muted());
        if self.p.slide > 0. {
            let (span, step) = divide::scale(self.p.fixed.span);
            let n = (span / step) as usize;
            for i in 0..=n {
                let t = step * i as f64;
                let x = self.sx(t);
                if rules {
                    self.rect(f, x.min(791.), 190., 1., rows.end - 190., rule);
                }
                let label = match i {
                    0 => "0".into(),
                    _ if span == 60. && i < n => format!("{t} s"),
                    _ if span <= 7200. => {
                        format!("{}{}", t / 60., if i == n { " min" } else { "" })
                    }
                    _ => format!("{}{}", t / 3600., if i == n { " h" } else { "" }),
                };
                let side = if i == 0 {
                    Left
                } else if i == n {
                    Right
                } else {
                    Center
                };
                self.text(
                    f,
                    (x, axis),
                    label,
                    26.,
                    look::faded(muted, self.p.slide),
                    side,
                );
            }
        }
        let mut back = 5;
        while self.now - 80. * back as f32 >= self.left {
            let x = self.now - 80. * back as f32;
            if rules {
                self.rect(f, x, 190., 1., rows.end - 190., rule);
            }
            self.text(
                f,
                (x, axis),
                if back == 5 {
                    "5 s ago".into()
                } else {
                    back.to_string()
                },
                26.,
                muted,
                Center,
            );
            back += 5;
        }
        self.text(f, (self.now, axis), "now", 26., self.blend(text()), Center);
        self.text(f, (self.right, axis), "dB", 26., muted, Right);
    }

    pub fn across(&self, f: &mut Canvas) {
        let end = self.p.rows.end.max(190.);
        self.rect(
            f,
            self.now,
            182.,
            2.,
            end - 182.,
            self.blend(look::faded(text(), 0.9)),
        );
        let Some(start) = self.p.start else { return };
        let h = &self.studio.history;
        let mut occupied = Vec::new();
        let cut = self.x(start);
        if cut >= self.left && cut < self.now {
            self.rect(f, cut, 166., 2., end - 166., look::RED_TEXT);
            self.text(f, (cut - 10., 176.), "not saved", 28., muted(), Right);
            self.text(f, (cut + 12., 176.), "saved", 28., text(), Left);
            occupied.push((cut - 130., cut + 90.));
        }
        let mut label = |f: &mut Canvas, x: f32, content: &str, color, lo: f32, hi: f32| {
            let w = pen::width(content, 28.);
            for at in [x + 9., x - w - 9.] {
                if at >= lo
                    && at + w <= hi
                    && occupied
                        .iter()
                        .all(|&(a, b)| at >= b + 14. || at + w <= a - 14.)
                {
                    self.text(f, (at, 176.), content, 28., color, Left);
                    occupied.push((at, at + w));
                    return true;
                }
            }
            false
        };
        let active = h
            .interrupted
            .map(|time| (time - start, (self.p.now - time).max(0.)));
        for (t, d) in active.into_iter().chain(h.gaps.iter().rev().copied()) {
            if self.p.slide > 0. {
                self.rect(f, self.sx(t) - 2., 182., 4., end - 182., amber());
            }
            let x = self.x(start + t);
            let right = self.x(start + t + d).min(self.now);
            if right <= self.left || x >= self.now {
                continue;
            }
            let left = x.max(self.left);
            self.rect(
                f,
                left,
                182.,
                right - left,
                end - 182.,
                look::mix(amber(), self.ground, 0.25),
            );
            if x >= self.left {
                self.rect(f, x, 182., 4., end - 182., amber());
            }
            let words = if right < self.now {
                self.rect(f, right - 4., 182., 4., end - 182., amber());
                format!("{d:.1} s lost")
            } else {
                "not saved".into()
            };
            label(f, left, &words, amber(), self.left, self.now);
        }
        for m in h.markers.iter().rev() {
            let x = self.x(start + m.seconds);
            let near = x >= self.left && x <= self.now;
            for (x, lo, hi, draw, title) in [
                (x, self.left, self.now, near, true),
                (self.sx(m.seconds), 64., 792., self.p.slide > 0., !near),
            ] {
                if draw && x <= hi {
                    let top = if title && label(f, x, &m.label, text(), lo, hi) {
                        166.
                    } else {
                        190.
                    };
                    self.rect(f, x, top, 2., end - top, look::faded(text(), 0.55));
                }
            }
        }
        if self.p.slide > 0. {
            self.rect(
                f,
                self.sx(self.p.length()),
                190.,
                2.,
                end - 190.,
                look::faded(text(), 0.8),
            );
        }
    }
}
