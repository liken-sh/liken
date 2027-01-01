//! One page: a header, the tuner, and a row for everything that a studio
//! has. All of it has its place from the start and keeps it.
mod beat;
mod caps;
mod chords;
mod foot;
mod grid;
mod header;
mod hints;
mod keys;
mod lane;
mod list;
mod note;
mod pads;
mod parts;
pub mod pen;
mod rows;
mod sentences;
mod song;
mod sound;
#[cfg(test)]
mod tests;
mod timeline;
mod tuner;

use crate::{
    contract::{Clock, Count, Hint, Loop, Pads, PageName},
    dark, elapsed, look,
    studio::{Status, Studio},
    words::{Sentence, Tone, Words},
};
use grid::Grid;
use hints::Foot;
use iced_wgpu::Renderer;
use iced_widget::canvas::{self, Cache, Frame};
use iced_winit::core::{Color, Point, Rectangle, Size, Theme, mouse};
use lane::Lane;
use list::List;
use parts::{Parts, Wait};
use rows::{Alarm, Mark, Named, Plays, Row, Slots};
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
    /// The clock has a chord loop, on a line of its own below the tuner.
    looped: bool,
    grid: Grid,
    rows: Vec<Row>,
    /// The parts of a song under its row.
    parts: Option<Parts>,
    /// The sentences are in the place of the tuner, because the foot has no
    /// room for all of them.
    raised: bool,
    /// The keys at the foot. An older `control` sends none.
    hints: Option<Vec<Hint>>,
    /// The pads as they lie. An older `control` sends none.
    pads: Option<Pads>,
    /// The list of all keys. It has the place of the rows.
    help: Option<Vec<Hint>>,
    /// The songs and the sessions, or one song. They are in the place of the
    /// inputs.
    list: Option<List>,
    song: Option<Song>,
}

impl Fixed {
    /// The live view is open, with its rows.
    fn has_inputs(&self) -> bool {
        self.help.is_none() && self.list.is_none() && self.song.is_none()
    }

    /// Something that lasts is wrong. A `message` is gone after some seconds.
    fn stays_wrong(&self, message: Option<&String>) -> bool {
        let sentences = &self.words.sentences;
        message.is_none() && sentences.iter().any(|one| one.tone == Tone::Warning)
    }

    /// The foot has the squares of the pads, or the list of all keys has them.
    fn has_squares(&self) -> bool {
        let pads = self.pads.as_ref();
        pads.is_some_and(|pads| self.help.is_some() || pads::at_the_foot(pads))
    }

    /// The keys, and some of the sentences.
    fn below(&self, sentences: &[Sentence], layout: &Layout) -> Foot {
        match (&self.pads, &self.hints) {
            (Some(pads), Some(_)) if self.has_squares() => {
                let (shown, written) = pads::share(sentences, pads, layout, self.above_the_pads());
                Foot {
                    written,
                    hints: Vec::new(),
                    pads: Some(shown),
                }
            }
            (_, Some(hints)) => hints::share(sentences, hints, layout),
            (_, None) => Foot {
                written: foot::lay(sentences, layout, self.grid.bottom + 44.),
                ..Foot::default()
            },
        }
    }

    /// The sentences of a page with rows, and its keys.
    fn foot(&self, layout: &Layout) -> Foot {
        let sentences = &self.words.sentences;
        let below = |sentences: &[_]| self.below(sentences, layout);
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
            height: if self.looped {
                chords::Line::of(&self.grid).top - top - above - 8.
            } else {
                height - above - 8.
            },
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
    /// Where the clock of the room is, and its tempo while it stands.
    beat: Option<Clock>,
    tempo: Option<String>,
    chords: Option<Loop>,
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
        let mut pads = shown.and_then(|page| page.pads.clone());
        if let Some(pads) = &mut pads {
            if other.is_none() {
                pads::agree(pads, words.action.as_deref(), words.status);
            }
            let help = shown.is_some_and(|page| page.help.is_some());
            if pads::has(pads, "space") && (help || pads::at_the_foot(pads)) {
                words.pad = None;
            }
        }
        let tile = header::arrange(&mut words, clock.as_deref(), &layout);
        let wait = Wait::of(studio, now);
        // A song says by itself what moves on its page.
        let still = (words.status == Status::Ready || other.is_some() && words.named)
            && !studio.history.moves(at)
            && !studio.fills(at)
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
                looped: shown.is_some_and(|page| page.r#loop.is_some()),
                grid: match other {
                    Some(_) => grid::lay(&[], bottom),
                    None => slots.lay(bottom),
                },
                rows: Vec::new(),
                parts: None,
                raised: false,
                hints: shown.map(|page| page.foot.clone()),
                pads,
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
            tempo: shown.and_then(|page| page.tempo.clone()),
            chords: shown.and_then(|page| page.r#loop.clone()),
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
    /// The baseline of the times over its lines, and nothing for an axis without them.
    times: Option<f32>,
}

struct Sheet<'a> {
    p: &'a Page,
    studio: &'a Studio,
    layout: Layout,
    ground: Color,
}

/// The space between the times of the axis and its lines.
const TIMES: f32 = 5.;

/// The space between a name, its small print and the level.
const GAP: f32 = 10.;

/// How far the digits push the names of the rows to the right.
const INDENT: f32 = 40.;

/// The names of rows that are this low are as small as the page allows.
const LOW: f32 = 26.;

/// The widest level that a row can have.
const WIDEST: &str = "−40";

/// Where the small print of a row begins and as many of its pieces as have
/// room beside the whole name. The room for a level counts also when there is
/// none, so that nothing comes or goes when somebody plays. A fault needs all
/// of the label.
fn small_print(row: &Row, grid: &Grid, room: f32) -> Option<(f32, String)> {
    // The value of a row without a level is a fault too.
    let fault = row.alarm.is_some() || !row.has_level() && !row.value.is_empty();
    if row.name.is_empty() || fault {
        return None;
    }
    let level = if row.has_level() {
        GAP + pen::width(WIDEST, grid.text)
    } else {
        0.
    };
    let x = pen::width(&row.name, grid.size(&row.place)) + GAP;
    let room = room - x - level;
    let mut pieces = (1..=row.small.len()).rev();
    pieces.find_map(|count| {
        let small = row.small[..count].join(" · ");
        (pen::width(&small, grid.small) <= room).then_some((x, small))
    })
}

/// The room of the name of a row, and its small print with the place where it begins.
/// `room` is what the name has beside its value, `kept` what is left beside the widest
/// value and the badges, and `print` the room for the small print. The name gives up some
/// of its room for a state such as `disconnected`.
fn words(
    row: &Row,
    grid: &Grid,
    (room, kept, print): (f32, f32, f32),
) -> (f32, Option<(f32, String)>) {
    let small = small_print(row, grid, print);
    if small.is_some() || row.state.is_empty() {
        return (room, small);
    }
    let last = kept - pen::width(row.state, grid.small);
    let after = pen::width(&row.name, grid.size(&row.place)) + GAP;
    (last - GAP, Some((after.min(last), row.state.into())))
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
                times: None,
            }];
        }
        // The sentences have the place of the chart then.
        let tuner = self.p.fixed.tuner && !raised;
        let below = grid.tuner.0 + grid.tuner.1;
        let top = grid.tuner.0 + if grid.dense { 8. } else { 40. };
        let pane = |lane, top, bottom, times| Pane {
            lane,
            top,
            bottom,
            times,
        };
        // Without a tuner, the chords of a loop are the first thing on the axis. The sentences
        // that have the place of the tuner need all of it.
        let first = if self.p.fixed.looped && !tuner {
            chords::Line::of(grid).top
        } else {
            f32::INFINITY
        };
        let times = |top: f32| (!raised).then(|| top.min(first) - TIMES);
        let whole = Lane::whole(&self.layout, self.p.now);
        if grid.columns < 2 {
            if grid.rows.is_empty() && !tuner {
                return Vec::new();
            }
            let top = if tuner { top } else { below };
            return vec![pane(whole, top, grid.bottom, times(top))];
        }
        let column = |i| {
            let lane = Lane::of(&self.layout, grid, i, self.p.now);
            let top = below + 8.;
            pane(lane, top, grid.bottom, times(top).filter(|_| !tuner))
        };
        let tuner = tuner.then(|| pane(whole, top, below - 8., times(top)));
        tuner.into_iter().chain([column(0), column(1)]).collect()
    }

    /// The time axis, with its times over the highest lines.
    fn axis(&self, f: &mut Canvas) {
        for pane in self.panes() {
            let lane = pane.lane;
            for back in [5., 10.] {
                let x = lane.x(lane.now - back);
                let faint = look::mix(look::RULE, self.ground, 0.6);
                self.rect(f, x, pane.top, 1., pane.bottom - pane.top, faint);
            }
            let Some(base) = pane.times else {
                continue;
            };
            for (back, label) in [(5., "5 s ago"), (10., "10 s")] {
                let at = (lane.x(lane.now - back), base);
                self.text(f, at, label, 22., look::DIM, pen::Side::Center);
            }
        }
    }

    /// Where the name of a row begins, and the tree of a family.
    fn columns(&self, row: &Row) -> (f32, f32) {
        let lane = self.lane(row);
        let low = self.p.fixed.grid.text <= LOW;
        // Without its digits, the page of an older `control` begins at the left.
        let left = lane.left + if row.mark.is_some() { INDENT } else { 0. };
        let deeper = if low { 28. } else { 38. };
        (left + if row.place.child { deeper } else { 0. }, left + 10.)
    }

    /// The left and the right edge of the ground of a label.
    fn sides(&self, row: &Row) -> (f32, f32) {
        let lane = self.lane(row);
        (lane.left - 14., lane.number + 14.)
    }

    fn label(&self, f: &mut Canvas, row: &Row) {
        let lane = self.lane(row);
        let grid = &self.p.fixed.grid;
        let size = grid.size(&row.place);
        let (top, height) = (row.place.top, row.place.height);
        let mark = row.mark.as_ref();
        let is_lit = mark.is_some_and(|mark| mark.lit);
        let sides = self.sides(row);
        let (color, ground) = match row.alarm {
            Some(alarm) => self.alarm(f, alarm, sides, top, height),
            None => {
                let color = match mark {
                    Some(Mark { dim: true, .. }) => look::DIM,
                    _ if row.bright => look::text(),
                    _ => look::DIM,
                };
                let ground = if is_lit {
                    look::lit(self.ground)
                } else {
                    self.ground
                };
                (color, ground)
            }
        };
        let base = look::centered(top + height / 2., size);
        let value = pen::width(&row.value, size);
        let gap = if row.value.is_empty() { 0. } else { 14. };
        let left = self.columns(row).0;
        let mut room = lane.number - left - value - gap;
        let mut kept = lane.number - left - (value + gap).max(pen::width(WIDEST, grid.text) + 14.);
        let mut print = lane.number - left;
        if let Some(mark) = mark {
            if let Some(cap) = &mark.cap {
                let ink = if row.alarm.is_some() {
                    color
                } else {
                    look::muted()
                };
                self.digit(f, (lane.left, base), cap, grid.text, ink);
            }
            // The level keeps its room, so that a badge never moves.
            let level = (value + gap).max(pen::width(WIDEST, grid.text) + 14.);
            let badges = mark.badges.width(grid.text);
            let free = lane.number - left - level - badges;
            if badges > 0. && (row.alarm.is_none() || pen::width(&row.name, size) <= free) {
                let right = lane.number - level;
                self.badges(f, (right, base), mark.badges, grid.text, ground);
                room = free;
                kept = free;
                print -= badges;
                if !row.has_level() {
                    // The badge is below the others all the same.
                    print -= pen::width(WIDEST, grid.text) + GAP;
                }
            }
        }
        let least = if grid.columns > 1 { 16. } else { 20. };
        let (room, small) = words(row, grid, (room, kept, print));
        self.name_from(f, (left, base), &row.name, (least, size), color, room);
        if let Some((x, small)) = small {
            let ink = if row.alarm.is_some() {
                color
            } else {
                look::DIM
            };
            self.text(f, (left + x, base), small, grid.small, ink, pen::Side::Left);
        }
        let right = (lane.number, base);
        self.text(f, right, &row.value, size, color, pen::Side::Right);
    }

    /// The lines from a sound to what plays it, and from a group to its inputs.
    fn tree(&self, f: &mut Canvas) {
        let color = look::mix(look::muted(), self.ground, 0.6);
        let same =
            |one: &Row, next: &Row| next.place.child && one.place.column == next.place.column;
        for family in self.p.fixed.rows.chunk_by(same) {
            let children: Vec<_> = family.iter().filter(|row| row.place.child).collect();
            let [first, .., last] = children[..] else {
                if let [only] = children[..] {
                    self.branch(f, only, color);
                    self.trunk(f, only, only, color);
                }
                continue;
            };
            children.iter().for_each(|row| self.branch(f, row, color));
            self.trunk(f, first, last, color);
        }
    }

    fn branch(&self, f: &mut Canvas, row: &Row, color: Color) {
        let (name, x) = self.columns(row);
        let middle = row.place.top + row.place.height / 2.;
        self.rect(f, x, middle - 0.75, name - x - 12., 1.5, color);
    }

    fn trunk(&self, f: &mut Canvas, first: &Row, last: &Row, color: Color) {
        let x = self.columns(first).1;
        // A letter such as the g of the name above it ends in the first row.
        let top = first.place.top + 0.1 * first.place.height;
        let bottom = last.place.top + last.place.height / 2. + 0.75;
        self.rect(f, x, top, 1.5, bottom - top, color);
    }

    /// The pattern and the form of a `Sequencer` as far as they have room.
    fn named(&self, lane: &Lane, plays: &Plays) -> Named {
        plays.named(0.8 * self.p.fixed.grid.text, 0.45 * (lane.to - lane.from))
    }

    /// Where the notes of a row begin. The name of a pattern is before them.
    fn notes_from(&self, row: &Row, lane: &Lane) -> f32 {
        match &row.plays {
            Some(plays) if !plays.is_unnamed() => lane.from + self.named(lane, plays).width() + 20.,
            _ => lane.from,
        }
    }

    /// The pattern of a `Sequencer` at the old end of its notes, or why it doesn't play
    /// along the whole row.
    fn plays(&self, f: &mut Canvas, i: usize) {
        let rows = &self.p.fixed.rows;
        let row = &rows[i];
        let Some(plays) = &row.plays else {
            return;
        };
        let lane = self.lane(row);
        let top = row.place.top;
        if let Some(why) = &plays.why {
            return self.why(f, row, &plays.pattern, (why, plays.fault));
        }
        if plays.rows == 0 || plays.is_unnamed() {
            return;
        }
        let same = &rows[i..i + plays.rows];
        let last = &same[same.len() - 1].place;
        let height = last.top + last.height - top;
        let named = self.named(&lane, plays);
        let ink = if same.iter().any(|row| row.bright) {
            look::text()
        } else {
            look::DIM
        };
        let width = named.width() + 12.;
        self.rect(f, lane.from, top, width, height, self.ground);
        let Named { size, lines } = named;
        let apart = (height / 2.).min(look::leading(size));
        let first = look::centered(top + height / 2., size) - apart * (lines.len() - 1) as f32 / 2.;
        for (i, line) in lines.into_iter().enumerate() {
            let at = (lane.from, first + i as f32 * apart);
            self.text(f, at, line, size, ink, pen::Side::Left);
        }
    }

    fn why(&self, f: &mut Canvas, row: &Row, pattern: &str, (why, fault): (&str, bool)) {
        let lane = self.lane(row);
        let usual = self.p.fixed.grid.child_text;
        let middle = row.place.top + row.place.height / 2.;
        let named = Some((pattern, look::muted())).filter(|(pattern, _)| !pattern.is_empty());
        let ink = if fault { look::amber() } else { look::muted() };
        let words = [named, Some((why, ink))];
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
        // Nothing plays, so the lines of the time axis end above the words.
        let (top, height) = (row.place.top + 1., row.place.height - 2.);
        let width = lane.to - lane.from + 1.;
        self.rect(f, lane.from, top, width, height, self.ground);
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
            if row.mark.as_ref().is_some_and(|mark| mark.lit) {
                self.band(f, self.sides(row), row.place.top, row.place.height);
            }
        }
        // The ground of a label that says what is wrong covers the lines.
        self.tree(f);
        for (i, row) in fixed.rows.iter().enumerate() {
            self.label(f, row);
            self.plays(f, i);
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
        } else {
            // While a song plays, its chords are what the line is about, and not the tempo
            // of a clock that stands.
            let name = p.chords.as_ref().and_then(|chords| chords.name.as_ref());
            if let Some(words) = name.or(p.tempo.as_ref()) {
                self.tempo(f, words);
            }
        }
        if let Some(chords) = &p.chords {
            self.chords(f, chords);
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
