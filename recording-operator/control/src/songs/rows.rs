//! The rows of a song: the click, the layers, and the layer that somebody would record next.

use recording::{Click, Layer, Song};
use screen_contract::{Row, RowKind};

use super::places::playing_time;
use super::{LIT_CLICK, LIT_NEW, OpenedSong, last_number, takes_of};
use crate::facts::Facts;
use crate::live_view::digit_cap;
use crate::numbers::written;
use crate::pages::{Actions, Pages};
use crate::song::{layer_in, played_to, seconds, sounds, take_in};
use crate::take::Run;

pub(super) fn take_words(number: i64) -> String {
    format!("take {number}")
}

pub(super) fn meter_words(click: &Click) -> String {
    format!("{}/{}", click.beats, click.unit)
}

/// Whether the mixer mutes all of some inputs.
fn are_muted(f: &Facts, names: &[String]) -> bool {
    !names.is_empty()
        && names
            .iter()
            .all(|name| f.row(name).is_some_and(|row| row.is_muted()))
}

impl Pages {
    /// The row is lit only when the keys can do something with it, as every row. It never says
    /// muted during a count-in, because people hear those clicks.
    pub(super) fn click_row(&self, f: &Facts, song: &Song, actions: &Actions) -> Row {
        let opened = self.opened();
        let mut row = Row {
            kind: RowKind::Click,
            name: "click".into(),
            lit: opened.lit == LIT_CLICK && !self.is_deaf(f),
            ..Row::default()
        };
        row.cap = actions.contains_key("c").then(|| "C".into());
        let taps_once = opened.taps.len() == 1 && opened.is_tapping(f.now) && !opened.is_taking();
        let Some(click) = &song.spec.click else {
            (row.print, row.dim) = if taps_once {
                (vec!["tap again".into()], false)
            } else {
                (vec!["no tempo".into()], true)
            };
            return row;
        };
        let tempo = format!("{} bpm", written(click.beats_per_minute));
        #[expect(clippy::float_cmp, reason = "both come from the same object")]
        let other =
            played_to(&song.spec).filter(|grid| grid.beats_per_minute != click.beats_per_minute);
        row.print = if taps_once {
            vec!["tap again".into()]
        } else if let Some(grid) = other {
            vec![
                tempo,
                format!("recorded at {}", written(grid.beats_per_minute)),
            ]
        } else {
            vec![tempo, meter_words(click)]
        };
        row.muted = click.muted
            && !opened
                .take_now()
                .is_some_and(|run| run.counted && !run.inside);
        row
    }

    pub(super) fn layer_row(
        &self,
        f: &Facts,
        song: &Song,
        layer: &Layer,
        index: usize,
        wave: String,
        actions: &Actions,
    ) -> Row {
        let opened = self.opened();
        let mut row = Row {
            kind: RowKind::Layer,
            name: layer.name.clone(),
            wave: Some(wave),
            ..Row::default()
        };
        row.lit = opened.lit == layer.id && !self.is_deaf(f);
        if self.digits(f).contains(&index) {
            row.cap = digit_cap(index);
        }
        if let Some(run) = opened.take_now().filter(|run| run.layer == layer.id) {
            // Somebody plays its next take.
            self.draw_live(f, song, &mut row, run);
            return row;
        }
        let audible = sounds(song, layer) && !layer.deleted;
        row.deleted = layer.deleted;
        row.dim = !audible || !opened.hears(song, layer) || self.is_deaf(f);
        let Some(take) = take_in(song, &layer.take) else {
            return row;
        };
        row.thrown_away = take.thrown_away;
        if audible {
            row.muted = layer.muted;
            row.soloed = layer.soloed || opened.joined.contains(&layer.id) && opened.has_solo(song);
        }
        row.print
            .extend(Some(f.print_of(&take.inputs)).filter(|print| !print.is_empty()));
        let settled = row.lit && opened.playing().is_none();
        if row.lit {
            let is_other = |name: &&String| {
                f.row(name)
                    .is_some_and(|row| !take.inputs.iter().any(|input| row.has(input)))
            };
            let heard = opened
                .played
                .get(&take.id)
                .map(crate::take::HeardRows::all)
                .unwrap_or_default();
            row.print.extend(
                heard
                    .iter()
                    .filter(is_other)
                    .map(|name| format!("also {name}")),
            );
        }
        if opened.misses(f, &layer.id) {
            row.print.push("files missing".into());
        }
        let begins = seconds(take.at, song);
        if begins < -0.25 {
            row.print
                .push(format!("from −{}", playing_time((-begins).ceil())));
        }
        if takes_of(song, &layer.id).len() > 1 {
            let mut words = take_words(take.number);
            if settled {
                words += &format!(" of {}", last_number(song, &layer.id));
            }
            row.print.push(words);
        }
        if settled {
            let caps = [("i", "I"), ("t", "T")];
            row.caps = caps
                .iter()
                .filter(|(key, _)| actions.contains_key(key))
                .map(|(_, cap)| (*cap).to_owned())
                .collect();
        }
        row
    }

    /// Fills in what somebody plays now.
    fn draw_live(&self, f: &Facts, song: &Song, row: &mut Row, job: &Run) {
        let opened = self.opened();
        let (names, also) = job.played(f, job.inside);
        let nobody = names.is_empty() && job.inputs.is_empty();
        let tracks = if nobody {
            Vec::new()
        } else {
            job.tracks(f, &names)
        };
        row.print
            .extend(Some(f.print_of(&tracks)).filter(|print| !print.is_empty()));
        if job.inside {
            row.print
                .extend(also.iter().map(|name| format!("also {name}")));
        }
        if job.number > 1 {
            row.print.push(take_words(job.number));
        }
        row.tracks = tracks;
        row.tracks
            .retain(|name| f.inputs.iter().any(|row| row.has(name)));
        row.muted = are_muted(f, &names);
        row.soloed = job.soloed
            || opened.joined.contains(&job.layer) && opened.has_solo(song)
            || layer_in(song, &job.layer).is_some_and(|held| held.soloed);
        if job.inside {
            row.take_from = Some(seconds(job.at, song));
        }
    }

    /// The layer that somebody would record next. There is no `job` between the takes.
    pub(super) fn fresh_row(&self, f: &Facts, song: &Song, job: Option<&Run>) -> Row {
        let mut row = Row {
            kind: RowKind::New,
            name: self.fresh_name(f, song),
            lit: self.opened().lit == LIT_NEW,
            ..Row::default()
        };
        if let Some(job) = job {
            self.draw_live(f, song, &mut row, job);
        } else if let Some(heard) = f.row(&self.heard) {
            (row.print, row.tracks, row.muted) =
                (vec![heard.print()], heard.names(), heard.is_muted());
        }
        row
    }
}

impl OpenedSong {
    /// Whether the player can't find all files of a layer.
    fn misses(&self, f: &Facts, layer: &str) -> bool {
        let player = f.player.as_ref().filter(|player| player.song == self.key);
        player.is_some_and(|player| player.missing.iter().any(|missing| missing.layer == layer))
    }
}
