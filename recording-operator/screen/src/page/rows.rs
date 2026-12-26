//! Mixer inputs, instrument returns and the staves that belong to them.
use super::divide::{self, Size};
use crate::{contract::Line, score::Voice, studio::Studio};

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

#[derive(Debug, Clone, PartialEq)]
pub struct Row {
    pub input: Input,
    pub top: f32,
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
        let (active, silent): (Vec<_>, Vec<_>) = mixer(line).into_iter().partition(|input| {
            !parts(input).is_empty()
                || input
                    .tracks
                    .iter()
                    .any(|&i| h.tracks.get(&line.tracks[i].name).is_some_and(|s| s.heard))
        });
        let n = active.iter().take_while(|r| r.instrument.is_none()).count();
        let dimensions: Vec<Vec<_>> = active[n..]
            .iter()
            .map(|r| parts(r).iter().map(size).collect())
            .collect();
        let blocks: Vec<_> = dimensions.iter().map(Vec::as_slice).collect();
        let foot = (lines + usize::from(!silent.is_empty())) * 44;
        let plan = divide::divide(800usize.saturating_sub(foot), n, &blocks);
        let mut y = 190.;
        let mut list = Vec::new();
        for input in active {
            let top = y;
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
fn choose(playing: &[(u8, f64)], limit: usize, old: &[u8]) -> Vec<u8> {
    let mut recent = playing.to_vec();
    // Compare playing times, not the wall clock. A timeout by itself
    // must never move a part into view.
    let priority = |c: &u8, t: f64| {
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
    use crate::contract;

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
