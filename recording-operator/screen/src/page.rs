//! One page: a header, the tuner, and a row for everything that a studio
//! has. All of it has its place from the start and keeps it.
mod foot;
mod grid;
mod header;
mod keys;
mod lane;
mod note;
pub mod pen;
mod rows;
mod sound;
mod table;
mod tuner;

use crate::{
    contract::Instrument,
    dark, elapsed, look,
    studio::{Status, Studio},
    words::Words,
};
use grid::Grid;
use iced_wgpu::Renderer;
use iced_widget::canvas::{self, Cache, Frame};
use iced_winit::core::{Color, Point, Rectangle, Size, Theme, mouse};
use lane::Lane;
use rows::{Alarm, Row, Slots};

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

    fn height(&self) -> f32 {
        self.size.height / self.unit
    }

    /// The right edge of the page.
    fn right(&self) -> f32 {
        self.size.width / self.unit - 60.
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

/// The part of the page that changes only now and then.
#[derive(Clone, PartialEq)]
struct Fixed {
    words: Words,
    /// The size of the tiles in the header.
    tile: f32,
    clock: Option<String>,
    instruments: Vec<Instrument>,
    grid: Grid,
    rows: Vec<Row>,
}

#[derive(Clone, PartialEq)]
pub struct Page {
    fixed: Fixed,
    slots: Slots,
    pub dark: bool,
    now: f64,
    revision: u64,
}

impl Page {
    pub fn status(&self) -> Status {
        self.fixed.words.status
    }

    /// Whether the page has the tuner and the rows.
    fn live(&self) -> bool {
        !self.dark && !self.fixed.words.quiet && !matches!(self.status(), Status::Unknown(_))
    }

    pub fn of(studio: &Studio, layout: Layout, at: f64, old: Option<&Self>) -> Self {
        let mut words = Words::of(studio, at);
        let session = matches!(
            words.status,
            Status::Recording | Status::Interrupted | Status::Stopping
        );
        let slots = Slots::of(studio.line(), old.map(|page| &page.slots));
        let clock = studio.elapsed(at).filter(|_| session).map(elapsed::text);
        let tile = header::arrange(&mut words, clock.as_deref(), &layout);
        let mut page = Self {
            fixed: Fixed {
                clock,
                tile,
                instruments: Vec::new(),
                grid: slots.lay(layout.height()),
                rows: Vec::new(),
                words,
            },
            slots,
            dark: dark::covers(studio, at),
            now: 0.,
            revision: studio.history.revision,
        };
        if page.live() {
            page.now = studio.history.now(at);
            page.fixed.rows = rows::rows(studio, &page.slots, &page.fixed.grid, page.now);
        } else {
            let instruments = studio.line().instruments.iter();
            let still = |instrument: &Instrument| Instrument {
                channels: Vec::new(),
                ..instrument.clone()
            };
            page.fixed.instruments = instruments.map(still).collect();
        }
        page
    }
}

#[derive(Default)]
pub struct Layers {
    still: Cache<Renderer>,
    moving: Cache<Renderer>,
}

impl Layers {
    /// Forgets what is out of date, and says whether the picture changes.
    pub fn update(&mut self, old: &Page, page: &Page) -> bool {
        if old.fixed != page.fixed {
            self.still.clear();
        }
        if old != page {
            self.moving.clear();
        }
        old != page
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
    ground: Color,
}

impl Sheet<'_> {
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

    fn lane(&self, row: &Row) -> Lane {
        Lane::of(
            &self.layout,
            &self.p.fixed.grid,
            row.place.column,
            self.p.now,
        )
    }

    /// The parts of the page that have a time axis, from their top to their
    /// bottom. The rows below the tuner continue its axis when they are in
    /// one column.
    fn panes(&self) -> Vec<(Lane, f32, f32)> {
        let grid = &self.p.fixed.grid;
        let whole = Lane::whole(&self.layout, self.p.now);
        let top = grid.tuner.0 + if grid.dense { 8. } else { 40. };
        if grid.columns < 2 {
            return vec![(whole, top, grid.bottom)];
        }
        let rows = grid.tuner.0 + grid.tuner.1 + 8.;
        let column = |i| Lane::of(&self.layout, grid, i, self.p.now);
        vec![
            (whole, top, rows - 16.),
            (column(0), rows, grid.bottom),
            (column(1), rows, grid.bottom),
        ]
    }

    /// The time axis, with its numbers under the rows.
    fn axis(&self, f: &mut Canvas) {
        let panes = self.panes();
        let base = self.p.fixed.grid.bottom + 36.;
        for (i, (lane, top, bottom)) in panes.iter().enumerate() {
            for back in [5., 10.] {
                let x = lane.x(lane.now - back);
                self.rect(f, x, *top, 1., bottom - top, look::RULE);
            }
            // With two columns, the first pane is the tuner alone.
            if panes.len() > 1 && i == 0 {
                continue;
            }
            let c = look::muted();
            use pen::Side::*;
            self.text(f, (lane.number, base), "dB", 26., c, Right);
            for (back, label) in [(5., "5 s ago"), (10., "10")] {
                self.text(f, (lane.x(lane.now - back), base), label, 26., c, Center);
            }
            self.text(f, (lane.to, base), "now", 26., c, Right);
        }
    }

    fn label(&self, f: &mut Canvas, row: &Row) {
        let lane = self.lane(row);
        let grid = &self.p.fixed.grid;
        let (top, height) = (row.place.top, row.place.height);
        let bottom = top + height;
        let color = match row.alarm {
            Some(alarm) => {
                let (ground, ink) = match alarm {
                    Alarm::Fault => (look::amber(), look::background(Status::Recording)),
                    Alarm::Clip => (look::RED, Color::WHITE),
                };
                let u = self.layout.unit;
                let left = lane.left - 14.;
                let shape = Rectangle {
                    x: left * u,
                    y: (top + 3.) * u,
                    width: (lane.number + 14. - left) * u,
                    height: (height - 4.) * u,
                };
                f.fill(&look::rounded(shape, 4. * u), ground);
                ink
            }
            None if row.bright => look::text(),
            None => look::muted(),
        };
        let base = top + height / 2. + 0.33 * grid.text;
        let value = pen::width(&row.value, grid.text);
        let gap = if row.value.is_empty() { 0. } else { 14. };
        let room = lane.number - lane.left - value - gap;
        self.name(f, (lane.left, base), &row.name, grid.text, color, room);
        let right = (lane.number, base);
        self.text(f, right, &row.value, grid.text, color, pen::Side::Right);
        if row.notes.is_none() {
            let width = lane.to - lane.from;
            self.rect(f, lane.from, bottom - 1., width, 1., look::RULE);
        }
    }

    /// A loss of audio is a hole through everything that happened then.
    fn lost(&self, f: &mut Canvas) {
        for (lane, top, bottom) in self.panes() {
            for (from, until) in self.studio.history.lost(lane.first()) {
                let left = lane.within(from);
                let right = lane.within(until).max(left + 10.).min(lane.to);
                let (width, height) = (right - left, bottom - top);
                self.rect(f, left, top, width, height, look::amber());
                self.rect(
                    f,
                    left + 4.,
                    top + 10.,
                    width - 8.,
                    height - 20.,
                    self.ground,
                );
            }
        }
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
        let s = Sheet {
            p,
            studio: self.studio,
            layout: Layout::new(size),
            ground: look::background(p.status()),
        };
        let still = self.layers.still.draw(renderer, size, |f| {
            s.frame(f);
            s.header(f);
            if matches!(p.status(), Status::Unknown(_)) {
                s.unknown(f);
            } else if p.live() {
                s.axis(f);
                for row in &p.fixed.rows {
                    s.label(f, row);
                }
                s.foot(f, p.fixed.grid.bottom + 44.);
            } else {
                let bottom = s.notices(f);
                s.table(f, bottom);
            }
        });
        if !p.live() {
            return vec![still];
        }
        let moving = self.layers.moving.draw(renderer, size, |f| {
            s.tuner(f);
            for row in &p.fixed.rows {
                s.sound(f, row);
                s.keys(f, row);
            }
            s.lost(f);
        });
        vec![still, moving]
    }
}
