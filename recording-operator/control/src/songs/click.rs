//! The keys of the click: its tempo, its beats, and the count-in.

use super::opened::usual_click;
use super::{LIT_CLICK, OpenedSong, SongEdit};
use crate::clock::{TAPS_APART, TAPS_COUNT, next_meter, tempo_of_keys};
use crate::facts::Facts;
use crate::keys::KeyPress;
use crate::numbers::real;
use crate::pages::{Actions, Pages, action};
use crate::song::played_to;
use crate::time::Time;

pub(super) fn bars_words(bars: i64) -> &'static str {
    match bars {
        ..=0 => "off",
        1 => "1 bar",
        2.. => "2 bars",
    }
}

impl Pages {
    pub(super) fn press_click(&mut self, f: &Facts, _: &KeyPress) {
        let song = self.opened_mut();
        if let Some(click) = &song.view().spec.click {
            song.edit(f, SongEdit::MuteClick(!click.muted));
            return;
        }
        LIT_CLICK.clone_into(&mut song.lit);
        self.note = "no tempo yet: tap B".into();
    }

    pub(super) fn tempo_actions(&self, actions: &mut Actions) {
        let song = self.opened().view();
        let click = song.spec.click.as_ref();
        let now = click.map(|click| click.beats_per_minute);
        let step = |by: f64| {
            action(move |p: &mut Self, f, k| {
                let by = if k.shift { 10.0 * by } else { by };
                p.set_tempo(f, now.map(|now| now + by));
            })
        };
        actions.insert("-", step(-1.0));
        actions.insert("=", step(1.0));
        actions.insert("b", action(Self::tap));
        let Some(click) = click else {
            return;
        };
        let (beats, unit) = next_meter(click.beats);
        actions.insert(
            "r",
            action(move |p: &mut Self, f, _| {
                p.opened_mut().edit(f, SongEdit::Meter { beats, unit })
            }),
        );
        let bars = (click.count_in_bars + 1) % 3;
        let count_in = action(move |p: &mut Self, f, _| {
            let song = p.opened_mut();
            song.edit(f, SongEdit::CountIn(bars));
            if song.lit != LIT_CLICK {
                p.note = format!("count-in: {}", bars_words(bars));
            }
        });
        actions.insert("k", count_in);
        #[expect(clippy::float_cmp, reason = "both come from the same object")]
        if let Some(grid) =
            played_to(&song.spec).filter(|grid| grid.beats_per_minute != click.beats_per_minute)
        {
            let back = SongEdit::Tempo(grid.beats_per_minute);
            actions.insert(
                "g",
                action(move |p: &mut Self, f, _| p.opened_mut().edit(f, back)),
            );
        }
    }

    /// Sets the tempo, or without one the tempo of the last song. The first click of a song is
    /// heard, because somebody who sets a tempo wants to hear it.
    fn set_tempo(&mut self, f: &Facts, asked: Option<f64>) {
        let mut click = usual_click(f);
        let song = self.opened_mut();
        let beats_per_minute = asked.filter(|asked| *asked > 0.0).map(|asked| {
            let held = song.view();
            let now = held.spec.click.as_ref().unwrap_or(&click);
            tempo_of_keys(asked, now.beats_per_minute, now.unit)
        });
        if let Some(beats_per_minute) = beats_per_minute {
            click.beats_per_minute = beats_per_minute;
        }
        song.edit(
            f,
            SongEdit::FirstTempo {
                click,
                beats_per_minute,
            },
        );
    }

    /// Sets the tempo from the time between the taps.
    fn tap(&mut self, f: &Facts, k: &KeyPress) {
        let song = self.opened_mut();
        if !k.pad {
            // No pad moves to another row, and the one for a new take needs a layer.
            LIT_CLICK.clone_into(&mut song.lit);
        }
        let at = k.when(f.now);
        if song.taps.last().is_some_and(|last| at < *last) {
            // Somebody else tapped on the keyboard since the hit.
            return;
        }
        if !song.is_tapping(at) {
            song.taps.clear();
        }
        song.taps.push(at);
        let old = song.taps.len().saturating_sub(TAPS_COUNT);
        song.taps.drain(..old);
        let beats = i64::try_from(song.taps.len()).unwrap_or(1) - 1;
        if beats > 0 {
            let lasted = (at - song.taps[0]).as_seconds();
            self.set_tempo(f, Some(real(beats) * 60.0 / lasted));
        }
    }
}

impl OpenedSong {
    /// Whether another tap would count.
    pub(super) fn is_tapping(&self, now: Time) -> bool {
        self.taps
            .last()
            .is_some_and(|last| now - *last <= TAPS_APART)
    }
}

#[cfg(test)]
mod tests {
    use recording::{Click, Layer, Song, Take};

    use super::*;
    use crate::keys::BACKSPACE;
    use crate::time::Span;

    const B: u16 = 48;

    /// Opens a song whose guitar is selected.
    fn opened(f: &Facts) -> Pages {
        let mut song = Song::default();
        song.spec.sample_rate = 48000;
        song.spec.click = Some(Click {
            beats_per_minute: 96.0,
            beats: 4,
            unit: 4,
            ..Click::default()
        });
        song.spec.layers = vec![Layer {
            id: "l1".into(),
            name: "guitar".into(),
            take: "t1".into(),
            ..Layer::default()
        }];
        song.spec.takes = vec![Take {
            id: "t1".into(),
            number: 1,
            layer: "l1".into(),
            inputs: vec!["guitar".into()],
            frames: Some(480_000),
            ..Take::default()
        }];
        let mut pages = Pages::default();
        pages.open_song(f, std::sync::Arc::new(song));
        pages
    }

    /// The hits come late, each one by another time, because they go through the network.
    #[test]
    fn a_tap_on_a_pad_counts_at_the_time_of_the_hit() {
        let mut f = Facts {
            now: Time::from_nanoseconds(1_797_898_502_000_000_000),
            ..Facts::default()
        };
        let mut pages = opened(&f);
        let begin = f.now;
        for (hit, late) in [(0, 20), (500, 180), (1000, 60), (1500, 240)] {
            let at = begin + Span::millis(hit);
            f.now = at + Span::millis(late);
            let tap = KeyPress {
                code: B,
                pad: true,
                at,
                page: pages.id(),
                ..KeyPress::default()
            };
            pages.press(&f, &tap);
        }
        let click = pages.opened().view().spec.click.clone().unwrap();
        assert!((click.beats_per_minute - 120.0).abs() < 1e-9, "{click:?}");
    }

    /// With pads alone, nobody could select the layer again, and the pad for a new take of it
    /// did nothing from then on.
    #[test]
    fn a_tap_on_a_pad_leaves_the_selected_layer() {
        let mut f = Facts {
            now: crate::time::Time::from_nanoseconds(1_797_898_502_000_000_000),
            ..Facts::default()
        };
        for (pad, lit, new_take) in [(true, "l1", true), (false, LIT_CLICK, false)] {
            let mut pages = opened(&f);
            for _ in 0..4 {
                let tap = KeyPress {
                    code: B,
                    pad,
                    at: f.now,
                    page: pages.id(),
                    ..KeyPress::default()
                };
                pages.press(&f, &tap);
                f.now = f.now + Span::millis(500);
            }
            assert_eq!(pages.opened().lit, lit, "pad: {pad}");
            let click = pages.opened().view().spec.click.clone().unwrap();
            assert!((click.beats_per_minute - 120.0).abs() < 1e-9, "{click:?}");
            let works = pages.keys(&f).contains(&BACKSPACE);
            assert_eq!(works, new_take, "pad: {pad}");
        }
    }
}
