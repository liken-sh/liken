//! Mixer inputs, instrument returns and the staves that belong to them.
use super::divide::{self, Size};
use crate::{
    contract::{Line, State},
    history::Pitch,
    score::Voice,
    studio::Studio,
};

#[derive(Clone, PartialEq, Debug)]
pub struct Input {
    pub name: String,
    pub numbers: String,
    pub tracks: Vec<usize>,
    pub instrument: Option<usize>,
}

pub fn mixer(line: &Line) -> Vec<Input> {
    let tracks = &line.tracks;
    let input = |name: String, tracks: Vec<usize>, instrument| {
        let numbers = tracks
            .iter()
            .filter_map(|i| line.tracks[*i].number)
            .map(|n| n.to_string())
            .collect::<Vec<_>>()
            .join("·");
        Input {
            name,
            numbers,
            tracks,
            instrument,
        }
    };
    let mut used = vec![false; tracks.len()];
    let mut returns = Vec::new();
    for (i, instrument) in line.instruments.iter().enumerate() {
        let mut indices = instrument
            .tracks
            .iter()
            .filter_map(|name| tracks.iter().position(|t| &t.name == name))
            .collect::<Vec<_>>();
        // Only a two-track return is stereo. Extra outputs keep
        // their mixer rows instead of overwriting the next row.
        if indices.len() > 2 {
            indices.truncate(1);
        }
        for &j in &indices {
            used[j] = true;
        }
        returns.push(input(instrument.name.clone(), indices, Some(i)));
    }
    let mut channels = Vec::new();
    for (i, track) in tracks.iter().enumerate() {
        if used[i] {
            continue;
        }
        if let Some(base) = track.name.strip_suffix("-left")
            && let Some(next) = tracks.get(i + 1)
            && !used[i + 1]
            && next.name.strip_suffix("-right") == Some(base)
        {
            used[i + 1] = true;
            channels.push(input(base.to_owned(), vec![i, i + 1], None));
        } else {
            channels.push(input(track.name.clone(), vec![i], None));
        }
    }
    channels.extend(returns);
    channels
}

#[derive(Debug, Clone, PartialEq)]
pub struct Staff {
    pub channel: u8,
    pub range: f32,
    pub y: f32,
    pub height: f32,
    pub pedal: bool,
    pub wheel: bool,
    pub small: bool,
}

/// Where an input shows its pitch.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Place {
    /// A staff above the sound, with its top and its height.
    Above(f32, f32),
    /// Over the oldest sound of the row, because a staff has no room.
    Within,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Row {
    pub input: Input,
    pub top: f32,
    pub pitch: Option<Place>,
    pub staves: Vec<Staff>,
    pub played: usize,
    pub y: f32,
    pub height: f32,
    pub fault: bool,
}

#[derive(Default, Debug, Clone, PartialEq)]
pub struct Rows {
    pub list: Vec<Row>,
    pub silent: Vec<Input>,
    pub end: f32,
    pub axis: f32,
}

fn size(p: &Voice) -> Size {
    Size {
        range: p.range(),
        pedal: p.pedal,
        wheel: p.wheel,
        drums: p.drums,
    }
}

/// The pitch that a row shows. Both sides of a stereo pair hear the same
/// player, and the row stays with the side that was the first.
pub fn pitch<'a>(studio: &'a Studio, input: &Input) -> Option<&'a Pitch> {
    let first = |pitch: &&Pitch| pitch.since.unwrap_or(f64::INFINITY);
    let sounds = input.tracks.iter().filter_map(|&i| {
        let track = studio.line().tracks.get(i)?;
        studio.history.tracks.get(&track.name)
    });
    sounds
        .map(|sound| &sound.pitch)
        .filter(|pitch| pitch.since.is_some())
        .min_by(|a, b| first(a).total_cmp(&first(b)))
}

/// `control` looks for a pitch in no more inputs at once.
const PITCHES: usize = 3;

impl Rows {
    pub fn new(studio: &Studio, now: f64, lines: usize, previous: &Self) -> Self {
        let h = &studio.history;
        let line = studio.line();
        let parts = |input: &Input| {
            if input.instrument.is_some() {
                h.score.parts(&input.name)
            } else {
                &[]
            }
        };
        let (active, mut silent): (Vec<_>, Vec<_>) = mixer(line).into_iter().partition(|input| {
            !parts(input).is_empty()
                || input
                    .tracks
                    .iter()
                    .any(|&i| h.tracks.get(&line.tracks[i].name).is_some_and(|s| s.heard))
        });
        // Without live levels, nobody knows which of the others are silent.
        if line.state == State::Ready && !line.live {
            silent.clear();
        }
        let n = active.iter().take_while(|r| r.instrument.is_none()).count();
        let dimensions: Vec<Vec<_>> = active[n..]
            .iter()
            .map(|r| parts(r).iter().map(size).collect())
            .collect();
        let blocks: Vec<_> = dimensions.iter().map(Vec::as_slice).collect();
        let foot = (lines + usize::from(!silent.is_empty())) * 44;
        let singing: Vec<(usize, f64)> = active[..n]
            .iter()
            .enumerate()
            .filter_map(|(i, input)| Some((i, pitch(studio, input)?.last())))
            .collect();
        let plan = divide::divide(
            800usize.saturating_sub(foot),
            n,
            singing.len().min(PITCHES),
            &blocks,
        );
        let above = |row: &Row| matches!(row.pitch, Some(Place::Above(..)));
        let old: Vec<usize> = previous
            .list
            .iter()
            .filter(|row| above(row))
            .filter_map(|row| active.iter().position(|r| r.name == row.input.name))
            .collect();
        let raised = choose(&singing, plan.pitches, &old);
        let mut y = 190.;
        let mut list = Vec::new();
        for (i, input) in active.into_iter().enumerate() {
            let top = y;
            let mut place = None;
            if raised.contains(&i) {
                // Leave a gap to the rows above and below.
                place = Some(Place::Above(y + 6., plan.pitch - 10.));
                y += plan.pitch;
            } else if singing.iter().any(|(j, _)| *j == i) {
                place = Some(Place::Within);
            }
            let mut staves = Vec::new();
            let mut inset = 4f32.min(plan.row * 0.2);
            let mut height = plan.row;
            let voices = parts(&input);
            if input.instrument.is_some() {
                y += 40.;
                let previous = previous.list.iter().find(|r| r.input.name == input.name);
                let old: Vec<_> = previous
                    .into_iter()
                    .flat_map(|r| r.staves.iter().map(|s| s.channel))
                    .collect();
                let playing: Vec<_> = voices.iter().map(|v| (v.channel, v.last)).collect();
                let shown = choose(&playing, plan.limit, &old);
                for voice in voices.iter().filter(|v| shown.contains(&v.channel)) {
                    let height = plan.staff(&size(voice));
                    let pedal = plan.lanes > 0 && voice.pedal;
                    let wheel = plan.lanes > 1 && voice.wheel;
                    staves.push(Staff {
                        channel: voice.channel,
                        range: voice.range(),
                        y,
                        height,
                        pedal,
                        wheel,
                        small: voices.len() > 8 || height < 32.,
                    });
                    y += height + 5. + 24. * (u8::from(pedal) + u8::from(wheel)) as f32;
                }
                height = plan.sound;
                inset = 0.;
            }
            let fault = (input.instrument.is_some() && h.score.no_sound(&input.name, now))
                || (!input.tracks.is_empty()
                    && input.tracks.iter().all(|&i| {
                        h.tracks
                            .get(&line.tracks[i].name)
                            .and_then(|s| s.quiet_since)
                            .is_some_and(|t| now - t >= 10.)
                    }));
            let pad = if input.instrument.is_some() { 6. } else { 0. };
            list.push(Row {
                input,
                top,
                pitch: place,
                played: voices.len(),
                staves,
                y: y + inset,
                height: height - 2. * inset,
                fault,
            });
            y += height + pad;
        }
        Rows {
            list,
            silent,
            end: y,
            axis: 1026. - foot as f32,
        }
    }

    pub fn ease(&mut self, previous: &Self, f: f32) {
        let mix = |a: f32, b: f32| a + (b - a) * f;
        for row in &mut self.list {
            if let Some(old) = previous
                .list
                .iter()
                .find(|r| r.input.name == row.input.name)
            {
                row.top = mix(old.top, row.top);
                row.y = mix(old.y, row.y);
                row.height = mix(old.height, row.height);
                if let Some(Place::Above(y, height)) = &mut row.pitch {
                    // A new staff opens from the top of its row.
                    let before = match old.pitch {
                        Some(Place::Above(y, height)) => (y, height),
                        _ => (old.top, 0.),
                    };
                    (*y, *height) = (mix(before.0, *y), mix(before.1, *height));
                }
                for p in &mut row.staves {
                    if let Some(before) = old.staves.iter().find(|q| q.channel == p.channel) {
                        p.y = mix(before.y, p.y);
                        p.height = mix(before.height, p.height);
                    }
                }
            }
        }
        self.end = mix(previous.end, self.end);
        // Make room for a new message immediately. Ease back down
        // with the rows once the message clears.
        self.axis = self.axis.min(mix(previous.axis, self.axis));
    }
}

// A newly played part can displace a staff only after 30 seconds of rest.
fn choose<T: Copy + Ord>(playing: &[(T, f64)], limit: usize, old: &[T]) -> Vec<T> {
    let mut recent = playing.to_vec();
    // Compare playing times, not the wall clock. A timeout by itself
    // must never move a part into view.
    let priority = |c: &T, t: f64| {
        if old.len() == limit && old.contains(c) {
            t + 30.
        } else {
            t
        }
    };
    recent.sort_by(|(a, x), (b, y)| {
        priority(b, *y)
            .total_cmp(&priority(a, *x))
            .then_with(|| y.total_cmp(x))
    });
    recent.truncate(limit);
    recent.sort_by_key(|p| p.0);
    recent.into_iter().map(|p| p.0).collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{contract, stream::Heard};

    /// The rows after a second of these tracks, on a page with this room.
    fn rows(state: &str, tracks: &str) -> Rows {
        let mut studio = Studio::default();
        for now in (0..=1000).step_by(50) {
            let line = format!(r#"{{"state":"{state}","now":{now},"tracks":[{tracks}]}}"#);
            studio.hear(&Heard::Line(line), f64::from(now) / 1000.);
        }
        Rows::new(&studio, 1., 0, &Rows::default())
    }

    #[test]
    fn a_pitch_alone_brings_a_row_without_calling_the_others_silent() {
        let rows = rows(
            "ready",
            r#"{"name":"kick"},{"name":"horn","pitch":{"note":70,"cents":3}}"#,
        );
        assert_eq!((rows.list.len(), rows.silent.len()), (1, 0));
        assert_eq!(rows.list[0].pitch, Some(Place::Above(196., 550.)));
        assert_eq!(rows.list[0].y, 754.);
    }

    #[test]
    fn a_stereo_pair_has_one_pitch() {
        let rows = rows(
            "ready",
            r#"{"name":"sax-left","pitch":{"note":70,"cents":3}},
               {"name":"sax-right","pitch":{"note":70,"cents":4}}"#,
        );
        assert_eq!(rows.list.len(), 1);
        assert!(matches!(rows.list[0].pitch, Some(Place::Above(..))));
    }

    #[test]
    fn a_staff_opens_from_the_top_of_its_row() {
        let sound = r#"{"name":"horn","peak":-10}"#;
        let mut opened = rows(
            "ready",
            &sound.replace("-10", r#"-10,"pitch":{"note":70,"cents":3}"#),
        );
        let before = rows("ready", sound);
        assert_eq!(before.list[0].pitch, None);
        let end = opened.list[0].pitch;
        opened.ease(&before, 0.);
        assert_eq!(opened.list[0].pitch, Some(Place::Above(190., 0.)));
        opened = rows(
            "ready",
            &sound.replace("-10", r#"-10,"pitch":{"note":70,"cents":3}"#),
        );
        opened.ease(&before, 1.);
        assert_eq!(opened.list[0].pitch, end);
    }

    #[test]
    fn only_neighbors_and_instrument_returns_are_paired() {
        let line = contract::read(
            r#"{"state":"ready","tracks":[
        {"name":"a-left","number":1},{"name":"a-right","number":2},
        {"name":"b-left"},{"name":"l"},{"name":"b-right"},{"name":"r"}],
        "instruments":[{"name":"organ","tracks":["l","r"]}]}"#,
        )
        .unwrap();
        let mixer = mixer(&line);
        let names: Vec<_> = mixer.iter().map(|r| r.name.as_str()).collect();
        assert_eq!(names, ["a", "b-left", "b-right", "organ"]);
        assert_eq!(mixer[0].numbers, "1·2");
        assert_eq!(mixer[3].tracks, [3, 5]);
    }

    #[test]
    fn a_third_return_keeps_its_own_row() {
        let line = contract::read(
            r#"{"tracks":[{"name":"one"},{"name":"two"},{"name":"three"}],
          "instruments":[{"name":"keys","tracks":["one","two","three"]}]}"#,
        )
        .unwrap();
        let rows = mixer(&line);
        assert_eq!(rows.len(), 3);
        assert!(rows.iter().all(|r| r.tracks.len() == 1));
    }

    #[test]
    fn a_new_part_waits_for_a_quiet_staff() {
        let playing = [(1, 90.), (2, 95.), (3, 100.)];
        assert_eq!(choose(&playing, 2, &[]), [2, 3]);
        assert_eq!(choose(&playing, 2, &[1, 2]), [1, 2]);
        assert_eq!(choose(&[(1, 70.), (2, 95.), (3, 99.)], 2, &[1, 2]), [1, 2]);
        assert_eq!(choose(&[(1, 70.), (2, 95.), (3, 100.)], 2, &[1, 2]), [2, 3]);
    }
}
