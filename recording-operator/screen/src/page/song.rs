//! The page of a song: the click, the layers and the next one, and beside them the
//! whole song from its start.
use iced_widget::canvas::Path;
use iced_winit::core::{Color, Point};
use std::ops::Range;

use super::{
    Canvas, GAP, Layout, Sheet, WIDEST, caps,
    caps::Badges,
    lane::{LEFT, Lane},
    list, pads,
    pen::{self, Side::*},
    rows,
    sound::{above, area, stroke},
    timeline::Names,
};
use crate::{
    contract::{self, Chart, Row, RowKind},
    look::{self, DIM, PLAYED, PLAYED_HOT, mix, muted, text},
    meter::{FLOOR, HOT, along},
    song::{COUNT, step},
    studio::Studio,
};

/// The heights of a row, and the sizes of its text and its small print. The
/// lower one is for a song whose rows don't fit otherwise.
const TALL: (f32, f32, f32) = (42., 29., 18.);
const LOW: (f32, f32, f32) = (29., 26., 16.);

/// How much earlier a song ends above the squares of the pads.
const ABOVE_SQUARES: f32 = 8.;

/// How much of the height of its row a wave can have.
const FULL: f32 = 0.78;

/// Two bar lines are at least this far apart.
const BARS: f32 = 14.;

#[derive(Debug, Clone, PartialEq)]
struct Label {
    row: Row,
    /// The level, or what is wrong.
    value: String,
    alarm: Option<rows::Alarm>,
}

/// What changes only now and then.
#[derive(Debug, Clone, PartialEq)]
pub struct Song {
    /// The rows in sight below the click.
    window: Range<usize>,
    hidden: String,
    labels: Vec<Label>,
    /// Without what moves.
    pub chart: Chart,
    names: Names,
    top: f32,
    bottom: f32,
    /// The height of a row and its sizes.
    sizes: (f32, f32, f32),
}

/// The waves of the layers, which are drawn again only when one of them changes.
#[derive(Debug, Clone, PartialEq, Default)]
pub struct Waves {
    rows: Vec<Drawn>,
    from: f64,
    to: f64,
    revision: u64,
}

#[derive(Debug, Clone, PartialEq)]
struct Drawn {
    wave: String,
    top: f32,
    height: f32,
    lit: bool,
    dim: bool,
    take_from: Option<f64>,
}

/// What moves while the song runs.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Head {
    pub position: f64,
    pub runs: bool,
}

impl Head {
    pub fn of(studio: &Studio, chart: &Chart, now: f64) -> Self {
        let step = step(chart);
        let position = studio.song.position(now).max(0.);
        Self {
            // The clock needs whole seconds.
            position: ((position / step + 1e-6).floor() * step).max(position.floor()),
            runs: chart.runs,
        }
    }
}

impl Song {
    pub fn of(
        studio: &Studio,
        page: &contract::Page,
        chart: &Chart,
        layout: &Layout,
        now: f64,
        old: Option<&Self>,
    ) -> Self {
        let (top, mut bottom) = list::place(layout);
        if page.pads.as_ref().is_some_and(pads::at_the_foot) {
            // The names of the places are close below. They would look like titles of the
            // squares.
            bottom -= ABOVE_SQUARES;
        }
        let fits = |sizes: &(f32, f32, f32)| page.rows.len() as f32 * sizes.0 <= bottom - top;
        let sizes = if fits(&TALL) { TALL } else { LOW };
        let room = ((bottom - top) / sizes.0) as usize - 1;
        let layers = page.rows.get(1..).unwrap_or_default();
        let lit = layers.iter().position(|row| row.lit);
        // Without an old page, the rows end with the next layer.
        let first = old.map_or(usize::MAX, |old| old.window.start);
        let window = list::window(layers.len(), lit, room, first);
        let label = |row: &Row| {
            let (value, alarm) = rows::level_of(studio, &row.tracks, now);
            Label {
                row: Row {
                    wave: None,
                    ..row.clone()
                },
                value,
                alarm,
            }
        };
        let lane = Lane::whole(layout, now);
        let shown = page.rows.iter().take(1).chain(&layers[window.clone()]);
        Self {
            hidden: list::hidden(&window, layers.len()),
            labels: shown.map(label).collect(),
            window,
            names: Names::of(chart, (lane.from, lane.to)),
            chart: Chart {
                position: 0.,
                ..chart.clone()
            },
            top,
            bottom,
            sizes,
        }
    }

    /// The waves of the rows in sight.
    pub fn waves(&self, page: &contract::Page, revision: u64) -> Waves {
        let layers = page.rows.get(1..).unwrap_or_default();
        let shown = layers[self.window.clone()].iter().enumerate();
        let drawn = shown.filter_map(|(i, row)| {
            Some(Drawn {
                wave: row.wave.clone()?,
                top: self.row(i + 1),
                height: self.sizes.0,
                lit: row.lit,
                dim: row.dim || row.gone().is_some(),
                take_from: row.take_from,
            })
        });
        Waves {
            rows: drawn.collect(),
            from: self.chart.from,
            to: self.chart.to,
            revision,
        }
    }

    /// The top of a row, by its place on the page.
    fn row(&self, i: usize) -> f32 {
        self.top + i as f32 * self.sizes.0
    }

    /// The page has a place to begin at. A new song has none.
    fn is_begun(&self) -> bool {
        self.chart.runs || !self.chart.places.is_empty()
    }
}

/// The part of a wave between two places, as a line of points. `level` has one
/// value in each stretch of the chart.
fn pieces(
    levels: &[f32],
    (from, to): (f32, f32),
    point: impl Fn(f32, f32) -> Point,
) -> Vec<Vec<Point>> {
    let mut pieces: Vec<Vec<Point>> = Vec::new();
    let mut open = false;
    for (i, level) in levels.iter().enumerate() {
        let (left, right) = ((i as f32).max(from), (i as f32 + 1.).min(to));
        if level.is_nan() || left >= right {
            open = false;
            continue;
        }
        let height = along(f64::from(*level));
        if !open {
            pieces.push(vec![point(left, height)]);
        }
        let piece = pieces.last_mut().expect("a piece that is open");
        piece.push(point((left + right) / 2., height));
        // The next level begins here, or the wave ends.
        let next = levels.get(i + 1).filter(|next| !next.is_nan());
        open = next.is_some() && right < to;
        if !open {
            piece.push(point(right, height));
        }
    }
    pieces
}

/// The bar lines of a chart: the place of each, and whether it is a higher one.
/// In a long song, only every second or every fourth bar has one.
fn bars(chart: &Chart, width: f32) -> Vec<(f64, bool)> {
    let Some(bars) = chart.bars.as_ref().filter(|bars| bars.seconds > 0.01) else {
        return Vec::new();
    };
    let apart = bars.seconds / (chart.to - chart.from) * f64::from(width);
    let mut every = 1.;
    while every * apart < f64::from(BARS) {
        every *= 2.;
    }
    let step = every * bars.seconds;
    let first = ((chart.from - bars.at) / step - 1e-6).ceil() as i64;
    let place = |n: i64| (bars.at + n as f64 * step, n.rem_euclid(4) == 0);
    let lines = (first..).map(place);
    lines
        .take_while(|(at, _)| *at <= chart.to + 0.001)
        .collect()
}

/// The labels under the chart, with the one at the place of the next take first.
/// One that would touch another one is left out.
fn labels(chart: &Chart, x: impl Fn(f64) -> f32) -> Vec<(f32, pen::Side, String, bool)> {
    let in_view = |at: f64| at >= chart.from - 0.01 && at <= chart.to + 0.01;
    let is_here = |place: &contract::Place| (place.at - chart.place).abs() < 0.1;
    let (here, other): (Vec<_>, Vec<_>) = chart.places.iter().partition(|place| is_here(place));
    let mut taken: Vec<(f32, f32)> = Vec::new();
    let mut labels = Vec::new();
    for place in here.into_iter().chain(other) {
        let (at, width) = (x(place.at), pen::width(&place.label, 26.));
        let (side, left) = if place.at <= chart.from + 0.01 {
            (Left, at)
        } else if at + width / 2. > x(chart.to) {
            (Right, at - width)
        } else {
            (Center, at - width / 2.)
        };
        let right = left + width;
        let is_free = taken
            .iter()
            .all(|(a, b)| left > b + 14. || right + 14. < *a);
        if in_view(place.at) && is_free {
            taken.push((left, right));
            labels.push((at, side, place.label.clone(), is_here(place)));
        }
    }
    labels
}

impl Sheet<'_> {
    fn song_lane(&self) -> Lane {
        Lane::whole(&self.layout, self.p.now)
    }

    /// The place of a second of the song.
    fn across(&self, chart: &Chart, at: f64) -> f32 {
        self.between((chart.from, chart.to), at)
    }

    fn between(&self, (from, to): (f64, f64), at: f64) -> f32 {
        let lane = self.song_lane();
        let part = ((at - from) / (to - from)).clamp(0., 1.);
        lane.from + (lane.to - lane.from) * part as f32
    }

    fn under(&self, lit: bool) -> Color {
        if lit {
            look::lit(self.ground)
        } else {
            self.ground
        }
    }

    /// Everything but the waves and what moves.
    pub fn song(&self, f: &mut Canvas, song: &Song) {
        let lane = self.song_lane();
        self.places(f, song, (song.top, song.bottom));
        self.timeline(f, &song.chart, &song.names);
        for (i, label) in song.labels.iter().enumerate() {
            let (y, height) = (song.row(i), song.sizes.0);
            if label.row.lit {
                self.band(f, (LEFT - 14., lane.to + 14.), y, height);
            }
            self.song_label(f, song, label, y);
            self.rect(
                f,
                lane.from,
                y + height - 1.,
                lane.to - lane.from,
                1.,
                look::RULE,
            );
            if label.row.kind == RowKind::Click {
                self.bars(f, song, &label.row, y);
            }
        }
        let base = song.bottom + 36.;
        for (x, side, label, here) in labels(&song.chart, |at| self.across(&song.chart, at)) {
            let color = if here { text() } else { muted() };
            self.text(f, (x, base), label, 26., color, side);
        }
        if song.is_begun() {
            self.marker(
                f,
                self.across(&song.chart, song.chart.place),
                song.bottom + 3.,
            );
        }
        let x = LEFT + caps::indent(song.sizes.1);
        self.hidden(f, x, base, &song.hidden);
    }

    /// The lines of the places between two heights.
    fn places(&self, f: &mut Canvas, song: &Song, (top, bottom): (f32, f32)) {
        let chart = &song.chart;
        let places = chart.places.iter().map(|place| place.at);
        for at in places.filter(|at| *at >= chart.from && *at <= chart.to) {
            let x = self.across(chart, at).min(self.song_lane().to - 1.);
            self.rect(f, x, top, 1., bottom - top, look::RULE);
        }
    }

    /// The place where the next take begins.
    fn marker(&self, f: &mut Canvas, x: f32, y: f32) {
        let u = self.layout.unit;
        let corner = |dx: f32, dy: f32| Point::new((x + dx) * u, (y + dy) * u);
        let path = Path::new(|path| {
            path.move_to(corner(0., 0.));
            path.line_to(corner(8., 10.));
            path.line_to(corner(-8., 10.));
            path.close();
        });
        f.fill(&path, text());
    }

    fn bars(&self, f: &mut Canvas, song: &Song, row: &Row, y: f32) {
        let lane = self.song_lane();
        let strength = if row.muted || row.dim { 0.45 } else { 0.9 };
        let color = mix(PLAYED, self.under(row.lit), strength);
        let height = song.sizes.0;
        for (at, high) in bars(&song.chart, lane.to - lane.from) {
            let tall = height * if high { 0.6 } else { 0.34 };
            let x = self.across(&song.chart, at).min(lane.to - 1.5);
            self.rect(f, x, y + height - 1. - tall, 1.5, tall, color);
        }
    }

    fn song_label(&self, f: &mut Canvas, song: &Song, label: &Label, y: f32) {
        let Label { row, value, alarm } = label;
        let lane = self.song_lane();
        let (height, size, small) = song.sizes;
        let under = self.under(row.lit);
        let base = look::centered(y + height / 2., size);
        let x = LEFT + caps::indent(size);
        // The next layer is only a possibility until somebody plays it.
        let color = match row.kind {
            _ if row.dim || row.gone().is_some() => DIM,
            RowKind::Click if row.muted => DIM,
            RowKind::New if !row.lit => muted(),
            _ => text(),
        };
        let print = if color == DIM { DIM } else { muted() };
        let (color, print, under) = match alarm {
            Some(alarm) => {
                let ink = self.alarm(f, *alarm, (LEFT - 14., lane.number + 14.), y, height);
                (ink.0, ink.0, ink.1)
            }
            None => (color, print, under),
        };
        if let Some(cap) = &row.cap {
            self.row_key(f, (LEFT, base), cap, size, (print, under));
        }
        // The level keeps its room, so that nothing moves when somebody plays.
        let mut right = lane.number;
        if !row.tracks.is_empty() {
            let ink = if row.kind == RowKind::New && !row.lit && alarm.is_none() {
                muted()
            } else {
                color
            };
            self.text(f, (right, base), value, size, ink, Right);
            right -= pen::width(value, size).max(pen::width(WIDEST, size)) + GAP;
        }
        let badges = Badges {
            muted: row.muted,
            soloed: row.soloed,
            solos: true,
            short: false,
        };
        if let Some(words) = row.gone() {
            self.text(f, (right, base), words, small + 3., DIM, Right);
            right -= pen::width(words, small + 3.) + GAP;
        } else if alarm.is_none() {
            self.badges(f, (right, base), badges, size, under);
            right -= badges.width(size);
        }
        let mut x = GAP
            + if row.typing {
                self.typed(f, (x, base), &row.name, size, right - x)
            } else {
                self.name_from(f, (x, base), &row.name, (20., size), color, right - x);
                x + pen::width(&row.name, size)
            };
        let keys = row.caps.len() as f32 * (1.24 * 1.1 * small + 7.);
        let Some(words) = list::beginning(&row.print, small, right - x - keys) else {
            return;
        };
        for key in &row.caps {
            let edge = mix(muted(), under, 0.55);
            x += self.little_key(f, (x, base), key, 1.1 * small, (print, edge, under)) + 7.;
        }
        self.text(f, (x, base), words, small, print, Left);
    }

    /// The waves of the layers. What a take replaces is pale from its start on.
    pub fn waves(&self, f: &mut Canvas, waves: &Waves) {
        let view = (waves.from, waves.to);
        for row in &waves.rows {
            let levels = (self.studio.song.waves).across(&row.wave, waves.from, waves.to);
            let under = self.under(row.lit);
            let strength = if row.dim { 0.45 } else { 1. };
            let usual = [PLAYED, PLAYED_HOT].map(|color| mix(color, under, strength));
            let pale = [mix(PLAYED, under, 0.4); 2];
            let place = (row.top, row.height);
            match row.take_from {
                None => self.wave(f, place, &levels, view, view, usual),
                Some(from) => {
                    self.wave(f, place, &levels, view, (waves.from, from), usual);
                    self.wave(f, place, &levels, view, (from, waves.to), pale);
                }
            }
        }
    }

    /// The lines of a wave between two seconds of the song.
    fn lines(
        &self,
        (top, height): (f32, f32),
        levels: &[f32],
        view: (f64, f64),
        (from, to): (f64, f64),
    ) -> Vec<Vec<Point>> {
        let (u, base) = (self.layout.unit, top + height - 1.);
        let stretch = |at: f64| ((at - view.0) / (view.1 - view.0) * COUNT as f64) as f32;
        let lane = self.song_lane();
        let wide = (lane.to - lane.from) / COUNT as f32;
        let point = |i: f32, tall: f32| {
            let y = base - FULL * (height - 1.) * tall;
            Point::new((lane.from + i * wide) * u, y * u)
        };
        let mut lines = pieces(levels, (stretch(from), stretch(to)), point);
        // A line this low is no higher than the rule under it.
        lines.retain(|line| line.iter().any(|point| point.y < (base - 0.6) * u));
        lines
    }

    fn wave(
        &self,
        f: &mut Canvas,
        (top, height): (f32, f32),
        levels: &[f32],
        view: (f64, f64),
        part: (f64, f64),
        [fill, hot]: [Color; 2],
    ) {
        let (u, base) = (self.layout.unit, top + height - 1.);
        let edge = (base - FULL * (height - 1.) * along(HOT)) * u;
        for line in self.lines((top, height), levels, view, part) {
            area(f, &line, base * u, fill);
            if hot == fill {
                continue;
            }
            for part in above(&line, edge) {
                area(f, &part, edge, hot);
            }
        }
    }

    /// The sound of the player and the position.
    pub fn song_now(&self, f: &mut Canvas, song: &Song, head: Head) {
        let chart = &song.chart;
        let view = (chart.from, chart.to);
        self.near(f, song, head);
        for (i, Label { row, .. }) in song.labels.iter().enumerate() {
            let place = (song.row(i), song.sizes.0);
            if let Some(from) = row.take_from {
                self.take(f, song, row, place, (from, head.position));
            } else if row.kind == RowKind::New && !row.tracks.is_empty() {
                // Somebody plays along, and it isn't in the song.
                if chart.runs && self.p.count.is_none() {
                    let levels = self.live(&row.tracks, view, head.position);
                    for line in self.lines(place, &levels, view, (chart.from, head.position)) {
                        stroke(f, &line, 2. * self.layout.unit, look::UNSAVED);
                    }
                }
                self.now(f, chart, row, place, head.position);
            }
        }
        if song.is_begun() && head.position >= chart.from && head.position <= chart.to {
            let x = self.across(chart, head.position) - 1.5;
            let color = if head.runs { text() } else { muted() };
            let top = self.playhead_top(song);
            self.rect(f, x, top, 3., song.bottom - top, color);
        }
    }

    /// The sound of the take, over what the layer had there before.
    fn take(
        &self,
        f: &mut Canvas,
        song: &Song,
        row: &Row,
        (top, height): (f32, f32),
        (from, position): (f64, f64),
    ) {
        let chart = &song.chart;
        let view = (chart.from, chart.to);
        let (from, position) = (from.max(chart.from), position.min(chart.to));
        if position <= from {
            return;
        }
        let (left, right) = (self.across(chart, from), self.across(chart, position));
        let under = self.under(row.lit);
        self.rect(f, left, top + 1., right - left, height - 2., under);
        if !row.lit {
            let places = chart.places.iter().map(|place| place.at);
            for at in places.filter(|at| *at >= from && *at <= position) {
                self.rect(f, self.across(chart, at), top, 1., height, look::RULE);
            }
        }
        let levels = self.live(&row.tracks, view, position);
        let colors = [look::SAVED, look::SAVED_HOT];
        self.wave(f, (top, height), &levels, view, (from, position), colors);
    }

    /// The levels that the screen heard in each stretch of the chart, until the
    /// position. The last one stays until the next line comes.
    fn live(&self, tracks: &[String], (from, to): (f64, f64), position: f64) -> Vec<f32> {
        let wave = self.studio.song.played.wave(tracks);
        let step = (to - from) / COUNT as f64;
        let end = (((position - from) / step).ceil().max(0.) as usize).min(COUNT);
        let level = |i: usize| {
            let at = from + i as f64 * step;
            wave.highest(at, at + step)
        };
        let mut levels: Vec<f32> = (0..end).map(level).collect();
        if let Some(last) = levels.iter().rposition(|level| !level.is_nan())
            && (levels.len() - last) as f64 * step < 1.1 + step
        {
            let level = levels[last];
            levels[last..].fill(level);
        }
        levels
    }

    /// The level of this moment beside the position, for somebody who is about to
    /// play.
    fn now(&self, f: &mut Canvas, chart: &Chart, row: &Row, place: (f32, f32), position: f64) {
        if self.p.still || position < chart.from || position > chart.to {
            return;
        }
        let recent = |name: &String| {
            let sound = self.studio.history.tracks.get(name)?;
            let samples = sound.detail.iter().rev();
            let recent = samples.take_while(|sample| self.p.now - sample.at < 0.3);
            recent.map(|sample| sample.peak).reduce(f64::max)
        };
        let level = row.tracks.iter().filter_map(recent).reduce(f64::max);
        let Some(level) = level.filter(|level| *level > FLOOR) else {
            return;
        };
        let (top, height) = place;
        let tall = FULL * (height - 1.) * along(level);
        let beside = if position > 1. { -9. } else { 4. };
        let x = self.across(chart, position) + beside;
        let color = if self.p.fixed.words.between {
            look::SAVED
        } else {
            muted()
        };
        self.rect(f, x, top + height - 1. - tall, 6., tall, color);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn chart(to: f64, place: f64, places: &[(f64, &str)]) -> Chart {
        let place_of = |(at, label): &(f64, &str)| serde_json::json!({"at": at, "label": label});
        let places: Vec<_> = places.iter().map(place_of).collect();
        let chart = serde_json::json!({
            "from": 0, "to": to, "position": 0, "place": place, "places": places,
            "bars": {"at": 1.2, "seconds": 2.4}, "sampleRate": 48000,
        });
        serde_json::from_value(chart).unwrap()
    }

    #[test]
    fn the_bars_of_a_long_song_are_as_far_apart_as_those_of_a_short_one() {
        for (to, step, count) in [(60., 2.4, 25), (240., 4.8, 50), (960., 19.2, 50)] {
            let lines = bars(&chart(to, 0., &[]), 1300.);
            assert_eq!(lines.len(), count, "{to}");
            assert!((lines[1].0 - lines[0].0 - step).abs() < 1e-6, "{to}");
            let high: Vec<_> = lines.iter().map(|(_, high)| *high).collect();
            assert_eq!(high[..5], [true, false, false, false, true], "{to}");
        }
        let mut free = chart(60., 0., &[]);
        free.bars = None;
        assert!(bars(&free, 1300.).is_empty());
    }

    #[test]
    fn a_label_stays_on_the_page_and_the_place_of_the_next_take_has_one() {
        liken_iced::font::load();
        let places = [
            (0., "start"),
            (3., "verse"),
            (24., "chorus"),
            (59.6, "0:59"),
        ];
        let shown = |place: f64| {
            let chart = chart(60., place, &places);
            let labels = labels(&chart, |at| 560. + 1300. * (at / 60.) as f32);
            let words = labels.into_iter().map(|(x, side, label, here)| {
                let right = match side {
                    Left => x + pen::width(&label, 26.),
                    Center => x + pen::width(&label, 26.) / 2.,
                    Right => x,
                };
                assert!(right <= 1860., "{label}");
                (label, here)
            });
            words.collect::<Vec<_>>()
        };
        let words = |list: &[(&str, bool)]| -> Vec<(String, bool)> {
            list.iter()
                .map(|(word, here)| (word.to_string(), *here))
                .collect()
        };
        let start = [("start", true), ("chorus", false), ("0:59", false)];
        assert_eq!(shown(0.), words(&start));
        let verse = [("verse", true), ("chorus", false), ("0:59", false)];
        assert_eq!(shown(3.), words(&verse));
    }

    #[test]
    fn a_wave_has_a_piece_for_each_time_with_sound() {
        let nothing = f32::NAN;
        let levels = [-20., -20., nothing, -10., f32::NEG_INFINITY, nothing];
        let point = |x: f32, tall: f32| Point::new(x, tall);
        let all = pieces(&levels, (0., 6.), point);
        let ends: Vec<_> = all
            .iter()
            .map(|piece| (piece[0].x, piece[piece.len() - 1].x))
            .collect();
        assert_eq!(ends, [(0., 2.), (3., 5.)]);
        assert_eq!(all[0][0].y, 0.5);
        assert_eq!(all[1].last().unwrap().y, 0., "silence");
        let part = pieces(&levels, (0.5, 3.25), point);
        assert_eq!(part[0][0].x, 0.5);
        assert_eq!(part[1].last().unwrap().x, 3.25);
    }
}
