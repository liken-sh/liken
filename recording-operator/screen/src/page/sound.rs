//! The sound of one input. Its height is the level, saved sound is filled,
//! and sound that nobody saves is an outline.
use iced_widget::canvas::{LineJoin, Path, Stroke};
use iced_winit::core::{Color, Point};

use super::{Canvas, Sheet, lane::Lane, rows::Row};
use crate::{
    history::{Sample, Sound},
    look,
    meter::{CLIP, HOT, along},
};

/// The louder side at each instant.
fn louder(sides: &[&Sound], first: f64) -> Vec<Sample> {
    let mut samples: Vec<Sample> = sides
        .iter()
        .flat_map(|sound| sound.detail.iter().filter(|s| s.at >= first))
        .copied()
        .collect();
    samples.sort_by(|a, b| a.at.total_cmp(&b.at));
    samples.dedup_by(|next, kept| {
        let same = next.at == kept.at;
        if same {
            kept.peak = kept.peak.max(next.peak);
            kept.begins &= next.begins;
        }
        same
    });
    samples
}

/// Continues the last level until now. The recorder can stop saving before it
/// sends the next level.
fn extend(samples: &mut Vec<Sample>, now: f64, unsaved_since: Option<f64>) {
    let Some(last) = samples.last().copied().filter(|last| now - last.at < 1.1) else {
        return;
    };
    let stop = unsaved_since.filter(|_| last.saved);
    let last = Sample {
        begins: false,
        ..last
    };
    samples.extend(stop.map(|at| Sample { at, ..last }));
    let saved = last.saved && stop.is_none();
    let at = now;
    samples.push(Sample { at, saved, ..last });
}

/// The spans of sound that was all saved or all lost. A time without levels
/// ends a span. Two spans that touch share their edge.
fn spans(samples: &[Sample]) -> Vec<(bool, Vec<(f64, f64)>)> {
    let mut spans: Vec<(bool, Vec<(f64, f64)>)> = Vec::new();
    let mut previous: Option<&Sample> = None;
    for sample in samples {
        let point = (sample.at, sample.peak);
        let edge = previous.filter(|old| !sample.begins && sample.at - old.at < 1.1);
        match (spans.last_mut(), edge) {
            (Some((saved, points)), Some(_)) if *saved == sample.saved => points.push(point),
            (_, Some(old)) => spans.push((sample.saved, vec![(old.at, old.peak), point])),
            _ => spans.push((sample.saved, vec![point])),
        }
        previous = Some(sample);
    }
    spans
}

/// The parts of a line above `edge`, where a smaller y is higher.
pub fn above(line: &[Point], edge: f32) -> Vec<Vec<Point>> {
    let mut parts: Vec<Vec<Point>> = Vec::new();
    let mut open = false;
    for [a, b] in line.array_windows() {
        if a.y.min(b.y) >= edge {
            open = false;
            continue;
        }
        let cross = |inside: &Point, outside: &Point| {
            let part = (edge - inside.y) / (outside.y - inside.y);
            Point::new(inside.x + (outside.x - inside.x) * part, edge)
        };
        if !open {
            parts.push(vec![if a.y < edge { *a } else { cross(b, a) }]);
        }
        let part = parts.last_mut().expect("a part that is open");
        part.push(if b.y < edge { *b } else { cross(a, b) });
        open = b.y < edge;
    }
    parts
}

/// How many steps of a wave are in one shape. The time to fill a shape grows
/// faster than its length, and the edges between shapes are on whole pixels.
const STEPS: usize = 12;

/// Fills the space between a line and its base.
pub fn area(f: &mut Canvas, line: &[Point], base: f32, color: Color) {
    for from in (0..line.len() - 1).step_by(STEPS) {
        let part = &line[from..line.len().min(from + STEPS + 1)];
        let path = Path::new(|path| {
            path.move_to(Point::new(part[0].x, base));
            for point in part {
                path.line_to(*point);
            }
            path.line_to(Point::new(part[part.len() - 1].x, base));
            path.close();
        });
        f.fill(&path, color);
    }
}

pub fn stroke(f: &mut Canvas, line: &[Point], width: f32, color: Color) {
    let path = Path::new(|path| {
        path.move_to(line[0]);
        for point in &line[1..] {
            path.line_to(*point);
        }
    });
    let stroke = Stroke::default()
        .with_color(color)
        .with_width(width)
        .with_line_join(LineJoin::Round);
    f.stroke(&path, stroke);
}

impl Sheet<'_> {
    pub fn sound(&self, f: &mut Canvas, row: &Row) {
        let lane = self.lane(row);
        let base = row.place.top + row.place.height;
        let height = 0.88 * row.place.height;
        let shown = super::rows::shown(self.studio, &row.tracks);
        let mut samples = louder(&shown, lane.first() - 1.1);
        if shown.iter().any(|sound| sound.measured) {
            extend(&mut samples, self.p.now, self.studio.history.unsaved_since);
        }
        let u = self.layout.unit;
        let hot = (base - height * along(HOT)) * u;
        for (saved, span) in spans(&samples) {
            let line = curve(&lane, &span, base, height);
            // A line this low is no higher than the rule under it.
            if line.len() < 2 || line.iter().all(|point| point.y > (base - 0.6) * u) {
                continue;
            }
            if saved {
                area(f, &line, base * u, look::SAVED);
                for part in above(&line, hot) {
                    area(f, &part, hot, look::SAVED_HOT);
                }
            } else {
                stroke(f, &line, 2. * u, look::UNSAVED);
                for part in above(&line, hot) {
                    stroke(f, &part, 3. * u, look::UNSAVED_HOT);
                }
            }
        }
        // The label warns about what comes in. A song is heard later.
        if row.backing {
            let own = super::rows::sounds(self.studio, &row.tracks);
            samples = louder(&own, lane.first());
        }
        for clip in samples.iter().filter(|s| s.peak >= CLIP) {
            let x = lane.x(clip.at);
            if x >= lane.from {
                let left = (x - 6.).max(lane.from);
                let right = (x + 6.).min(lane.to);
                let top = row.place.top + 2.;
                self.rect(f, left, top, right - left, base - top, look::RED_TEXT);
            }
        }
    }
}

/// The part of a span that is on the page.
fn curve(lane: &Lane, span: &[(f64, f64)], base: f32, height: f32) -> Vec<Point> {
    let y = |peak: f64| base - height * along(peak);
    let mut line = Vec::new();
    for [(a, from), (b, to)] in span.array_windows() {
        if *b <= lane.first() {
            continue;
        }
        if line.is_empty() {
            let part = ((lane.first() - a) / (b - a)).max(0.) as f32;
            let start = y(*from) + (y(*to) - y(*from)) * part;
            line.push(lane.point(lane.within(*a), start));
        }
        line.push(lane.point(lane.within(*b), y(*to)));
    }
    line
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{stream::Heard, studio::Studio};

    #[test]
    fn the_last_level_is_unsaved_from_the_moment_that_the_session_stops() {
        for (saved, unsaved_since, want) in [
            (true, None, vec![(1., true), (1.5, true)]),
            (true, Some(1.2), vec![(1., true), (1.2, true), (1.5, false)]),
            (false, Some(0.2), vec![(1., false), (1.5, false)]),
        ] {
            let mut samples = vec![sample(1., -20., saved)];
            extend(&mut samples, 1.5, unsaved_since);
            let got: Vec<_> = samples.iter().map(|s| (s.at, s.saved)).collect();
            assert_eq!(got, want);
        }
    }

    fn sample(at: f64, peak: f64, saved: bool) -> Sample {
        Sample {
            at,
            saved,
            peak,
            begins: false,
        }
    }

    /// The first line of a session has no levels yet.
    #[test]
    fn no_level_is_made_up_where_none_came() {
        let mut studio = Studio::default();
        let mut hear = |now: f64, track: &str| {
            let ms = now * 1000.0;
            let line =
                format!(r#"{{"state":"ready","now":{ms},"tracks":[{{"name":"voice"{track}}}]}}"#);
            studio.hear(&Heard::Line(line), now);
            let voice = &studio.history.tracks["voice"];
            let mut samples = louder(&[voice], 0.0);
            if voice.measured {
                extend(&mut samples, now + 0.1, None);
            }
            let spans = spans(&samples).into_iter();
            let ends = spans.map(|(_, span)| (span[0].0, span[span.len() - 1].0));
            ends.collect::<Vec<_>>()
        };
        assert_eq!(hear(1.0, r#","peak":-20"#), [(1.0, 1.1)]);
        assert_eq!(hear(1.5, r#","peak":-20"#), [(1.0, 1.6)]);
        assert_eq!(hear(2.0, ""), [(1.0, 1.5)]);
        assert_eq!(hear(2.5, r#","peak":-20"#), [(1.0, 1.5), (2.5, 2.6)]);
    }

    #[test]
    fn a_pair_shows_its_louder_side() {
        let side = |peaks: [f64; 2]| {
            let mut sound = Sound::default();
            let samples = [sample(1., peaks[0], true), sample(2., peaks[1], true)];
            sound.detail.extend(samples);
            sound
        };
        let (left, right) = (side([-10., -40.]), side([-30., -20.]));
        let peaks = |samples: Vec<Sample>| samples.iter().map(|s| s.peak).collect::<Vec<_>>();
        assert_eq!(peaks(louder(&[&left, &right], 0.)), [-10., -20.]);
        assert_eq!(peaks(louder(&[&left, &right], 1.5)), [-20.]);
    }

    #[test]
    fn a_row_changes_where_the_saving_stopped_and_breaks_at_a_hole() {
        let samples = [
            sample(1., -10., true),
            sample(2., -11., true),
            sample(3., -12., false),
            sample(9., -13., false),
        ];
        let spans = spans(&samples);
        assert_eq!(
            spans,
            [
                (true, vec![(1., -10.), (2., -11.)]),
                (false, vec![(2., -11.), (3., -12.)]),
                (false, vec![(9., -13.)]),
            ]
        );
    }

    #[test]
    fn only_the_part_above_the_edge_is_pale() {
        let line = [(0., 9.), (1., 3.), (2., 3.), (3., 7.), (4., 9.), (5., 1.)]
            .map(|(x, y)| Point::new(x, y));
        let parts = above(&line, 5.);
        let x = |part: &Vec<Point>| (part[0].x, part[part.len() - 1].x);
        assert_eq!(parts.len(), 2);
        assert!((x(&parts[0]).0 - 2. / 3.).abs() < 0.01);
        assert_eq!(x(&parts[0]).1, 2.5);
        assert_eq!(x(&parts[1]), (4.5, 5.));
        assert!(parts.iter().flatten().all(|point| point.y <= 5.));
    }
}
