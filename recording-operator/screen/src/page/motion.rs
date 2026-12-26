//! Keep the positions from the last frame when another row joins mid-move.
use super::{Page, Rows, Status};

#[derive(Default)]
pub(super) struct Motion {
    rows: Option<(f64, Rows)>,
    fade: Option<(f64, f32)>,
    slide: Option<f64>,
}

fn ease(age: f64, duration: f64) -> f32 {
    let t = (age / duration).clamp(0., 1.) as f32;
    t * t * (3. - 2. * t)
}

impl Motion {
    pub fn active(&self) -> bool {
        self.rows.is_some() || self.fade.is_some() || self.slide.is_some()
    }
    pub fn animate(&mut self, old: &Page, p: &mut Page, at: f64) {
        if old.dark
            || p.dark
            || matches!(old.status(), Status::Unknown(_))
            || matches!(p.status(), Status::Unknown(_))
        {
            *self = Self::default();
            return;
        }
        if p.status() == Status::Ready && old.status() == Status::Ready {
            if old.fixed.table != p.fixed.table {
                self.fade = Some((at, old.fade));
            }
            if let Some((start, from)) = self.fade {
                let t = ease(at - start, 0.4);
                p.fade = from + (p.fade - from) * t;
                if t >= 1. {
                    self.fade = None;
                }
            }
        } else {
            self.fade = None;
        }
        if p.fixed.overview {
            if !old.fixed.overview {
                self.slide = Some(at);
            }
            if let Some(start) = self.slide {
                p.slide = ease(at - start, 0.4);
                if p.slide >= 1. {
                    self.slide = None;
                }
            }
        } else {
            self.slide = None;
        }
        if old.fixed.rows != p.fixed.rows && !old.rows.list.is_empty() && !p.fixed.table {
            self.rows = Some((at, old.rows.clone()));
        }
        if let Some((start, rows)) = &self.rows {
            let t = ease(at - start, 0.6);
            p.rows.ease(rows, t);
            if t >= 1. {
                self.rows = None;
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{page::Layout, stream::Heard, studio::Studio};
    use iced_winit::core::Size;

    const LAPTOP: Layout = Layout {
        size: Size::new(1920., 1080.),
        unit: 1.,
    };

    #[test]
    fn a_warning_has_room_on_its_first_frame() {
        liken_iced::font::load();
        let mut s = Studio::default();
        s.hear(
            &Heard::Line(include_str!("../../testdata/recording.json").into()),
            0.,
        );
        let old = Page::of(&s, LAPTOP, 0., None);
        s.hear(
            &Heard::Line(include_str!("../../testdata/recording-warning.json").into()),
            1.,
        );
        let mut page = Page::of(&s, LAPTOP, 1., Some(&old));
        Motion::default().animate(&old, &mut page, 1.);
        assert_eq!(page.rows.axis, 982.);
    }

    #[test]
    fn a_first_sound_fades_in_and_the_session_opens_from_the_left() {
        let mut s = Studio::default();
        let mut motion = Motion::default();
        s.hear(
            &Heard::Line(r#"{"state":"ready","live":true,"now":0}"#.into()),
            0.,
        );
        let mut page = Page::of(&s, LAPTOP, 0., None);
        for (at, text, fade, slide) in [
            (
                1.,
                r#"{"state":"ready","live":true,"now":1000,"tracks":[{"name":"one","peak":-10}]}"#,
                0.,
                0.,
            ),
            (1.2, "", 0.5, 0.),
            (1.5, "", 1., 0.),
            (
                2.,
                r#"{"state":"recording","now":2000,"session":{"name":"a"},"tracks":[{"name":"one","peak":-9},{"name":"two","peak":-6}]}"#,
                1.,
                0.,
            ),
            (2.2, "", 1., 0.5),
            (2.7, "", 1., 1.),
        ] {
            if !text.is_empty() {
                s.hear(&Heard::Line(text.into()), at);
            }
            if at == 2. {
                s.hear(
                    &Heard::Overview(Box::new(crate::overview::Overview {
                        session: "a".into(),
                        ..Default::default()
                    })),
                    at,
                );
            }
            let mut next = Page::of(&s, LAPTOP, at, Some(&page));
            motion.animate(&page, &mut next, at);
            assert_eq!((next.fade, next.slide), (fade, slide));
            page = next;
        }
        assert!(!motion.active());
    }
}
