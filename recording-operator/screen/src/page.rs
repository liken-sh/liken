//! One fixed set of labels, a slowly growing overview and a moving detail.
pub mod border;
mod divide;
mod foot;
mod marks;
mod meters;
mod note;
pub mod pen;
mod pitch;
mod rows;
mod staff;
mod statement;

use crate::{
    contract::Instrument,
    dark, elapsed, look,
    meter::{Mark, Reading},
    score::View,
    studio::{Status, Studio},
    words::Words,
};
use iced_wgpu::Renderer;
use iced_widget::canvas::{self, Cache, Frame};
use iced_winit::core::{Color, Point, Rectangle, Size, Theme, mouse};
use rows::Rows;

type Canvas = Frame<Renderer>;

#[derive(Clone, Copy, PartialEq)]
pub struct Layout {
    pub size: Size,
    pub unit: f32,
}

impl Layout {
    pub fn new(size: Size) -> Self {
        Self {
            size,
            // Keep the name and meter columns apart even on a portrait surface.
            unit: (size.height / 1080.).min(size.width / 1600.).max(0.001),
        }
    }

    pub fn of(&self, n: f32) -> f32 {
        self.unit * n
    }

    /// The right edge of the page.
    fn right(&self) -> f32 {
        self.size.width / self.unit - 64.
    }

    /// The width of a sentence at the foot. A line that is any longer is
    /// hard to read.
    fn foot(&self) -> f32 {
        (self.right() - 64.).min(1792.)
    }
}

pub fn snapped(r: Rectangle) -> (Point, Size) {
    let at = Point::new(r.x.round(), r.y.round());
    (
        at,
        Size::new(
            (r.x + r.width).round() - at.x,
            (r.y + r.height).round() - at.y,
        ),
    )
}

#[derive(Clone, PartialEq)]
struct Fixed {
    words: Words,
    instruments: Vec<Instrument>,
    rows: Rows,
    table: bool,
    early: bool,
    span: f64,
    overview: bool,
    notes: Vec<foot::Notice>,
    /// The room that the notes have.
    foot: f32,
    disk: Option<String>,
    /// The pitch of A4, while a pitch is on the page.
    reference: Option<String>,
}

#[derive(Clone, PartialEq)]
pub struct Page {
    fixed: Fixed,
    pub dark: bool,
    now: f64,
    start: Option<f64>,
    elapsed: Option<String>,
    take: Option<String>,
    readings: Vec<Reading>,
    revision: u64,
    peak_at: f64,
    rows: Rows,
    fade: f32,
    slide: f32,
}

impl Page {
    pub fn status(&self) -> Status {
        self.fixed.words.status
    }

    pub fn of(studio: &Studio, layout: Layout, at: f64, old: Option<&Self>) -> Self {
        let h = &studio.history;
        let line = studio.line();
        let words = Words::of(studio, at);
        let status = words.status;
        let dark = dark::covers(studio, at);
        let table = status == Status::Ready && (!h.flowing(at) || words.action.is_none());
        let visible = !dark && !matches!(status, Status::Unknown(_));
        let now = if visible && (!table || old.is_some_and(|p| p.fade > 0.)) {
            h.now(at)
        } else {
            0.
        };
        let start = h.start.filter(|_| {
            matches!(
                status,
                Status::Recording | Status::Interrupted | Status::Stopping
            )
        });
        let length = start.map_or(0., |s| now - s);
        let span = divide::scale(length).0;
        let overview = start.is_some() && h.overview;
        let instruments = line
            .instruments
            .iter()
            .map(|i| Instrument {
                channels: Vec::new(),
                ..i.clone()
            })
            .collect::<Vec<_>>();
        let notes = if let Some(old) = old
            && old.fixed.words == words
            && old.fixed.table == table
            && old.fixed.foot == layout.foot()
        {
            old.fixed.notes.clone()
        } else {
            foot::notices(&words, table, layout.foot())
        };
        let count = notes.iter().map(|n| n.lines).sum();
        let rows = if visible {
            Rows::new(
                studio,
                now,
                count,
                old.map(|p| &p.fixed.rows).unwrap_or(&Rows::default()),
            )
        } else {
            Rows::default()
        };
        let disk = line
            .session
            .as_ref()
            .filter(|_| start.is_some())
            .and_then(|s| s.free_seconds)
            .map(statement::disk);
        let reference = line
            .tuner
            .as_ref()
            .and_then(|tuner| tuner.reference)
            .filter(|hertz| {
                (1. ..10_000.).contains(hertz) && rows.list.iter().any(|row| row.pitch.is_some())
            })
            .map(|hertz| format!("A4 = {} Hz", (hertz * 10.).round() / 10.));
        let fixed = Fixed {
            words,
            instruments,
            rows: rows.clone(),
            table,
            early: start.is_some() && length < 30.,
            span,
            overview,
            notes,
            foot: layout.foot(),
            disk,
            reference,
        };
        let mut readings = if visible { studio.readings(at) } else { vec![] };
        let mut peak_at = at;
        if let Some(old) = old
            && at - old.peak_at < 0.25
            && old.fixed.words.tracks == fixed.words.tracks
            && old.status() == status
        {
            peak_at = old.peak_at;
            for (r, before) in readings.iter_mut().zip(&old.readings) {
                if matches!(r.mark, Mark::Peak(_) | Mark::BelowScale)
                    && matches!(before.mark, Mark::Peak(_) | Mark::BelowScale)
                {
                    r.mark = before.mark;
                }
            }
        }
        Self {
            fixed,
            dark,
            now,
            start,
            elapsed: studio.elapsed(at).map(elapsed::text),
            take: h.take.map(minutes),
            readings,
            revision: h.revision,
            peak_at,
            rows,
            fade: if table { 0. } else { 1. },
            slide: if overview { 1. } else { 0. },
        }
    }

    fn length(&self) -> f64 {
        self.start.map_or(0., |s| (self.now - s).max(0.))
    }
    fn column(&self) -> usize {
        (self.length() * 220. / self.fixed.span) as usize
    }
}

fn minutes(t: f64) -> String {
    let t = (t + 1e-6) as u64;
    format!("{}:{:02}", t / 60, t % 60)
}

#[derive(Default)]
pub struct Layers {
    names: Cache<Renderer>,
    session: Cache<Renderer>,
    detail: Cache<Renderer>,
    motion: motion::Motion,
}

mod motion;

impl Layers {
    pub fn update(&mut self, old: &Page, page: &mut Page, at: f64) -> bool {
        self.motion.animate(old, page, at);
        let still = old.fixed != page.fixed
            || old.rows != page.rows
            || old.fade != page.fade
            || old.slide != page.slide;
        if still {
            self.names.clear();
        }
        if still || old.column() != page.column() || old.revision != page.revision {
            self.session.clear();
        }
        if !still && page.fade == 0. && old.dark == page.dark {
            return false;
        }
        if still
            || old.now != page.now
            || old.revision != page.revision
            || old.readings != page.readings
            || old.elapsed != page.elapsed
            || old.take != page.take
            || old.start != page.start
        {
            self.detail.clear();
            return true;
        }
        old.dark != page.dark
    }

    pub fn moving(&self) -> bool {
        self.motion.active()
    }
}

pub struct Picture<'a> {
    pub page: &'a Page,
    pub studio: &'a Studio,
    pub layers: &'a Layers,
}

struct Sheet<'a> {
    p: &'a Page,
    studio: &'a Studio,
    layout: Layout,
    left: f32,
    now: f32,
    right: f32,
    ground: Color,
    ink: Color,
}

impl Sheet<'_> {
    fn x(&self, t: f64) -> f32 {
        self.now - ((self.p.now - t) * 80.).round() as f32
    }
    fn sx(&self, t: f64) -> f32 {
        352. + (440. * t / self.p.fixed.span).round() as f32
    }
    fn rect(&self, f: &mut Canvas, x: f32, y: f32, w: f32, h: f32, color: Color) {
        let u = self.layout.unit;
        let (pt, size) = snapped(Rectangle {
            x: x * u,
            y: y * u,
            width: w * u,
            height: h * u,
        });
        if size.width > 0. && size.height > 0. {
            f.fill_rectangle(pt, size, color);
        }
    }
    fn view(&self) -> View {
        View {
            unit: self.layout.unit,
            left: self.left,
            right: self.now,
            fade: self.p.fade,
            now: self.p.now,
            span: self.p.fixed.span,
            start: self.p.start,
            background: self.ground,
        }
    }
    fn blend(&self, c: Color) -> Color {
        look::mix(c, self.ground, self.p.fade)
    }
}

impl<Message> canvas::Program<Message, Theme, Renderer> for Picture<'_> {
    type State = ();
    fn draw(
        &self,
        _: &(),
        renderer: &Renderer,
        _: &Theme,
        bounds: Rectangle,
        _: mouse::Cursor,
    ) -> Vec<canvas::Geometry<Renderer>> {
        let p = self.page;
        if p.dark {
            return vec![];
        }
        let size = bounds.size();
        let layout = Layout::new(size);
        let right = layout.right();
        let s = Sheet {
            p,
            studio: self.studio,
            layout,
            left: 356. + 480. * p.slide,
            now: right - 140.,
            right,
            ground: look::background(p.status()),
            ink: if p.start.is_some() {
                look::text()
            } else {
                look::muted()
            },
        };
        let still = self.layers.names.draw(renderer, size, |f| {
            border::draw(f, &layout, p.status());
            s.header(f);
            if matches!(p.status(), Status::Unknown(_)) {
                s.unknown(f);
                return;
            }
            if p.fade < 1. {
                s.table(f);
            }
            s.foot(f);
            if p.fade > 0. {
                s.axes(f, true);
                for row in &p.rows.list {
                    s.labels(f, row);
                    s.pitch_scale(f, row);
                }
            }
        });
        let mut layers = vec![still];
        if matches!(p.status(), Status::Unknown(_)) || p.fade == 0. {
            return layers;
        }
        if p.slide > 0. {
            layers.push(self.layers.session.draw(renderer, size, |f| {
                for row in &p.rows.list {
                    s.past(f, row);
                    s.music(f, row, true);
                }
                if p.slide < 1. {
                    s.rect(
                        f,
                        352.,
                        182.,
                        442.,
                        p.rows.end - 182.,
                        look::faded(s.ground, 1. - p.slide),
                    );
                }
            }));
        }
        layers.push(self.layers.detail.draw(renderer, size, |f| {
            s.clock(f);
            for row in &p.rows.list {
                s.music(f, row, false);
                s.sound(f, row);
                s.trace(f, row);
            }
            s.across(f);
            for row in &p.rows.list {
                s.pitch(f, row);
            }
            // During a move the old rows can still reach the new foot.
            let foot = p.rows.axis - 36.;
            if p.rows.end > foot {
                s.rect(f, 40., foot, right - 16., 1044. - foot, s.ground);
                s.axes(f, false);
                s.foot(f);
            }
        }));
        layers
    }
}
