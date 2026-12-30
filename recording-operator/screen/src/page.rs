//! One page: a header, the tuner, and a row for everything that a studio
//! has. All of it has its place from the start and keeps it.
mod beat;
mod caps;
mod foot;
mod grid;
mod header;
mod hints;
mod keys;
mod lane;
mod list;
mod note;
mod parts;
pub mod pen;
mod rows;
mod sentences;
mod song;
mod sound;
#[cfg(test)]
mod tests;
mod tuner;

use crate::{
    contract::{Clock, Count, Hint, PageName},
    dark, elapsed, look,
    studio::{Status, Studio},
    words::{Tone, Words},
};
use grid::Grid;
use hints::Foot;
use iced_wgpu::Renderer;
use iced_widget::canvas::{self, Cache, Frame};
use iced_winit::core::{Color, Point, Rectangle, Size, Theme, mouse};
use lane::Lane;
use list::List;
use parts::{Parts, Wait};
use rows::{Alarm, Mark, Row, Slots};
use song::{Head, Song};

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
    /// The studio has a tuner. Without one, its place at the top is empty.
    tuner: bool,
    grid: Grid,
    rows: Vec<Row>,
    /// The parts of a song under its row.
    parts: Option<Parts>,
    /// The sentences are in the place of the tuner, because the foot has no
    /// room for all of them.
    raised: bool,
    /// The keys at the foot. An older `control` sends none.
    hints: Option<Vec<Hint>>,
    /// The list of all keys. It has the place of the rows.
    help: Option<Vec<Hint>>,
    /// The songs and the sessions, or one song. They are in the place of the
    /// inputs.
    list: Option<List>,
    song: Option<Song>,
}

impl Fixed {
    /// The main page is open, with its rows.
    fn has_inputs(&self) -> bool {
        self.help.is_none() && self.list.is_none() && self.song.is_none()
    }

    /// Something that lasts is wrong. A `message` is gone after some seconds.
    fn stays_wrong(&self, message: Option<&String>) -> bool {
        let sentences = &self.words.sentences;
        message.is_none() && sentences.iter().any(|one| one.tone == Tone::Warning)
    }

    /// The sentences of a page with rows, and its keys.
    fn foot(&self, layout: &Layout) -> Foot {
        let sentences = &self.words.sentences;
        let below = |sentences: &[_]| match &self.hints {
            Some(hints) => hints::share(sentences, hints, layout),
            None => Foot {
                written: foot::lay(sentences, layout, self.grid.bottom + 44.),
                hints: Vec::new(),
            },
        };
        if !self.raised {
            return below(sentences);
        }
        let (top, height) = self.grid.tuner;
        let above = if self.grid.dense { 4. } else { 32. };
        let lane = Lane::whole(layout, 0.);
        let place = Rectangle {
            x: lane.from,
            y: top + above,
            width: lane.to - lane.from,
            height: height - above - 8.,
        };
        // A low tuner has room for four lines, so the last sentence can still
        // need the foot.
        let split = |count: usize| {
            let (first, rest) = sentences.split_at(count);
            let mut foot = below(rest);
            foot.written.splice(..0, sentences::fill(first, place));
            foot
        };
        let all = sentences.len();
        let mut splits = (1..=all).rev().map(split);
        let whole = splits.find(|foot| foot::whole(&foot.written, sentences));
        whole.unwrap_or_else(|| split(all))
    }
}

#[derive(Clone, PartialEq)]
pub struct Page {
    fixed: Fixed,
    slots: Slots,
    pub dark: bool,
    /// Nothing on the page moves. Ready can be on for days, so it is then one
    /// picture until something else on it changes.
    still: bool,
    now: f64,
    revision: u64,
    count: Option<Count>,
    /// Where the clock of the room is.
    beat: Option<Clock>,
    /// How much of the wait for a song is over.
    waited: Option<f32>,
    /// The position in the song that is open, and the waves of its layers.
    head: Option<Head>,
    waves: song::Waves,
}

impl Page {
    pub fn status(&self) -> Status {
        self.fixed.words.status
    }

    /// Whether the page has the tuner and the rows. It has them also when the
    /// room is quiet, so that nothing moves when somebody starts to play.
    fn live(&self) -> bool {
        let unknown = matches!(self.status(), Status::Unknown(_));
        !self.dark && !unknown && !self.fixed.words.blocked
    }

    pub fn of(studio: &Studio, layout: Layout, at: f64, old: Option<&Self>) -> Self {
        let mut words = Words::of(studio, at);
        let session = matches!(
            words.status,
            Status::Recording | Status::Interrupted | Status::Stopping
        );
        let line = studio.line();
        let slots = Slots::of(line, old.map(|page| &page.slots));
        let now = studio.history.now(at);
        let shown = line
            .page
            .as_ref()
            .filter(|_| !matches!(words.status, Status::Unknown(_)));
        let other = shown.filter(|page| page.name != PageName::Main);
        let chart = other.and_then(|page| page.chart.as_ref());
        let head = chart.map(|chart| Head::of(studio, chart, now));
        // The clock of a song is its position, except while something is wrong with
        // the session.
        let clock = match (words.status, &head) {
            (Status::Interrupted | Status::Stopping, _) | (_, None) => studio
                .elapsed(at)
                .filter(|_| session && (other.is_none() || !words.named)),
            (_, Some(head)) => Some(head.position),
        };
        let clock = clock.map(elapsed::text);
        let tile = header::arrange(&mut words, clock.as_deref(), &layout);
        let wait = Wait::of(studio, now);
        // A song says by itself what moves on its page.
        let still = (words.status == Status::Ready || other.is_some() && words.named)
            && !studio.history.moves(at)
            && wait.is_none();
        let foot = if shown.is_some() {
            grid::KEYS
        } else {
            grid::FOOT
        };
        let bottom = layout.height() - foot;
        let mut page = Self {
            fixed: Fixed {
                clock,
                tile,
                tuner: line.tuner.is_some() || studio.history.turn.holder.is_some(),
                grid: match other {
                    Some(_) => grid::lay(&[], None, 0, bottom),
                    None => slots.lay(bottom),
                },
                rows: Vec::new(),
                parts: None,
                raised: false,
                hints: shown.map(|page| page.foot.clone()),
                help: shown.and_then(|page| page.help.clone()),
                list: None,
                song: None,
                words,
            },
            slots,
            dark: dark::covers(studio, at),
            still,
            now: 0.,
            revision: studio.history.revision,
            count: shown.and_then(|page| page.count.clone()),
            beat: shown.and_then(|page| page.clock.clone()),
            waited: None,
            head,
            waves: song::Waves::default(),
        };
        if !page.live() {
            return page;
        }
        if !still {
            page.now = now;
        }
        let fixed = &mut page.fixed;
        let before = old.map(|page| &page.fixed);
        if let Some(other) = other {
            if let Some(chart) = chart {
                let old = before.and_then(|fixed| fixed.song.as_ref());
                let song = Song::of(studio, other, chart, &layout, now, old);
                page.waves = song.waves(other, studio.song.waves.revision);
                fixed.song = Some(song);
            } else {
                let old = before.and_then(|fixed| fixed.list.as_ref());
                fixed.list = Some(List::of(&other.rows, &layout, old));
            }
            return page;
        }
        fixed.rows = rows::rows(studio, &page.slots, &fixed.grid, now);
        fixed.parts = Parts::of(line, &fixed.grid, wait);
        page.waited = wait.map(|wait| wait.over());
        if still {
            // Nobody looks at the pitch of a quiet room.
            let foot = fixed.foot(&layout);
            let whole = foot::whole(&foot.written, &fixed.words.sentences);
            let keys = fixed.hints.is_some() && fixed.stays_wrong(line.message.as_ref());
            fixed.raised = !whole || keys;
        }
        page
    }
}

#[derive(Default)]
pub struct Layers {
    still: Cache<Renderer>,
    /// The waves of the layers. They change while the player reads them, and a
    /// level beside them changes all the time.
    waves: Cache<Renderer>,
    moving: Cache<Renderer>,
}

impl Layers {
    /// Forgets what is out of date, and says whether the picture changes.
    pub fn update(&mut self, old: &Page, page: &Page) -> bool {
        if old.fixed != page.fixed {
            self.still.clear();
        }
        let help = |page: &Page| page.fixed.help.is_some();
        if old.waves != page.waves || old.status() != page.status() || help(old) != help(page) {
            self.waves.clear();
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

/// A part of the page that has a time axis.
struct Pane {
    lane: Lane,
    top: f32,
    bottom: f32,
    /// The axis has its numbers under it.
    numbered: bool,
}

struct Sheet<'a> {
    p: &'a Page,
    studio: &'a Studio,
    layout: Layout,
    ground: Color,
}

/// The space between a name, its small print and the level.
const GAP: f32 = 10.;

/// The widest level that a row can have.
const WIDEST: &str = "−40";

/// Where the small print of a row begins and as many of its pieces as have
/// room beside the whole name. The room for a level counts also when there is
/// none, so that nothing comes or goes when somebody plays. A fault needs all
/// of the label.
fn small_print(row: &Row, grid: &Grid, room: f32) -> Option<(f32, String)> {
    // The value of a row of notes is a fault too.
    let fault = row.alarm.is_some() || row.notes.is_some() && !row.value.is_empty();
    if row.name.is_empty() || fault {
        return None;
    }
    let level = match row.notes {
        None => GAP + pen::width(WIDEST, grid.text),
        Some(_) => 0.,
    };
    let x = pen::width(&row.name, grid.text) + GAP;
    let room = room - x - level;
    let mut pieces = (1..=row.small.len()).rev();
    pieces.find_map(|count| {
        let small = row.small[..count].join(" · ");
        (pen::width(&small, grid.small) <= room).then_some((x, small))
    })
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

    /// The tuner and the columns of rows. When the rows are in one column, they
    /// continue the axis of the tuner.
    fn panes(&self) -> Vec<Pane> {
        let Fixed { grid, raised, .. } = &self.p.fixed;
        if !self.p.fixed.has_inputs() {
            // The rows have another axis, or none.
            let below = grid.tuner.0 + grid.tuner.1 - 8.;
            return vec![Pane {
                lane: Lane::whole(&self.layout, self.p.now),
                top: grid.tuner.0 + if grid.dense { 8. } else { 40. },
                bottom: below,
                numbered: false,
            }];
        }
        // The sentences have the place of the chart then.
        let tuner = self.p.fixed.tuner && !raised;
        let below = grid.tuner.0 + grid.tuner.1;
        let top = grid.tuner.0 + if grid.dense { 8. } else { 40. };
        let pane = |lane, top, bottom, numbered| Pane {
            lane,
            top,
            bottom,
            numbered,
        };
        let whole = Lane::whole(&self.layout, self.p.now);
        if grid.columns < 2 {
            if grid.rows.is_empty() && !tuner {
                return Vec::new();
            }
            let top = if tuner { top } else { below };
            return vec![pane(whole, top, grid.bottom, true)];
        }
        let column = |i| {
            let lane = Lane::of(&self.layout, grid, i, self.p.now);
            pane(lane, below + 8., grid.bottom, true)
        };
        let tuner = tuner.then(|| pane(whole, top, below - 8., false));
        tuner.into_iter().chain([column(0), column(1)]).collect()
    }

    /// The time axis, with its numbers under the rows.
    fn axis(&self, f: &mut Canvas) {
        let base = self.p.fixed.grid.bottom + 36.;
        for pane in self.panes() {
            let lane = pane.lane;
            for back in [5., 10.] {
                let x = lane.x(lane.now - back);
                self.rect(f, x, pane.top, 1., pane.bottom - pane.top, look::RULE);
            }
            if !pane.numbered {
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
        let mark = row.mark.as_ref();
        let is_lit = mark.is_some_and(|mark| mark.lit);
        if is_lit {
            self.band(f, (lane.left - 14., lane.to + 14.), top, height);
        }
        let (color, ground) = match row.alarm {
            Some(alarm) => {
                let sides = (lane.left - 14., lane.number + 14.);
                self.alarm(f, alarm, sides, top, height)
            }
            None => {
                let color = match mark {
                    Some(Mark { dim: true, .. }) => look::DIM,
                    _ if row.bright => look::text(),
                    _ => look::muted(),
                };
                let ground = if is_lit {
                    look::lit(self.ground)
                } else {
                    self.ground
                };
                (color, ground)
            }
        };
        let base = look::centered(top + height / 2., grid.text);
        let value = pen::width(&row.value, grid.text);
        let gap = if row.value.is_empty() { 0. } else { 14. };
        let mut left = lane.left;
        let mut room = lane.number - left - value - gap;
        let mut print = lane.number - left;
        let mut least = 24.;
        if let Some(mark) = mark {
            if let Some(cap) = &mark.cap {
                let ink = if row.alarm.is_some() {
                    color
                } else {
                    look::muted()
                };
                self.row_key(f, (left, base), cap, grid.text, (ink, ground));
            }
            let indent = caps::indent(grid.text);
            left += indent;
            room -= indent;
            print -= indent;
            least = if grid.columns > 1 { 16. } else { 20. };
            // The level keeps its room, so that a badge never moves.
            let level = (value + gap).max(pen::width(WIDEST, grid.text) + 14.);
            let badges = mark.badges.width(grid.text);
            let free = lane.number - left - level - badges;
            if badges > 0. && (row.alarm.is_none() || pen::width(&row.name, grid.text) <= free) {
                let right = lane.number - level;
                self.badges(f, (right, base), mark.badges, grid.text, ground);
                room = free;
                print -= badges;
                if row.notes.is_some() {
                    // A row of notes has no level, and its badge is below the others.
                    print -= pen::width(WIDEST, grid.text) + GAP;
                }
            }
        }
        self.name_from(f, (left, base), &row.name, (least, grid.text), color, room);
        if let Some((x, small)) = small_print(row, grid, print) {
            let at = (left + x, base);
            self.text(f, at, small, grid.small, look::muted(), pen::Side::Left);
        }
        let right = (lane.number, base);
        self.text(f, right, &row.value, grid.text, color, pen::Side::Right);
        if row.notes.is_none() {
            let width = lane.to - lane.from;
            self.rect(f, lane.from, bottom - 1., width, 1., look::RULE);
        }
    }

    /// What a `Sequencer` plays, and why nobody hears it, along the time axis.
    fn plays(&self, f: &mut Canvas, row: &Row) {
        let Some(plays) = &row.plays else {
            return;
        };
        let lane = self.lane(row);
        let is_lit = row.mark.as_ref().is_some_and(|mark| mark.lit);
        let ground = if is_lit {
            look::lit(self.ground)
        } else {
            self.ground
        };
        let usual = self.p.fixed.grid.text;
        let middle = row.place.top + row.place.height / 2.;
        let named = Some(&plays.pattern).filter(|pattern| !pattern.is_empty());
        let words = [
            named.map(|pattern| {
                (
                    pattern,
                    if row.bright {
                        look::text()
                    } else {
                        look::muted()
                    },
                )
            }),
            plays.why.as_ref().map(|why| {
                (
                    why,
                    if plays.fault {
                        look::amber()
                    } else {
                        look::muted()
                    },
                )
            }),
        ];
        let wide = |size| {
            let widths = words
                .iter()
                .flatten()
                .map(|(text, _)| pen::width(text, size));
            widths.sum::<f32>() + size
        };
        let sizes = [usual, 0.8 * usual, 0.65 * usual];
        let fits = sizes
            .into_iter()
            .find(|size| wide(*size) <= lane.to - lane.from);
        let size = fits.unwrap_or(sizes[2]);
        let base = look::centered(middle, size);
        // These rows have no time, so the lines of its axis end above them.
        let (top, height) = (row.place.top + 1., row.place.height - 2.);
        self.rect(f, lane.from, top, lane.to - lane.from + 1., height, ground);
        let mut x = lane.from;
        for (words, color) in words.into_iter().flatten() {
            let words = pen::start(
                words,
                size,
                Size::new(lane.to - x, look::leading(size) + 0.1),
            );
            let width = pen::width(&words, size);
            self.text(f, (x, base), words, size, color, pen::Side::Left);
            x += width + size;
        }
    }

    /// The ground of a label that says what is wrong. Gives its ink and its color.
    fn alarm(
        &self,
        f: &mut Canvas,
        alarm: Alarm,
        (left, right): (f32, f32),
        top: f32,
        height: f32,
    ) -> (Color, Color) {
        let (ground, ink) = match alarm {
            Alarm::Fault => (look::amber(), look::background(Status::Recording)),
            Alarm::Clip => (look::RED, Color::WHITE),
        };
        let u = self.layout.unit;
        let shape = Rectangle {
            x: left * u,
            y: (top + 3.) * u,
            width: (right - left) * u,
            height: (height - 4.) * u,
        };
        f.fill(&look::rounded(shape, 4. * u), ground);
        (ink, ground)
    }

    /// The rows of the page that is open, or the list of all keys.
    fn body(&self, f: &mut Canvas) {
        let fixed = &self.p.fixed;
        if fixed.help.is_some() {
            return self.help(f);
        }
        if let Some(list) = &fixed.list {
            return self.list(f, list);
        }
        if let Some(song) = &fixed.song {
            return self.song(f, song);
        }
        self.axis(f);
        for row in &fixed.rows {
            self.label(f, row);
            self.plays(f, row);
        }
        self.parts(f);
    }

    /// Everything on the page that moves.
    fn motion(&self, f: &mut Canvas) {
        let p = self.p;
        if p.fixed.tuner {
            self.tuner(f);
        }
        if let Some(count) = &p.count {
            self.count(f, count);
        }
        if let Some(clock) = &p.beat {
            self.clock(f, clock);
        }
        if let (Some(song), Some(head), None) = (&p.fixed.song, p.head, &p.fixed.help) {
            self.song_now(f, song, head);
        }
        if p.still {
            return;
        }
        if p.fixed.has_inputs() {
            for row in &p.fixed.rows {
                self.sound(f, row);
                self.keys(f, row);
            }
            self.waited(f);
        }
        self.lost(f);
    }

    /// A loss of audio is a hole through everything that happened then.
    fn lost(&self, f: &mut Canvas) {
        for Pane {
            lane, top, bottom, ..
        } in self.panes()
        {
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
                s.body(f);
                s.foot(f);
            } else {
                s.blocked(f);
            }
        });
        if !p.live() {
            return vec![still];
        }
        let waves = self.layers.waves.draw(renderer, size, |f| {
            if p.fixed.help.is_none() {
                s.waves(f, &p.waves);
            }
        });
        let moving = self.layers.moving.draw(renderer, size, |f| s.motion(f));
        vec![still, waves, moving]
    }
}
