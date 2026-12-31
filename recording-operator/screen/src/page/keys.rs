//! The notes of a keyboard or of a `Sequencer`. The height is the key, the thickness is how hard
//! it was struck, and a thin tail is what the pedal holds.
use iced_widget::canvas::{Path, Stroke};

use super::{Canvas, Sheet, rows::Row};
use crate::{
    look::{mix, text},
    score::{Note, Voice},
};

/// The width of a note that is over at once. It is as wide as the line is thick.
const SHORTEST: f32 = 3.;

/// The keys that a row shows: the ones that were played, to the next half
/// octave.
#[derive(Debug, Clone, Copy, PartialEq)]
struct Range {
    low: f32,
    keys: f32,
}

impl Range {
    fn of(keys: u128) -> Self {
        let low = ((keys.trailing_zeros() as f32 - 1.) / 6.).floor() * 6.;
        let high = ((128. - keys.leading_zeros() as f32) / 6.).ceil() * 6.;
        Self {
            low,
            keys: high - low,
        }
    }
}

impl Sheet<'_> {
    pub fn keys(&self, f: &mut Canvas, row: &Row) {
        // The words of a fault have the whole row.
        if row.plays.as_ref().is_some_and(|plays| plays.why.is_some()) {
            return;
        }
        let from = self.notes_from(row, &self.lane(row));
        let score = &self.studio.history.score;
        let person = row.notes.iter().flat_map(|(instrument, channels)| {
            let voices = score.voices(instrument);
            voices.filter(|voice| channels.contains(voice.channel))
        });
        let own = row
            .sequencer
            .iter()
            .filter_map(|name| score.sequencer(name));
        let (drums, voices): (Vec<_>, Vec<_>) = person
            .chain(own)
            .filter(|voice| voice.keys != 0)
            .partition(|voice| voice.drums);
        let keys = |voices: &[&Voice]| voices.iter().fold(0, |keys, voice| keys | voice.keys);
        for voice in &drums {
            self.hits(f, (row, from), voice, keys(&drums));
        }
        if voices.is_empty() {
            return;
        }
        let range = Range::of(keys(&voices));
        for voice in voices {
            for note in &voice.notes {
                self.held_note(f, (row, from), voice, note, range);
            }
        }
    }

    fn held_note(
        &self,
        f: &mut Canvas,
        (row, from): (&Row, f32),
        voice: &Voice,
        note: &Note,
        range: Range,
    ) {
        let lane = self.lane(row);
        let (first, now) = (lane.time(from), self.p.now);
        let (top, height) = (row.place.top + 3., row.place.height - 6.);
        let step = height / range.keys;
        let y = |key: f32| top + height - (key - range.low) * step;
        let key = f32::from(note.key);
        if let Some(off) = note.end
            && let Some(up) = voice.tail(note, now)
            && up > first
        {
            let left = lane.within(off).max(from);
            let width = lane.within(up) - 3. - left;
            self.rect(
                f,
                left,
                y(key) - 1.,
                width,
                2.,
                mix(text(), self.ground, 0.4),
            );
        }
        // The gap before the next note would leave nothing of a very short one.
        let shortest = lane.time(lane.from + SHORTEST) - lane.first();
        let ended = |t: f64| (t - 0.02).max(note.start + shortest).min(now);
        let end = note.end.map_or(now, ended);
        let start = note.start.max(first);
        if start >= end {
            return;
        }
        let velocity = f32::from(note.velocity) / 127.;
        // Two notes a third apart stay two lines, also in a low row.
        let least = (3. * step - 1.).clamp(2., 3.);
        let thick = (0.95 * step).clamp(3., 9.) * (0.65 + 0.35 * velocity);
        let thick = if least < 3. { least } else { thick.max(3.) };
        let held = if note.end.is_some() { 0.66 } else { 1. };
        let color = mix(text(), self.ground, held);
        if voice.bends.is_empty() {
            let left = lane.x(start);
            let width = lane.x(end) - left;
            self.rect(f, left, y(key) - thick / 2., width, thick, color);
            return;
        }
        let path = Path::new(|path| {
            let mut begun = false;
            curve(&voice.bends, start, end, 0.1, |t, bend| {
                let point = lane.point(lane.x(t), y(key + bend));
                if begun {
                    path.line_to(point);
                } else {
                    path.move_to(point);
                    begun = true;
                }
            });
        });
        let stroke = Stroke::default().with_color(color);
        f.stroke(&path, stroke.with_width(thick * self.layout.unit));
    }

    /// A drum has no length, so each hit is a short mark.
    fn hits(&self, f: &mut Canvas, (row, from): (&Row, f32), voice: &Voice, keys: u128) {
        let lane = self.lane(row);
        let step = (row.place.height - 6.) / keys.count_ones() as f32;
        for note in &voice.notes {
            let x = lane.x(note.start);
            let left = x.max(from);
            let width = (x + 7.).min(lane.to) - left;
            if width <= 0. {
                continue;
            }
            let index = (keys & ((1u128 << note.key) - 1)).count_ones();
            let y = row.place.top + row.place.height - 3. - step * (index as f32 + 0.5);
            let hard = 4. + 7. * f32::from(note.velocity) / 127.;
            let height = (step - 1.).max(1.).min(hard);
            let now = self.p.now - note.start < 0.15;
            let color = mix(text(), self.ground, if now { 1. } else { 0.66 });
            self.rect(f, left, y - height / 2., width, height, color);
        }
    }
}

// Draw only control changes, plus the endpoints of the visible interval.
// A long pause holds the last value up to the instant of the next event.
fn curve(events: &[(f64, f32)], a: f64, b: f64, limit: f64, mut emit: impl FnMut(f64, f32)) {
    let mut i = events.partition_point(|&(t, _)| t <= a);
    let value = |t: f64, i: usize| {
        let Some(prev) = i.checked_sub(1) else {
            return 0.;
        };
        let (at, v) = events[prev];
        if let Some(&(next, w)) = events.get(i)
            && next - at < limit
            && next > at
        {
            v + (w - v) * ((t - at) / (next - at)) as f32
        } else {
            v
        }
    };
    emit(a, value(a, i));
    while let Some(&(t, v)) = events.get(i)
        && t <= b
    {
        if i == 0 || t - events[i - 1].0 >= limit {
            emit(t, value(t, i));
        }
        emit(t, v);
        i += 1;
    }
    emit(b, value(b, i));
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn bend_interpolates_across_a_note_boundary_but_not_a_long_pause() {
        let events = [(0., 0.), (0.05, 2.), (1., 0.)];
        let mut trace = Vec::new();
        curve(&events, 0.025, 1.5, 0.1, |t, v| trace.push((t, v)));
        assert_eq!(
            trace,
            [(0.025, 1.), (0.05, 2.), (1., 2.), (1., 0.), (1.5, 0.)]
        );
    }

    #[test]
    fn a_row_has_room_for_the_keys_that_were_played() {
        let range = |keys: &[u8]| Range::of(keys.iter().fold(0, |all, key| all | 1 << key));
        assert_eq!(
            range(&[60]),
            Range {
                low: 54.,
                keys: 12.
            }
        );
        assert_eq!(
            range(&[48, 60]),
            Range {
                low: 42.,
                keys: 24.
            }
        );
    }
}
