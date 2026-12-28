//! The waves of the layers, from `GET /waves`. A wave stays on the page until
//! the next one of its layer comes, so a layer never disappears for a moment.

use super::Played;
use crate::contract::{Chart, Page, PageName};

/// How many values a wave has across the chart. On a page that is 1920 wide,
/// that is one in about 3 pixels.
pub const COUNT: usize = 400;

/// The least number of frames for one value.
const LEAST: f64 = 480.;

/// One request, with its place and its step in frames of the song.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Request {
    pub wave: String,
    pub from: i64,
    pub step: i64,
    pub rate: u32,
}

/// The waves that this page needs.
pub fn wanted(page: &Page) -> Vec<Request> {
    let chart = page.chart.as_ref().filter(|chart| {
        page.name == PageName::Song && chart.sample_rate > 0 && chart.to > chart.from
    });
    let Some(chart) = chart else {
        return Vec::new();
    };
    let waves = page.rows.iter().filter_map(|row| row.wave.as_ref());
    waves.map(|wave| request(wave, chart)).collect()
}

fn request(wave: &str, chart: &Chart) -> Request {
    let rate = f64::from(chart.sample_rate);
    let step = ((chart.to - chart.from) * rate / COUNT as f64).ceil();
    Request {
        wave: wave.into(),
        from: (chart.from * rate).round() as i64,
        step: step.max(LEAST) as i64,
        rate: chart.sample_rate,
    }
}

/// Some values of a wave, as they arrive.
#[derive(Debug, Clone, PartialEq)]
pub struct Piece {
    pub request: Request,
    /// The place of the first value, in frames.
    pub from: i64,
    /// A null is silence.
    pub peaks: Vec<Option<f32>>,
    /// The answer has everything with this piece.
    pub whole: bool,
}

/// Levels at even distances, in seconds of the song. A value is NaN where nobody
/// knows it.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Wave {
    pub from: f64,
    pub step: f64,
    pub peaks: Vec<f32>,
}

impl Wave {
    /// The highest level between two places, or NaN when nobody knows any.
    pub fn highest(&self, from: f64, to: f64) -> f32 {
        if self.step <= 0. {
            return f32::NAN;
        }
        // A place that is on an edge belongs to the value after it.
        let index = |at: f64| ((at - self.from) / self.step + 1e-6).floor().max(0.) as usize;
        let first = index(from);
        if to <= self.from || first >= self.peaks.len() {
            return f32::NAN;
        }
        let end = ((to - self.from) / self.step - 1e-6).ceil().max(0.) as usize;
        let end = end.clamp(first + 1, self.peaks.len());
        self.peaks[first..end]
            .iter()
            .fold(f32::NAN, |a, b| a.max(*b))
    }
}

/// The wave of one row, and the one that replaces it.
#[derive(Debug, Clone, Default, PartialEq)]
struct Shown {
    /// The name of the row.
    row: String,
    wave: String,
    old: Vec<Wave>,
    new: Option<(Request, Wave)>,
}

impl Shown {
    fn highest(&self, from: f64, to: f64) -> f32 {
        let new = self.new.iter().map(|(_, wave)| wave);
        let mut waves = new.chain(self.old.iter().rev());
        let known = waves.find_map(|wave| Some(wave.highest(from, to)).filter(|p| !p.is_nan()));
        known.unwrap_or(f32::NAN)
    }
}

/// How many old waves of one row wait for the new one. A person can change a
/// layer faster than a slow archive answers.
const KEPT: usize = 3;

#[derive(Debug, Default)]
pub struct Waves {
    shown: Vec<Shown>,
    /// It changes with each value that the page could draw.
    pub revision: u64,
    /// The row of the take that is being played, with its tracks and its place.
    take: Option<(String, Vec<String>)>,
}

impl Waves {
    /// Nothing is open. The next song starts with nothing.
    pub(super) fn closed(&self) -> Self {
        Self {
            revision: self.revision + u64::from(!self.shown.is_empty()),
            ..Self::default()
        }
    }

    /// Keeps the waves that the rows of this page name, and for a new one the
    /// wave that its layer had. A layer that was just played has the sound of the
    /// take.
    pub(super) fn hear(&mut self, page: &Page, played: &Played) {
        let rows: Vec<_> = page
            .rows
            .iter()
            .filter_map(|row| Some((&row.name, row.wave.as_ref()?)))
            .collect();
        let take = page.rows.iter().find(|row| row.take_from.is_some());
        let take = take.map(|row| (row.name.clone(), row.tracks.clone()));
        let over = std::mem::replace(&mut self.take, take);
        let same = self.shown.len() == rows.len()
            && (self.shown.iter().zip(&rows))
                .all(|(shown, (name, wave))| shown.wave == **wave && shown.row == **name);
        if same {
            return;
        }
        let named = |shown: &Shown| rows.iter().any(|(_, wave)| shown.wave == **wave);
        let paired = self.shown.len() == rows.len();
        let next = rows.iter().enumerate().map(|(i, (name, wave))| {
            let (name, wave) = (name.to_string(), wave.to_string());
            if let Some(held) = self.shown.iter().find(|shown| shown.wave == wave) {
                return Shown {
                    row: name,
                    ..held.clone()
                };
            }
            // The layer itself says nothing about which one it was. It has the
            // same name, or the same place.
            let free = |shown: &&Shown| !named(shown);
            let by_name = self
                .shown
                .iter()
                .find(|shown| free(shown) && shown.row == name);
            let by_place = self.shown.get(i).filter(|_| paired).filter(free);
            let before = by_name.or(by_place).cloned().unwrap_or_default();
            let mut old = before.old;
            old.extend(before.new.map(|(_, wave)| wave));
            if let Some((_, tracks)) = over.as_ref().filter(|(row, _)| *row == name) {
                old.push(played.wave(tracks));
            }
            old.drain(..old.len().saturating_sub(KEPT));
            Shown {
                row: name,
                wave,
                old,
                new: None,
            }
        });
        self.shown = next.collect();
        self.revision += 1;
    }

    /// Takes a piece of an answer. One that no row names any more changes
    /// nothing.
    pub(crate) fn merge(&mut self, piece: &Piece) {
        let Piece { request, .. } = piece;
        let mut shown = self.shown.iter_mut();
        let Some(shown) = shown.find(|shown| shown.wave == request.wave) else {
            return;
        };
        let rate = f64::from(request.rate);
        if shown.new.as_ref().is_none_or(|(held, _)| held != request) {
            // The wave with another step stays until this one is there.
            shown.old.extend(shown.new.take().map(|(_, wave)| wave));
            let wave = Wave {
                from: request.from as f64 / rate,
                step: request.step as f64 / rate,
                peaks: vec![f32::NAN; COUNT],
            };
            shown.new = Some((request.clone(), wave));
        }
        let (_, wave) = shown.new.as_mut().expect("it was added");
        let first = (piece.from - request.from) / request.step;
        for (i, peak) in (first..).zip(&piece.peaks) {
            let place = usize::try_from(i).ok();
            if let Some(value) = place.and_then(|i| wave.peaks.get_mut(i)) {
                *value = peak.unwrap_or(f32::NEG_INFINITY);
            }
        }
        if piece.whole {
            shown.old.clear();
        }
        self.revision += 1;
    }

    /// The highest level of a wave in each of [`COUNT`] stretches of the chart.
    pub fn across(&self, wave: &str, from: f64, to: f64) -> Vec<f32> {
        let step = (to - from) / COUNT as f64;
        let shown = self.shown.iter().find(|shown| shown.wave == wave);
        let level = |shown: &Shown, i: usize| {
            let at = from + i as f64 * step;
            shown.highest(at, at + step)
        };
        shown.map_or(Vec::new(), |shown| {
            (0..COUNT).map(|i| level(shown, i)).collect()
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::contract::Track;

    /// The page of a song with these layers, each with its name and its wave, and
    /// with this end of the chart.
    fn page(layers: &[(&str, &str)], to: f64) -> Page {
        let row = |(name, wave): &(&str, &str)| serde_json::json!({"kind": "layer", "name": name, "wave": wave});
        let rows: Vec<_> = layers.iter().map(row).collect();
        serde_json::from_value(serde_json::json!({
            "name": "song", "rows": rows,
            "chart": {"from": 0, "to": to, "position": 0, "place": 0, "sampleRate": 48000},
        }))
        .unwrap()
    }

    /// The whole wave of this row, or its first half.
    fn piece(page: &Page, wave: &str, level: f32, whole: bool) -> Piece {
        let request = wanted(page).into_iter().find(|one| one.wave == wave);
        let count = if whole { COUNT } else { COUNT / 2 };
        Piece {
            request: request.unwrap(),
            from: 0,
            peaks: vec![Some(level); count],
            whole,
        }
    }

    /// The level in the first and in the last stretch of the chart.
    fn ends(waves: &Waves, wave: &str, to: f64) -> (f32, f32) {
        let all = waves.across(wave, 0., to);
        (all[0], all[COUNT - 1])
    }

    #[test]
    fn a_request_covers_the_chart() {
        let page = page(&[("guitar", "l1-4"), ("vocal", "l2-1")], 60.);
        let requests = wanted(&page);
        assert_eq!(requests.len(), 2);
        assert_eq!((requests[0].from, requests[0].step), (0, 7200));
        let mut list = page.clone();
        list.name = PageName::Songs;
        assert_eq!(wanted(&list), []);
    }

    #[test]
    fn a_wave_stays_until_the_next_one_of_its_layer_comes() {
        let mut waves = Waves::default();
        let played = Played::default();
        let first = page(&[("guitar", "l1-4"), ("vocal", "l2-1")], 60.);
        waves.hear(&first, &played);
        waves.merge(&piece(&first, "l1-4", -10., true));
        // Another take, and then the input too, so the layer has another name.
        for (name, wave) in [("guitar", "l1-5"), ("bass", "l1-6")] {
            waves.hear(&page(&[(name, wave), ("vocal", "l2-1")], 60.), &played);
            assert_eq!(ends(&waves, wave, 60.), (-10., -10.), "{wave}");
        }
        let next = page(&[("bass", "l1-6"), ("vocal", "l2-1")], 60.);
        waves.merge(&piece(&next, "l1-6", -30., false));
        assert_eq!(ends(&waves, "l1-6", 60.), (-30., -10.), "half of it");
        waves.merge(&piece(&next, "l1-6", -20., true));
        assert_eq!(ends(&waves, "l1-6", 60.), (-20., -20.));
        assert!(waves.across("l1-4", 0., 60.).is_empty(), "nobody names it");
    }

    #[test]
    fn an_answer_for_a_wave_that_is_gone_changes_nothing() {
        let mut waves = Waves::default();
        let old = page(&[("guitar", "l1-4")], 60.);
        waves.hear(&page(&[("guitar", "l1-5")], 60.), &Played::default());
        let revision = waves.revision;
        waves.merge(&piece(&old, "l1-4", -10., true));
        assert_eq!(waves.revision, revision);
        assert!(waves.across("l1-5", 0., 60.).iter().all(|p| p.is_nan()));
    }

    #[test]
    fn a_wave_stays_when_the_chart_gets_longer() {
        let mut waves = Waves::default();
        let (short, long) = (
            page(&[("guitar", "l1-4")], 60.),
            page(&[("guitar", "l1-4")], 120.),
        );
        waves.hear(&short, &Played::default());
        waves.merge(&piece(&short, "l1-4", -10., true));
        waves.hear(&long, &Played::default());
        let (first, last) = ends(&waves, "l1-4", 120.);
        assert!(first == -10. && last.is_nan());
        waves.merge(&piece(&long, "l1-4", -20., false));
        assert_eq!(ends(&waves, "l1-4", 60.), (-20., -20.));
    }

    /// Otherwise the row would be empty until the player has read the file.
    #[test]
    fn a_layer_that_was_just_played_has_the_sound_of_the_take() {
        let guitar = [Track {
            name: "guitar".into(),
            peak: Some(-10.),
            ..Track::default()
        }];
        let mut played = Played::default();
        for at in 0..60 {
            played.hear(&guitar, f64::from(at), true);
        }
        let mut waves = Waves::default();
        let mut take = page(&[], 60.);
        take.rows.push(crate::contract::Row {
            name: "guitar 2".into(),
            tracks: vec!["guitar".into()],
            take_from: Some(0.),
            ..Default::default()
        });
        waves.hear(&take, &played);
        waves.hear(&page(&[("guitar 2", "l2-1")], 60.), &played);
        assert_eq!(ends(&waves, "l2-1", 50.), (-10., -10.));
    }

    #[test]
    fn a_stretch_has_the_highest_level_in_it() {
        let wave = Wave {
            from: 10.,
            step: 1.,
            peaks: vec![-30., f32::NAN, -10., -20.],
        };
        for (from, to, want) in [
            (10., 11., -30.),
            (10., 13., -10.),
            (13., 14., -20.),
            (13.2, 13.4, -20.),
            (9., 10.5, -30.),
        ] {
            assert_eq!(wave.highest(from, to), want, "{from} to {to}");
        }
        for (from, to) in [(11., 12.), (8., 10.), (14., 15.)] {
            assert!(wave.highest(from, to).is_nan(), "{from} to {to}");
        }
        assert!(Wave::default().highest(0., 1.).is_nan());
    }
}
