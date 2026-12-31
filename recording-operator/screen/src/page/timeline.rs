//! The chords of a song. Its timeline has all of them, above the layers and at the scale of
//! their chart: a line for each chord, and its name where it has room. Above that are the
//! chord at the playhead and the ones after it, large enough to read while somebody plays.
//!
//! The names have one size in the whole song. When they don't all fit at a size that people
//! read from across a room, none of them is at its place. Each section then has the row that
//! goes around in it. A row of names with silent gaps would be a wrong chart.
//!
//! Where nobody is sure of the chord, its place stays empty, and the line has a gap.
mod rows;

use super::{
    Canvas, Sheet,
    chords::{EDGE, FILL, GAP, INSIDE, LARGE, STILL_LARGE, width},
    lane::Lane,
    list,
    song::{Head, Song},
};
use iced_winit::core::{Color, Rectangle};
use rows::{MORE, Stretch};

use crate::{
    contract::{Chart, SongChord},
    look::{self, mix, muted, text},
};

/// The chart of the tuner on the page of such a song, as its top and its height.
pub const TUNER: (f32, f32) = (116., 124.);

/// The chord at the playhead and the next ones: the top, the height, and the baseline.
const NEAR: (f32, f32, f32) = (252., 94., 323.);

/// The top of the timeline, and the baseline of its names. The line of a chord is below its
/// name, and the first row begins below that.
const TOP: f32 = 366.;
const BASE: f32 = 416.;
const LINE: (f32, f32) = (430., 5.);

/// The sizes that the names of the timeline can have, and the space between two of them.
const SIZES: [f32; 3] = [44., 38., 32.];
const APART: f32 = 10.;

/// The most chords beside each other in the large line, and the size of those after the next.
const MOST: usize = 4;
const LATER: f32 = 48.;

/// The box of a row: its top, its height, and the space inside at both ends. Its names have
/// a size of their own.
const BOX: (f32, f32, f32) = (374., 48., 12.);
const BOX_BASE: f32 = 410.;
const BOX_SIZE: f32 = 32.;

/// The space between two names of a row.
const BETWEEN: f32 = 14.;

/// The names on the timeline.
#[derive(Debug, Clone, PartialEq)]
pub enum Names {
    /// Every name at its place, with one size.
    Placed(f32),
    Rows(Vec<Stretch>),
}

impl Names {
    /// The names for a lane with this left and right edge.
    pub fn of(chart: &Chart, lane: (f32, f32)) -> Self {
        let place = |at: f64| across(chart, lane, at);
        let ends = named(chart).skip(1).map(|next| place(next.at) - APART);
        let ends: Vec<f32> = ends.chain([lane.1]).collect();
        let fits = |size: &f32| {
            let mut all = named(chart).zip(&ends);
            all.all(|(chord, end)| place(chord.at) + width(&chord.name, *size) <= *end)
        };
        if let Some(size) = SIZES.into_iter().find(fits) {
            return Self::Placed(size);
        }
        let room = |from: f64, to: f64| place(to) - place(from) - 4. - 2. * BOX.2;
        Self::Rows(rows::fit(rows::stretches(chart), room, row_width))
    }
}

/// The chords that have a name.
fn named(chart: &Chart) -> impl Iterator<Item = &SongChord> {
    chart.chords.iter().filter(|chord| !chord.name.is_empty())
}

/// The width of some names of a row, with the ellipsis when more chords follow.
fn row_width(names: &[String], more: bool) -> f32 {
    let words = names.iter().map(|name| width(name, BOX_SIZE));
    let words = words.chain(more.then(|| width(MORE, BOX_SIZE)));
    words.map(|wide| wide + BETWEEN).sum::<f32>() - BETWEEN
}

/// The place of a second of the song in a lane.
fn across(chart: &Chart, (from, to): (f32, f32), at: f64) -> f32 {
    let part = ((at - chart.from) / (chart.to - chart.from)).clamp(0., 1.);
    from + (to - from) * part as f32
}

/// The chord that sounds at a second of the song, and the first one after it.
fn at(chords: &[SongChord], second: f64) -> (Option<usize>, usize) {
    // The playhead moves by whole pixels, and can be a little before the second of control.
    let next = chords.partition_point(|chord| chord.at <= second + 0.02);
    let now = next.checked_sub(1).filter(|i| chords[*i].to > second);
    (now, next)
}

/// How many chords are beside each other in the large line, and the size of the chord of now
/// and of the next one. Both stay the same in the whole song, whatever sounds.
fn places(chords: &[SongChord], wide: f32) -> (usize, f32) {
    let longest = chords
        .iter()
        .map(|chord| width(&chord.name, 1.))
        .fold(0.1, f32::max);
    let fit = |count: usize| (wide / count as f32 - 2. * GAP - 2. * INSIDE) / longest;
    let count = (2..=MOST)
        .rev()
        .find(|count| fit(*count) >= STILL_LARGE)
        .unwrap_or(2);
    (count, fit(count).min(LARGE))
}

impl Sheet<'_> {
    fn chord_lane(&self) -> (f32, f32) {
        let lane = Lane::whole(&self.layout, self.p.now);
        (lane.from, lane.to)
    }

    /// The top of the line of the position. It goes through the timeline of the chords.
    pub fn playhead_top(&self, song: &Song) -> f32 {
        let has_chords = !song.chart.chords.is_empty();
        if has_chords {
            TOP
        } else {
            list::place(&self.layout).0
        }
    }

    /// All chords of the song.
    pub fn timeline(&self, f: &mut Canvas, chart: &Chart, names: &Names) {
        let lane = self.chord_lane();
        for chord in named(chart) {
            self.stretch(f, chart, lane, chord, look::PLAYED);
        }
        match names {
            Names::Placed(size) => {
                for chord in named(chart) {
                    let x = across(chart, lane, chord.at);
                    self.chord(f, (x, BASE), &chord.name, *size, muted());
                }
            }
            Names::Rows(rows) => {
                for row in rows {
                    self.row_of_chords(f, chart, lane, row);
                }
            }
        }
    }

    /// The names of a stretch, in a box that is as long as the stretch. So nobody takes one of
    /// them for the chord at that place.
    fn row_of_chords(&self, f: &mut Canvas, chart: &Chart, lane: (f32, f32), row: &Stretch) {
        let u = self.layout.unit;
        let (from, to) = (across(chart, lane, row.from), across(chart, lane, row.to));
        let (top, height, inside) = BOX;
        let shape = Rectangle {
            x: from * u,
            y: top * u,
            width: (to - from - 4.).max(1.) * u,
            height: height * u,
        };
        f.fill(
            &look::rounded(shape, 6. * u),
            mix(look::RULE, self.ground, 0.5),
        );
        let mut x = from + inside;
        let names = row.names.iter().map(String::as_str);
        for name in names.chain(row.more.then_some(MORE)) {
            x = self.chord(f, (x, BOX_BASE), name, BOX_SIZE, muted()) + BETWEEN;
        }
    }

    /// The line of a chord, from its start to its end. The gap says that another one begins.
    fn stretch(
        &self,
        f: &mut Canvas,
        chart: &Chart,
        lane: (f32, f32),
        chord: &SongChord,
        ink: Color,
    ) {
        let from = across(chart, lane, chord.at);
        let to = across(chart, lane, chord.to);
        self.rect(f, from, LINE.0, (to - from - 2.).max(1.), LINE.1, ink);
    }

    /// The chord at the playhead and the ones after it. One without a name keeps its place, so
    /// nobody takes the one after it for the next one.
    pub fn near(&self, f: &mut Canvas, song: &Song, head: Head) {
        let chart = &song.chart;
        let chords = &chart.chords;
        let lane = self.chord_lane();
        let (count, size) = places(chords, lane.1 - lane.0);
        let wide = (lane.1 - lane.0) / count as f32;
        let (now, next) = at(chords, head.position);
        let (top, height, base) = NEAR;
        if let Some(i) = now {
            let chord = &chords[i];
            self.tile(f, (lane.0, top), (wide - GAP, height), false);
            let over = (head.position - chord.at) / (chord.to - chord.at).max(0.01);
            let long = over.clamp(0., 1.) as f32 * (wide - GAP - 2. * EDGE);
            self.rect(
                f,
                lane.0 + EDGE,
                top + height - FILL,
                long,
                FILL,
                look::HAND,
            );
            if !chord.name.is_empty() {
                self.chord(f, (lane.0 + INSIDE, base), &chord.name, size, text());
                self.stretch(f, chart, lane, chord, text());
            }
        }
        for (i, chord) in chords[next..].iter().take(count - 1).enumerate() {
            let x = lane.0 + (i + 1) as f32 * wide + INSIDE;
            let (size, ink) = match i {
                0 => (size, look::HAND),
                _ => (size.min(LATER), mix(muted(), self.ground, 0.85)),
            };
            self.chord(f, (x, base), &chord.name, size, ink);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The lane of a full HD screen.
    const LANE: (f32, f32) = (560., 1860.);

    /// A song of this many seconds with chords of the same length.
    fn song(names: &str, seconds: f64) -> Chart {
        let names: Vec<_> = names.split_whitespace().collect();
        let each = seconds / names.len() as f64;
        let chords = names.iter().enumerate().map(|(i, name)| {
            serde_json::json!({"at": i as f64 * each, "to": (i + 1) as f64 * each, "name": name})
        });
        serde_json::from_value(serde_json::json!({
            "from": 0, "to": seconds, "position": 0, "place": 0, "places": [],
            "chords": chords.collect::<Vec<_>>(), "sampleRate": 48000,
        }))
        .unwrap()
    }

    /// Checks that no two names touch, and that each one is as large as the smallest size.
    fn expect_apart(chart: &Chart, name: &str) {
        let mut spans: Vec<(f32, f32)> = match Names::of(chart, LANE) {
            Names::Placed(size) => {
                assert!(size >= 32., "{name}: {size}");
                let span = |chord: &SongChord| {
                    let from = across(chart, LANE, chord.at);
                    (from, from + width(&chord.name, size))
                };
                named(chart).map(span).collect()
            }
            Names::Rows(rows) => {
                let span = |row: &Stretch| {
                    let from = across(chart, LANE, row.from) + BOX.2;
                    (from, from + row_width(&row.names, row.more))
                };
                rows.iter().map(span).collect()
            }
        };
        spans.push((LANE.1, LANE.1));
        for pair in spans.windows(2) {
            assert!(pair[0].1 <= pair[1].0, "{name}: {pair:?}");
        }
    }

    #[test]
    fn a_short_section_keeps_its_names_inside() {
        for beginning in [2.4, 7.2, 19.2] {
            let mut chart = song(&["F#m7b5 B7 Em C#m7b5"; 19].join(" "), 190.);
            let place = |at: f64| serde_json::json!({"at": at, "label": "A"});
            let places = [0., beginning, 100., 185.].map(place).to_vec();
            chart.places = serde_json::from_value(places.into()).unwrap();
            expect_apart(&chart, &format!("a section at {beginning}"));
        }
    }

    #[test]
    fn names_never_touch_and_never_get_small() {
        for (name, row, times, seconds) in [
            ("a few", "Am F C G", 2, 20.),
            ("a minute", "Am F C G", 6, 60.),
            ("three minutes", "Am F C G", 19, 190.),
            ("long names", "F#m7b5 B7 Em C#m7b5", 3, 60.),
            ("long names in a long song", "F#m7b5 B7 Em C#m7b5", 19, 190.),
            ("a name for each second", "Am F C G E D A", 40, 280.),
        ] {
            expect_apart(&song(&vec![row; times].join(" "), seconds), name);
        }
    }

    #[test]
    fn all_names_are_at_their_places_or_none_is() {
        let placed = |row: &str, times: usize| {
            let chart = song(&vec![row; times].join(" "), 60.);
            matches!(Names::of(&chart, LANE), Names::Placed(_))
        };
        assert!(placed("Am F C G", 4));
        assert!(!placed("Am F C G", 12));
        // One long name moves the others too.
        assert!(!placed("Am F C F#m7b5/C#", 4));
    }

    #[test]
    fn the_chord_at_the_playhead_and_the_next_one() {
        let mut chart = song("Am F C G", 8.);
        chart.chords[1].to = 3.;
        for (name, second, want) in [
            ("the start", 0., (Some(0), 1)),
            ("in the count-in", -1., (None, 0)),
            ("in the first one", 1.9, (Some(0), 1)),
            ("a change", 2., (Some(1), 2)),
            ("a silence", 3.5, (None, 2)),
            ("the last one", 7., (Some(3), 4)),
            ("after the end", 9., (None, 4)),
        ] {
            assert_eq!(at(&chart.chords, second), want, "{name}");
        }
    }

    #[test]
    fn a_name_can_go_on_over_a_place_that_nobody_is_sure_of() {
        let mut chart = song("Am F C F#m7b5 G", 14.);
        assert!(matches!(Names::of(&chart, LANE), Names::Placed(_)));
        chart.chords[4].at = 8.6;
        assert!(matches!(Names::of(&chart, LANE), Names::Rows(_)));
        chart.chords[4].name.clear();
        assert!(matches!(Names::of(&chart, LANE), Names::Placed(_)));
    }
}
