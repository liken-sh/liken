//! Each side of a stereo pair grows away from its centre line.
use super::{
    Canvas, Sheet, minutes,
    pen::{self, Side::*},
    rows::Row,
};
use crate::{
    look::{self, amber, muted, text},
    meter::{self, Mark},
    studio::Status,
};
use iced_winit::core::Color;

impl Row {
    fn tall(&self) -> f32 {
        if self.input.tracks.len() == 2 {
            self.height / 2.
        } else {
            self.height
        }
    }
    pub fn base(&self) -> f32 {
        (self.y + self.tall()).round()
    }
}

// Only a change of height, tone, or a hole in the stream ends a run.
#[derive(Default, Clone, Copy)]
struct Run {
    x: f32,
    end: f32,
    height: f32,
    color: Color,
}

impl Run {
    fn add(&mut self, x: f32, end: f32, height: f32, color: Color, flush: impl FnOnce(&Run)) {
        if self.end == x && height == self.height && color == self.color {
            self.end = end;
            return;
        }
        if self.height > 0. {
            flush(self);
        }
        *self = Run {
            x,
            end,
            height,
            color,
        };
    }
}

impl Sheet<'_> {
    fn bar(&self, f: &mut Canvas, row: &Row, up: bool, run: &Run) {
        let y = if up {
            row.base() - run.height
        } else {
            row.base()
        };
        self.rect(f, run.x, y, run.end - run.x, run.height, run.color);
    }

    pub fn past(&self, f: &mut Canvas, row: &Row) {
        for (side, &i) in row.input.tracks.iter().enumerate() {
            let Some(sound) = self
                .studio
                .history
                .tracks
                .get(&self.studio.line().tracks[i].name)
            else {
                continue;
            };
            let mut clips = Vec::new();
            let mut runs = [Run::default(), Run::default()];
            let mut means = Vec::with_capacity(220);
            for (k, c) in sound.columns(self.p.fixed.span).iter().enumerate() {
                let Some(peak) = c.peak else { continue };
                let x = 352. + 2. * k as f32;
                if peak >= -0.1 {
                    clips.push(x);
                }
                for (j, db) in [peak, c.rms().unwrap_or(peak)].into_iter().enumerate() {
                    let color = if j == 0 { look::track() } else { look::LIGHT };
                    runs[j].add(
                        x,
                        x + 2.,
                        (meter::along(db) * row.tall()).round(),
                        color,
                        |run| {
                            if j == 0 {
                                self.bar(f, row, side == 0, run)
                            } else {
                                means.push(*run)
                            }
                        },
                    );
                }
            }
            self.bar(f, row, side == 0, &runs[0]);
            means.push(runs[1]);
            for run in means {
                self.bar(f, row, side == 0, &run);
            }
            for x in clips {
                self.rect(f, x, row.y, 5., row.height, look::RED_TEXT);
            }
        }
    }

    pub fn sound(&self, f: &mut Canvas, row: &Row) {
        let h = &self.studio.history;
        let saved = self.p.start.is_some();
        let mut clipped = false;
        let mut clipping = false;
        let mut peak = None;
        let mut quiet = f64::NEG_INFINITY;
        let mut clips = Vec::new();
        for (side, &i) in row.input.tracks.iter().enumerate() {
            let reading = self.p.readings[i];
            let Some(sound) = h.tracks.get(&self.studio.line().tracks[i].name) else {
                continue;
            };
            clipped |= sound.clipped;
            clipping |= reading.mark == Mark::Clipping;
            if let Mark::Peak(n) = reading.mark {
                peak = peak.max(Some(n));
            }
            if let Some(t) = sound.quiet_since {
                quiet = quiet.max(t);
            }
            let mut runs = [Run::default(), Run::default()];
            let mut means = Vec::with_capacity(220);
            let up = side == 0;
            for sample in sound
                .detail
                .iter()
                .rev()
                .take_while(|s| self.x(s.at) > self.left)
            {
                let end = self.x(sample.at).min(self.now);
                let x = (end - 4.).max(self.left);
                if end <= x {
                    continue;
                }
                let kept = saved && sample.saved;
                if kept && sample.peak >= -0.1 {
                    clips.push(x);
                }
                let tones = if kept {
                    [look::track(), look::LIGHT]
                } else {
                    [
                        look::RULE,
                        if saved {
                            Color::from_rgb8(91, 97, 105)
                        } else {
                            Color::from_rgb8(115, 122, 130)
                        },
                    ]
                };
                let fade = if saved {
                    1.
                } else {
                    (0.15 + 0.85 * (x - self.left) / ((self.now - self.left) * 0.7)).min(1.)
                };
                for (j, db) in [sample.peak, sample.rms.unwrap_or(sample.peak)]
                    .into_iter()
                    .enumerate()
                {
                    let color = look::mix(tones[j], self.ground, fade * self.p.fade);
                    let k = (meter::along(db) * row.tall()).round();
                    // Detail runs accumulate from right to left.
                    runs[j].add(-end, -x, k, color, |r| {
                        if j == 0 {
                            self.bar(f, row, up, &r.reversed())
                        } else {
                            means.push(r.reversed())
                        }
                    });
                }
            }
            self.bar(f, row, up, &runs[0].reversed());
            means.push(runs[1].reversed());
            for run in means {
                self.bar(f, row, up, &run);
            }
            let tall = row.tall();
            let y = |level: f32| {
                row.base()
                    + if up {
                        -(level * tall).round()
                    } else {
                        (level * tall).round()
                    }
            };
            let bar = self.blend(if self.p.status() == Status::Recording {
                look::fill()
            } else {
                muted()
            });
            self.rect(
                f,
                self.now + 6.,
                y(reading.level).min(row.base()),
                14.,
                (reading.level * tall).round(),
                bar,
            );
            if reading.hold > 0. {
                self.rect(
                    f,
                    self.now + 6.,
                    y(reading.hold) - if up { 3. } else { 0. },
                    14.,
                    3.,
                    self.blend(text()),
                );
            }
        }
        for x in clips {
            self.rect(
                f,
                x,
                row.y,
                6f32.min(self.now - x),
                row.height,
                look::RED_TEXT,
            );
        }
        let height = row.height
            + if row.input.instrument.is_none() {
                8.
            } else {
                0.
            };
        let size = if height >= 100. {
            42.
        } else {
            34f32.min(height - 8.)
        };
        let mid = row.y + row.height / 2.;
        if row.fault {
            let warning = if row.input.instrument.is_some()
                && h.score.no_sound(&row.input.name, self.p.now)
            {
                "keys, but no sound".to_owned()
            } else {
                format!("no signal for {}", minutes(self.p.now - quiet))
            };
            let w = pen::width(&warning, size);
            self.rect(
                f,
                self.now - w - 28.,
                mid - height.min(42.) / 2.,
                w + 24.,
                height.min(42.),
                self.ground,
            );
            self.text(
                f,
                (self.now - 16., mid + size * 0.33),
                warning,
                size,
                self.blend(amber()),
                Right,
            );
        }
        if clipping {
            let h = height.min(40.);
            self.rect(
                f,
                self.right - 80.,
                mid - h / 2.,
                80.,
                h,
                self.blend(look::RED),
            );
            // The embedded family has only a regular upright face.
            for dx in [-1., 0., 1.] {
                self.text(
                    f,
                    (self.right - 40. + dx, mid + h / 4.),
                    "CLIP",
                    h * 0.75,
                    self.blend(Color::WHITE),
                    Center,
                );
            }
        } else {
            let value = peak.map_or("–".into(), |n| n.to_string().replace('-', "−"));
            self.text(
                f,
                (self.right, mid + size * 0.33),
                value,
                size,
                self.blend(if row.fault { amber() } else { self.ink }),
                Right,
            );
            if saved && clipped {
                self.rect(f, self.now + 6., row.y, 14., 6., look::RED_TEXT);
            }
        }
    }
}

impl Run {
    fn reversed(&self) -> Self {
        Self {
            x: -self.end,
            end: -self.x,
            ..*self
        }
    }
}
