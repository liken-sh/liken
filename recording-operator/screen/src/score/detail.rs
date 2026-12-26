//! The moving staves and their controller lanes.
use super::Voice;
use crate::{look, page::pen};
use iced_wgpu::Renderer;
use iced_widget::canvas::{Fill, Frame, Path, Stroke, gradient};
use iced_winit::core::{Color, Point, Size};

#[derive(Debug, Clone, Copy)]
pub struct View {
    pub unit: f32,
    pub left: f32,
    pub right: f32,
    pub fade: f32,
    pub start: Option<f64>,
    pub span: f64,
    pub now: f64,
    pub background: Color,
}

#[derive(Debug, Clone, Copy)]
pub struct Staff {
    pub y: f32,
    pub height: f32,
    pub title: f32,
    pub pedal: bool,
    pub wheel: bool,
}

impl View {
    pub(crate) fn point(self, x: f32, y: f32) -> Point {
        Point::new(x * self.unit, y * self.unit)
    }

    pub(crate) fn x(self, t: f64) -> f32 {
        self.right - ((self.now - t) * 80.).round() as f32
    }

    fn first(self) -> f64 {
        self.now - (self.right - self.left) as f64 / 80.
    }

    pub(crate) fn rect(
        self,
        frame: &mut Frame<Renderer>,
        x: f32,
        y: f32,
        w: f32,
        h: f32,
        color: impl Into<Fill>,
    ) {
        frame.fill_rectangle(
            self.point(x, y),
            Size::new(w * self.unit, h * self.unit),
            color,
        );
    }

    // Opaque even when faint. Two coincident notes should look like one.
    pub(super) fn ink(self, part: f32) -> Color {
        look::mix(look::text(), self.background, self.fade * part)
    }

    fn age(self, x: f32) -> f32 {
        if self.start.is_some() {
            return 1.;
        }
        0.15 + 0.85 * ((x - self.left) / (0.7 * (self.right - self.left))).clamp(0., 1.)
    }

    pub(crate) fn fading(self, color: Color) -> Fill {
        if self.start.is_some() {
            return color.into();
        }
        let end = self.left + 0.7 * (self.right - self.left);
        let mut ramp = gradient::Linear::new(self.point(self.left, 0.), self.point(end, 0.));
        // iced smooths between each pair of stops. Short steps keep
        // this close to the linear fade of the levels below the staff.
        for i in 0..8 {
            let t = i as f32 / 7.;
            ramp = ramp.add_stop(
                t,
                look::mix(
                    color,
                    self.background,
                    self.age(self.left + t * (end - self.left)),
                ),
            );
        }
        ramp.into()
    }

    pub(crate) fn paint(self, part: f32) -> Fill {
        if let Some(start) = self.start
            && start > self.first()
        {
            let x = self.x(start);
            return gradient::Linear::new(self.point(x - 1., 0.), self.point(x, 0.))
                .add_stop(0., self.ink(part * 0.45))
                .add_stop(1., self.ink(part))
                .into();
        }
        self.fading(self.ink(part))
    }

    pub(crate) fn line(self, frame: &mut Frame<Renderer>, path: &Path, width: f32, part: f32) {
        frame.stroke(
            path,
            Stroke {
                style: self.paint(part).style,
                width: width * self.unit,
                ..Stroke::default()
            },
        );
    }
}

impl Voice {
    pub fn detail(&self, frame: &mut Frame<Renderer>, view: View, staff: Staff) {
        let bottom = staff.y + staff.height;
        let first = view.first();
        for (t, name, _) in self.changes.iter().rev().take_while(|(t, ..)| *t >= first) {
            let x = view.x(*t);
            let top = staff.title - 21.;
            view.rect(frame, x, top, 2., bottom - top, view.paint(0.55));
            let room = (view.right - x - 9.) * view.unit;
            if room > 0. {
                let size = 28. * view.unit;
                pen::write(
                    frame,
                    pen::cut(name, size, room),
                    view.point(x + 9., staff.title - 28.),
                    pen::Side::Left,
                    size,
                    room,
                    look::faded(look::muted(), view.fade * view.age(x)),
                );
            }
        }
        if self.drums {
            self.hits(frame, view, staff);
        } else {
            self.melody(frame, view, staff);
        }
        if staff.pedal {
            for &(down, up) in &self.pedals {
                if up.is_some_and(|t| t <= first) {
                    continue;
                }
                let left = view.x(down).max(view.left);
                let right = view.x(up.unwrap_or(view.now));
                let path = Path::new(|p| {
                    p.move_to(view.point(left, bottom + if down >= first { 8. } else { 17. }));
                    p.line_to(view.point(left, bottom + 17.));
                    p.line_to(view.point(right, bottom + 17.));
                    if up.is_some() {
                        p.line_to(view.point(right, bottom + 8.));
                    }
                });
                view.line(frame, &path, 2.5, 0.62);
            }
        }
        if staff.wheel
            && let Some(&(start, _)) = self.wheels.first()
        {
            let y = bottom + if staff.pedal { 46. } else { 22. };
            let begin = first.max(start);
            let trace = |fill: bool| {
                Path::new(|p| {
                    let mut previous = None;
                    if fill {
                        p.move_to(view.point(view.x(begin), y));
                    }
                    curve(&self.wheels, begin, view.now, 0.5, |t, v| {
                        let point = view.point(view.x(t), y - 20. * v);
                        // Leave the lane blank while the wheel rests.
                        if !fill && (previous.is_none() || (previous == Some(0.) && v == 0.)) {
                            p.move_to(point);
                        } else {
                            p.line_to(point);
                        }
                        previous = Some(v);
                    });
                    if fill {
                        p.line_to(view.point(view.right, y));
                        p.close();
                    }
                })
            };
            frame.fill(&trace(true), view.paint(0.3));
            view.line(frame, &trace(false), 2., 0.85);
        }
    }

    fn hits(&self, frame: &mut Frame<Renderer>, view: View, staff: Staff) {
        let step = staff.height / self.keys.count_ones() as f32;
        for n in &self.notes {
            let x = view.x(n.start);
            let left = x.max(view.left);
            let width = (x + 7.).min(view.right) - left;
            if width <= 0. {
                continue;
            }
            let index = (self.keys & ((1u128 << n.key) - 1)).count_ones();
            let y = staff.y + staff.height - step * (index as f32 + 0.5);
            let h = (step - 1.).max(1.).min(4. + 7. * n.velocity as f32 / 127.);
            let part = if view.now - n.start < 0.15 { 1. } else { 0.70 };
            view.rect(frame, left, y - h / 2., width, h, view.paint(part));
        }
    }

    fn melody(&self, frame: &mut Frame<Renderer>, view: View, staff: Staff) {
        let low = self.low();
        let step = staff.height / self.range();
        let at = |pitch: f32| staff.y + staff.height - (pitch - low) * step;
        if staff.height > 48. {
            for c in (0..128).step_by(12) {
                if (low..=low + self.range()).contains(&(c as f32)) {
                    view.rect(
                        frame,
                        view.left,
                        at(c as f32).round(),
                        view.right - view.left,
                        1.,
                        view.fading(look::mix(look::RULE, view.background, view.fade)),
                    );
                }
            }
        }
        let first = view.first();
        for n in &self.notes {
            let key = n.key as f32;
            if let Some(off) = n.end
                && let Some(up) = self.tail(off, view.now)
                && up > first
            {
                let left = view.x(off.max(first));
                view.rect(
                    frame,
                    left,
                    at(key) - 1.,
                    view.x(up) - left,
                    2.,
                    view.paint(0.38),
                );
            }
            let end = n.end.map_or(view.now, |t| t - 0.025);
            let a = n.start.max(first);
            if a >= end {
                continue;
            }
            let scale = if step >= 4. {
                1.6
            } else {
                (step / 2.5).min(1.)
            };
            let width = ((2. + 6. * n.velocity as f32 / 127.) * scale).max(3.);
            let part = if n.end.is_some() { 0.70 } else { 1. };
            if self.bends.is_empty() {
                view.rect(
                    frame,
                    view.x(a),
                    at(key) - width / 2.,
                    view.x(end) - view.x(a),
                    width,
                    view.paint(part),
                );
            } else {
                let path = Path::new(|p| {
                    let mut first = true;
                    curve(&self.bends, a, end, 0.1, |t, v| {
                        let point = view.point(view.x(t), at(key + v));
                        if first {
                            p.move_to(point);
                            first = false;
                        } else {
                            p.line_to(point);
                        }
                    });
                });
                view.line(frame, &path, width, part);
            }
        }
    }
}

// Draw only control changes, plus the endpoints of the visible interval.
// A long pause holds the last value up to the instant of the next event.
pub(super) fn curve(
    events: &[(f64, f32)],
    a: f64,
    b: f64,
    limit: f64,
    mut emit: impl FnMut(f64, f32),
) {
    let mut i = events.partition_point(|&(t, _)| t <= a);
    let value = |t: f64, i: usize| {
        let Some(prev) = i.checked_sub(1) else {
            return 0.;
        };
        let (at, v) = events[prev];
        if let Some(&(next, w)) = events.get(i)
            && next - at < limit
            && next > at
        {
            v + (w - v) * ((t - at) / (next - at)) as f32
        } else {
            v
        }
    };
    emit(a, value(a, i));
    while let Some(&(t, v)) = events.get(i)
        && t <= b
    {
        if i == 0 || t - events[i - 1].0 >= limit {
            emit(t, value(t, i));
        }
        emit(t, v);
        i += 1;
    }
    emit(b, value(b, i));
}
