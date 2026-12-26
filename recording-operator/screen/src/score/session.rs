//! How long each key was down in each four-pixel cell of the session.
//! The first five minutes can have several cells a second. After that,
//! retain the same sparse seconds the recorder serves on reconnect.
use super::{Staff, View, Voice};
use iced_wgpu::Renderer;
use iced_widget::canvas::Frame;
use std::collections::BTreeMap;

// At three keys a second across sixteen parts, twelve hours means
// two million entries. Four bytes each, with one allocation per minute.
#[derive(Debug, Clone, PartialEq)]
struct Down {
    second: u8,
    key: u8,
    ms: u16,
}

#[derive(Debug, Clone, Default, PartialEq)]
pub(super) struct Saved {
    minutes: BTreeMap<u64, Vec<Down>>,
    fine: BTreeMap<(u64, u8), Vec<(u16, u16)>>,
}

impl Saved {
    pub fn trim(&mut self, oldest: u64) {
        while self
            .minutes
            .first_key_value()
            .is_some_and(|(&minute, _)| minute < oldest / 60)
        {
            self.minutes.pop_first();
        }
        if let Some(partial) = self.minutes.get_mut(&(oldest / 60)) {
            let expired = partial.partition_point(|d| d.second < (oldest % 60) as u8);
            partial.drain(..expired);
        }
        while self
            .fine
            .first_key_value()
            .is_some_and(|(&(t, _), _)| t < oldest)
        {
            self.fine.pop_first();
        }
    }

    fn duration(&mut self, t: u64, key: u8) -> &mut u16 {
        let minute = self.minutes.entry(t / 60).or_default();
        let second = (t % 60) as u8;
        let index = match minute.binary_search_by_key(&(second, key), |d| (d.second, d.key)) {
            Ok(i) => i,
            Err(i) => {
                minute.insert(i, Down { second, key, ms: 0 });
                i
            }
        };
        &mut minute[index].ms
    }

    pub fn merge(&mut self, second: u64, key: u8, ms: f64) {
        let ms = ms.round().clamp(1., 1000.) as u16;
        let known = self.duration(second, key);
        // Keep local presses unless the recorder saw more than the
        // stream did. Allow a millisecond of rounding either way.
        if ms > *known + 1 || *known == 0 {
            *known = ms;
            self.fine.remove(&(second, key));
        }
    }

    pub fn add(&mut self, key: u8, on: f64, off: f64) {
        let first = on.max(off - crate::history::HOURS as f64) as u64;
        for second in first..off.ceil() as u64 {
            let ms = |t: f64| ((t - second as f64) * 1000.).round().clamp(0., 1000.) as u16;
            let (from, to) = (ms(on), ms(off));
            if from >= to {
                continue;
            }
            let known = self.duration(second, key);
            let new = *known == 0;
            *known = (*known + to - from).min(1000);
            if second < 300 && (new || self.fine.contains_key(&(second, key))) {
                let spans = self.fine.entry((second, key)).or_default();
                if let Some((_, end)) = spans.last_mut()
                    && *end == from
                {
                    *end = to;
                } else {
                    spans.push((from, to));
                }
            }
        }
    }
}

const CELLS: usize = 110;

impl Voice {
    pub(super) fn cells(&self, span: f64) -> Vec<[f32; 128]> {
        let per = span / CELLS as f64;
        let mut cells = vec![[0.; 128]; CELLS];
        for (&minute, entries) in &self.saved.minutes {
            // A long session fits several whole minutes in one cell.
            // Only the minutes across a boundary need to be split.
            let t = (minute * 60) as f64;
            let i = (t / per) as usize;
            if minute >= 5 && i < CELLS && t + 60. <= (i + 1) as f64 * per {
                let weight = (0.001 / per) as f32;
                for d in entries {
                    cells[i][d.key as usize] += f32::from(d.ms) * weight;
                }
                continue;
            }
            for &Down { second, key, ms } in entries {
                let second = minute * 60 + u64::from(second);
                let t = second as f64;
                let mut mark = |a: f64, b: f64, weight: f32| {
                    let mut i = (a / per) as usize;
                    while i < CELLS && (i as f64) * per < b {
                        let begin = i as f64 * per;
                        let overlap = b.min(begin + per) - a.max(begin);
                        cells[i][key as usize] += (overlap / per) as f32 * weight;
                        i += 1;
                    }
                };
                if second < 300
                    && let Some(spans) = self.saved.fine.get(&(second, key))
                {
                    for &(a, b) in spans {
                        mark(t + f64::from(a) / 1000., t + f64::from(b) / 1000., 1.)
                    }
                } else {
                    mark(t, t + 1., f32::from(ms) / 1000.);
                }
            }
        }
        cells
    }

    pub fn session(&self, frame: &mut Frame<Renderer>, view: View, staff: Staff) {
        let Some(start) = view.start else { return };
        let step = staff.height / self.range();
        let tall = step.round().max(3.);
        let x = |t: f64| 352. + (440. * (t - start) / view.span) as f32;
        let mut marks = Vec::new();
        for (i, cell) in self.cells(view.span).iter().enumerate() {
            let left = 352. + 4. * i as f32;
            let width = (x(view.now) - left).min(4.);
            if width <= 0. {
                break;
            }
            marks.clear();
            for (key, &on) in cell.iter().enumerate() {
                if on > 0. {
                    marks.push((key, on));
                }
            }
            if self.drums && !marks.is_empty() {
                view.rect(
                    frame,
                    left,
                    staff.y + staff.height * 0.35,
                    width,
                    staff.height * 0.3,
                    view.ink(0.55),
                );
                continue;
            }
            // When nearby semitones overlap, the brighter mark wins.
            marks.sort_unstable_by(|a, b| a.1.total_cmp(&b.1));
            for &(key, on) in &marks {
                let y = staff.y + staff.height - (key as f32 - self.low()) * step;
                view.rect(
                    frame,
                    left,
                    (y - tall / 2.).round(),
                    width,
                    tall,
                    view.ink(0.18 + 0.57 * on.min(1.).sqrt()),
                );
            }
        }
        for &(t, _, saved) in &self.changes {
            if saved && t > start && t <= view.now {
                view.rect(
                    frame,
                    x(t).round(),
                    staff.y,
                    2.,
                    staff.height,
                    view.ink(0.7),
                );
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn a_long_note_crosses_the_change_in_resolution() {
        let mut voice = Voice::default();
        voice.saved.add(64, 299.5, 300.5);
        voice.saved.add(64, 300.75, 301.);
        let cells = voice.cells(330.);
        assert_eq!(cells[99][64], 0.5 / 3.);
        assert_eq!(cells[100][64], 0.75 / 3.);
    }
}
