//! A level meter for each track, in one or more columns.

use iced_wgpu::Renderer;
use iced_widget::canvas::Frame;
use iced_winit::core::{Point, Rectangle, Size};

use super::pen::{self, Side};
use super::{Layout, snapped};
use crate::look;
use crate::meter::{Mark, Reading};
use crate::words::Track;

/// The height of a row, in canvas pixels. A list that would need shorter rows gets
/// another column.
const TALLEST: f32 = 58.0;
const SHORTEST: f32 = 42.0;

/// The most columns. With more of them, the bars are too short to read.
const COLUMNS: usize = 3;

/// The narrowest column. Fewer columns with shorter rows are easier to read
/// than names that are cut to a few letters.
const NARROWEST: f32 = 460.0;

/// The widths of the names and the values of a single column, so that a few
/// meters line up the same way in every studio.
const NAMES: f32 = 330.0;
const VALUES: f32 = 200.0;

/// The radius of the corners of a bar.
const RADIUS: f32 = 4.0;

const NO_SIGNAL: &str = "no signal";
const CLIPPING: &str = "CLIP";

/// The places of the meters in their room.
pub struct Meters<'a> {
    tracks: &'a [Track],
    room: Rectangle,
    rows: usize,
    /// The distance from one column to the next, and the width of one.
    pitch: f32,
    column: f32,
    row: f32,
    /// The type size.
    size: f32,
    name: f32,
    bar: f32,
    unit: f32,
}

impl<'a> Meters<'a> {
    pub fn new(layout: &Layout, tracks: &'a [Track], room: Rectangle) -> Self {
        let most = (room.width / layout.text(NARROWEST)) as usize;
        let columns = columns(
            tracks.len(),
            room.height / layout.text(SHORTEST),
            most.clamp(1, COLUMNS),
        );
        let rows = tracks.len().div_ceil(columns).max(1);
        let row = (room.height / rows as f32).min(layout.text(TALLEST));
        let size = (row * 0.72).min(layout.text(look::LABEL));

        let gap = layout.of(80.0);
        let pitch = (room.width + gap) / columns as f32;
        let column = pitch - gap;
        let space = layout.of(34.0);
        let widest = tracks
            .iter()
            .map(|track| pen::measure(&track.name, size, f32::INFINITY).width)
            .fold(0.0, f32::max);
        let value = pen::measure(NO_SIGNAL, size, f32::INFINITY).width;
        let (least_name, least_value) = match columns {
            1 if room.width > 3.0 * layout.of(NAMES) && !layout.wide => {
                (layout.of(NAMES), layout.of(VALUES))
            }
            _ => (0.0, 0.0),
        };
        let name = (widest.max(least_name) + space).min(column * 0.4);
        let value = value.max(least_value) + space;
        Self {
            tracks,
            room,
            rows,
            pitch,
            column,
            row,
            size,
            name,
            bar: (column - name - value).max(1.0),
            unit: layout.unit,
        }
    }

    /// The bar of one track at full scale.
    fn bar(&self, index: usize) -> Rectangle {
        let height = self.row * 0.42;
        Rectangle {
            x: self.left(index) + self.name,
            y: self.top(index) + (self.row - height) / 2.0,
            width: self.bar,
            height,
        }
    }

    fn left(&self, index: usize) -> f32 {
        self.room.x + (index / self.rows) as f32 * self.pitch
    }

    fn top(&self, index: usize) -> f32 {
        self.room.y + (index % self.rows) as f32 * self.row
    }

    /// The y of a line of text that is centered on its row.
    fn line(&self, index: usize) -> f32 {
        self.top(index) + (self.row - look::line_box(self.size)) / 2.0
    }

    /// The names and the empty bars.
    pub fn still(&self, frame: &mut Frame<Renderer>) {
        for (index, track) in self.tracks.iter().enumerate() {
            pen::write(
                frame,
                pen::cut(&track.name, self.size, self.name - 16.0 * self.unit),
                Point::new(self.left(index), self.line(index)),
                Side::Left,
                self.size,
                f32::INFINITY,
                match track.silent {
                    true => look::amber(),
                    false => look::text(),
                },
            );
            let (at, size) = snapped(self.bar(index));
            frame.fill(
                &look::rounded(Rectangle::new(at, size), RADIUS * self.unit),
                look::faded(look::track(), look::TRACK_OPACITY),
            );
        }
    }

    /// The levels, the peak marks, and what is said beside each bar.
    pub fn moving(&self, frame: &mut Frame<Renderer>, readings: &[Reading]) {
        for (index, reading) in readings.iter().take(self.tracks.len()).enumerate() {
            self.level(frame, self.bar(index), reading);
            self.mark(frame, index, reading.mark);
        }
    }

    fn level(&self, frame: &mut Frame<Renderer>, bar: Rectangle, reading: &Reading) {
        let (at, size) = snapped(Rectangle {
            width: bar.width * reading.level,
            ..bar
        });
        if size.width > 0.0 {
            let shape = Rectangle::new(at, size);
            frame.fill(&look::rounded(shape, RADIUS * self.unit), look::fill());
        }

        // The tick stands out above and below the bar, so it is visible
        // where the bar reaches it.
        let thick = 5.0 * self.unit;
        let out = 4.0 * self.unit;
        let tick = |x: f32| Rectangle {
            x,
            y: bar.y - out,
            width: thick,
            height: bar.height + 2.0 * out,
        };
        if reading.hold > 0.0 {
            let (at, size) = snapped(tick(bar.x + (bar.width * reading.hold - thick).max(0.0)));
            frame.fill_rectangle(at, size, look::text());
        }
        // The end of the bar stays red for the rest of a session in which
        // the track clipped, for someone who looks up after the song.
        if reading.clipped {
            let (at, size) = snapped(Rectangle {
                width: 2.0 * thick,
                ..tick(bar.x + bar.width)
            });
            frame.fill_rectangle(at, size, look::RED);
        }
    }

    fn mark(&self, frame: &mut Frame<Renderer>, index: usize, mark: Mark) {
        let mut right = self.left(index) + self.column;
        let (text, color) = match mark {
            Mark::Unmeasured | Mark::BelowScale => ("–".into(), look::muted()),
            Mark::Peak(level) => (format!("{level} dB"), look::muted()),
            Mark::NoSignal => (NO_SIGNAL.into(), look::amber()),
            Mark::Clipping => (CLIPPING.into(), iced_winit::core::Color::WHITE),
        };
        if mark == Mark::Clipping {
            let around = 12.0 * self.unit;
            let wide = pen::measure(&text, self.size, f32::INFINITY).width + 2.0 * around;
            let (at, size) = snapped(Rectangle::new(
                Point::new(right - wide, self.top(index) + self.row * 0.08),
                Size::new(wide, self.row * 0.84),
            ));
            frame.fill_rectangle(at, size, look::RED);
            right -= around;
        }
        pen::write(
            frame,
            text,
            Point::new(right, self.line(index)),
            Side::Right,
            self.size,
            f32::INFINITY,
            color,
        );
    }
}

/// The fewest columns that leave each row its height, when `rows` rows of
/// the shortest height fit into the room, or `most` when none does.
fn columns(tracks: usize, rows: f32, most: usize) -> usize {
    (1..most)
        .find(|columns| tracks.div_ceil(*columns) as f32 <= rows)
        .unwrap_or(most)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_long_list_has_more_columns() {
        let cases = [(1, 1), (9, 1), (10, 2), (18, 2), (27, 3), (32, 3)];
        for (tracks, want) in cases {
            assert_eq!(columns(tracks, 9.5, 3), want, "{tracks} tracks");
        }
    }

    #[test]
    fn a_narrow_room_keeps_one_column() {
        assert_eq!(columns(18, 9.5, 1), 1);
    }

    #[test]
    fn every_meter_is_inside_its_room() {
        liken_iced::font::load();
        let room = Rectangle::new(Point::new(100.0, 500.0), Size::new(1700.0, 480.0));
        let around = room.expand(0.01);
        for size in [Size::new(1920.0, 1080.0), Size::new(1280.0, 400.0)] {
            let layout = Layout::new(size);
            for count in [1, 4, 18, 32] {
                let tracks: Vec<Track> = (1..=count)
                    .map(|track| Track {
                        name: format!("track-{track}"),
                        silent: false,
                    })
                    .collect();
                let meters = Meters::new(&layout, &tracks, room);
                for index in 0..count {
                    let bar = meters.bar(index);
                    let end = Point::new(bar.x + bar.width, bar.y + bar.height);
                    assert!(
                        around.contains(bar.position()) && around.contains(end),
                        "meter {index} of {count} is outside the room"
                    );
                }
            }
        }
    }
}
