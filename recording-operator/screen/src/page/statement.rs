//! The state and the clock stay on one baseline even when the rows move.
use super::{
    Canvas, Sheet,
    pen::{self, Side::*},
};
use crate::{
    look::{self, amber, muted, text},
    studio::Status,
    words::Tone,
};
use iced_widget::canvas::Path;
use iced_winit::core::{Point, Rectangle, Size};

pub fn disk(seconds: f64) -> String {
    if seconds < 3600. {
        format!("{} min of disk free", (seconds / 60.).max(0.) as u64)
    } else {
        format!("{} h of disk free", (seconds / 3600.) as u64)
    }
}

impl Sheet<'_> {
    fn key(&self, f: &mut Canvas, action: &str) {
        let x = self.right - pen::width(action, 32.);
        let w = pen::width("space", 30.) + 28.;
        let u = self.layout.unit;
        let cap = Rectangle {
            x: (x - w - 14.) * u,
            y: 91. * u,
            width: w * u,
            height: 44. * u,
        };
        f.fill(
            &look::rounded(cap.expand(u), 8. * u),
            look::faded(muted(), 0.7),
        );
        f.fill(&look::rounded(cap.shrink(u), 6. * u), self.ground);
        self.text(f, (x - w, 123.), "space", 30., text(), Left);
        self.text(f, (x, 124.), action, 32., muted(), Left);
    }

    pub fn header(&self, f: &mut Canvas) {
        let fixed = &self.p.fixed;
        let words = &fixed.words;
        let u = self.layout.unit;
        if let Some(action) = words.action {
            self.key(
                f,
                if words.status == Status::Ready {
                    "record"
                } else {
                    action
                },
            );
        }
        let red = look::RED_TEXT;
        match words.status {
            Status::Recording => {
                f.fill(&Path::circle(Point::new(77. * u, 109. * u), 13. * u), red);
                self.text(f, (102., 124.), "Recording", 48., red, Left);
            }
            Status::Interrupted => {
                f.fill(
                    &Path::new(|p| {
                        p.move_to(Point::new(64. * u, 124. * u));
                        p.line_to(Point::new(77. * u, 98. * u));
                        p.line_to(Point::new(90. * u, 124. * u));
                        p.close();
                    }),
                    amber(),
                );
                self.text(f, (98., 124.), "Interrupted", 44., amber(), Left);
            }
            Status::Stopping => {
                self.rect(f, 64., 96., 26., 26., red);
                self.text(f, (102., 124.), "Stopping", 48., red, Left);
            }
            Status::Starting => self.text(f, (59., 124.), "Starting", 96., text(), Left),
            Status::Unknown(_) => self.text(f, (59., 124.), words.state, 96., amber(), Left),
            Status::Ready => {
                let color = if words.action.is_none() {
                    amber()
                } else {
                    look::mix(text(), muted(), self.p.fade)
                };
                self.text(f, (59., 124.), words.state, 96., color, Left);
                if !fixed.table {
                    self.text(f, (352., 124.), "Nothing is being saved", 48., text(), Left);
                }
                if fixed.table
                    && let Some(fact) = &words.fact
                {
                    let x = if words.action.is_none() { 520. } else { 352. };
                    let c = if fact.tone == Tone::Warning {
                        amber()
                    } else {
                        muted()
                    };
                    self.name(
                        f,
                        (x, 124.),
                        &fact.text,
                        32.,
                        look::mix(c, self.ground, 1. - self.p.fade),
                        self.right - x - 244.,
                    );
                }
            }
        }
        if let Some(disk) = &fixed.disk {
            let color = if disk.contains(" min") {
                amber()
            } else {
                muted()
            };
            self.text(
                f,
                ((self.right - 356.).max(1320.), 124.),
                disk,
                32.,
                color,
                Right,
            );
        }
    }

    pub fn clock(&self, f: &mut Canvas) {
        if !matches!(
            self.p.status(),
            Status::Recording | Status::Interrupted | Status::Stopping
        ) {
            return;
        }
        let Some(s) = &self.studio.line().session else {
            return;
        };
        if let Some(time) = &self.p.elapsed {
            // The embedded face has tabular figures.
            let size = if time.len() > 7 { 84. } else { 96. };
            self.text(f, (347., 124.), time, size, text(), Left);
        }
        if let Some(take) = &self.p.take {
            self.text(f, (668., 124.), format!("take {take}"), 32., muted(), Left);
        }
        let h = &self.studio.history;
        let mut count = s.gaps.max(h.gaps.len() as u64);
        let mut lost = h.gaps.iter().map(|(_, d)| d).sum::<f64>();
        if let Some(t) = h.interrupted {
            let span = self.p.now - t;
            if h.gaps
                .last()
                .is_none_or(|(a, d)| a + d < self.p.length() - 0.01)
            {
                lost += span;
                count = count.max(h.gaps.len() as u64 + 1);
            }
        }
        let label = match count {
            0 => "no gaps".to_owned(),
            n => {
                let mut label = format!("{n} gap{}", if n == 1 { "" } else { "s" });
                if lost > 0. && count <= h.gaps.len() as u64 + u64::from(h.interrupted.is_some()) {
                    label.push_str(&format!(", {lost:.1} s lost"));
                }
                label
            }
        };
        self.text(
            f,
            (876., 124.),
            label,
            32.,
            if count == 0 { muted() } else { amber() },
            Left,
        );
    }

    pub fn unknown(&self, f: &mut Canvas) {
        let mut top = 265.;
        let u = self.layout.unit;
        for sentence in &self.p.fixed.words.sentences {
            let room = Size::new((self.right - 80.).min(1630.), (970f32 - top).min(310.));
            let size = match sentence.tone {
                Tone::Loud => pen::fit(&sentence.text, &[110., 90., 72., 58., 46.], room),
                Tone::Quiet => 34.,
                _ => pen::fit(&sentence.text, &[48., 42., 36., 30., 24.], room),
            };
            let content = pen::start(&sentence.text, size, room);
            let height = pen::measure(&content, size, room.width).height;
            pen::write(
                f,
                content,
                Point::new(64. * u, top * u),
                Left,
                size * u,
                room.width * u,
                if sentence.tone == Tone::Quiet {
                    muted()
                } else {
                    text()
                },
            );
            top += height + 22.;
        }
    }

    pub fn table(&self, f: &mut Canvas) {
        let c = look::mix(muted(), self.ground, 1. - self.p.fade);
        let inputs = super::rows::mixer(self.studio.line());
        let instruments = &self.p.fixed.instruments;
        let x = if inputs.len() > 13 { 956. } else { 836. };
        let room = 760. - 44. * self.p.fixed.notes.iter().map(|n| n.lines).sum::<usize>() as f32;
        let per = if instruments.is_empty() {
            13.max(inputs.len().div_ceil(4))
        } else {
            13.max(inputs.len().div_ceil(2))
        };
        let pitch = 54f32.min(room / per as f32);
        for (i, r) in inputs.iter().enumerate() {
            let x = 64. + 330. * (i / per) as f32;
            let y = 236. + pitch * (i % per) as f32;
            self.text(f, (x, y), &r.numbers, 26., c, Left);
            self.name(f, (x + 70., y), &r.name, 36f32.min(pitch - 2.), c, 250.);
        }
        let rows = instruments
            .iter()
            .map(|i| i.parts.len().max(1) as f32 + 1.5)
            .sum::<f32>();
        let pitch = 54f32.min(room / rows);
        let mut y = 236.;
        let size = 36f32.min(pitch - 2.);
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
            self.name(f, (x + 420., y), &ports, 32., c, self.right - x - 420.);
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
                self.name(f, (x + 420., y), &part.bank, 32., c, self.right - x - 420.);
            }
            y += pitch * 1.5;
        }
    }
}
