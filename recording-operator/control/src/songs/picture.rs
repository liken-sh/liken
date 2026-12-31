//! The page of an open song.

use recording::Song;
use screen_contract::{
    Bars as DrawnBars, Chart, Count, Header, Page, PageName, Place, SongChord as DrawnChord,
};

use super::list::name_of;
use super::places::{is_near, playing_time, stops_of};
use super::rows::take_words;
use super::{OpenedSong, layer_name};
use crate::facts::{Facts, RoomState};
use crate::numbers::{nearest, real, whole};
use crate::pages::{Actions, Pages, empty_page, explain, text};
use crate::song::{bars, chords, date, layer_in, length, seconds};
use crate::take::{EARLY_BEAT, Run};

/// How much of a song the chart shows at least, in seconds.
const SHORTEST_CHART: f64 = 60.0;

/// The section at a place, or its bar, or its time.
fn place_words(song: &Song, place: i64) -> String {
    if let Some(stop) = stops_of(song)
        .into_iter()
        .find(|stop| is_near(stop.at, place, song.spec.sample_rate / 10))
    {
        return stop.label;
    }
    match bars(song).map(|bars| bars.nearest(place)) {
        Some((number, true)) => format!("bar {}", number + 1),
        _ => playing_time(seconds(place, song)),
    }
}

/// The name and the date of a song, or its date alone.
fn title_of(f: &Facts, song: &Song) -> String {
    let at = Some(date(song))
        .filter(|at| !at.is_never())
        .unwrap_or(f.now);
    match name_of(f, song) {
        "" => f.date(at),
        name => format!("{name}, {}", f.date(at)),
    }
}

/// A number that is never less than 0.
fn unsigned(number: i64) -> u32 {
    u32::try_from(number).unwrap_or_default()
}

impl Pages {
    pub(crate) fn draw_song(&mut self, f: &Facts) -> Page {
        let opened = self.opened_mut();
        let song = opened.heard_song();
        let shown = opened.shown_layers();
        // A layer with another sound gets a new number for its wave.
        let waves: Vec<_> = shown
            .iter()
            .map(|layer| opened.wave_of(&song, layer))
            .collect();

        let opened = self.opened();
        let actions = self.song_actions(f, self.help);
        let mut page = empty_page(PageName::Song);
        page.taking = opened.take_now().is_some_and(|run| run.inside);
        let found = chords(
            &song,
            |tracks| f.has_chord_track(tracks),
            |take| f.hearing.contains(&take.id),
        );
        page.rows.push(self.click_row(f, &song, &actions));
        for ((index, layer), wave) in shown.iter().enumerate().zip(waves) {
            let mut row = self.layer_row(f, &song, layer, index, wave, &actions);
            if found.as_ref().is_some_and(|(from, _)| from.id == layer.id) {
                row.print.insert(0, "chords".into());
            }
            self.draw_typing(&mut row, &layer.id);
            page.rows.push(row);
        }
        let job = opened.playing();
        if job.is_none_or(|job| job.fresh) {
            page.rows.push(self.fresh_row(f, &song, job));
        }
        let mut chart = opened.chart(f, &song);
        let draw = |chord: &crate::song::SongChord| DrawnChord {
            at: seconds(chord.at, &song),
            to: seconds(chord.end, &song),
            name: chord.name.clone(),
        };
        chart.chords = found
            .iter()
            .flat_map(|(_, chords)| chords)
            .map(draw)
            .collect();
        page.chart = Some(chart);
        page.count = opened.count(f, &song);
        if let Some(field) = &self.field {
            field.draw_page(&mut page);
            return page;
        }
        page.header = Some(self.song_header(f, &song, &actions));
        self.song_foot(f, &mut page, &song, &actions);
        if self.help {
            // Esc only closes the help.
            explain(
                &mut page,
                f,
                &self.song_actions(f, false),
                &self.song_help(f, &song),
            );
        }
        page
    }

    fn song_header(&self, f: &Facts, song: &Song, actions: &Actions) -> Header {
        let opened = self.opened();
        let (taking, job) = (opened.take_now(), opened.playing());
        let state = match taking {
            Some(run) if run.inside => "Recording",
            Some(run) if run.counted => "Count-in",
            Some(_) => "Lead-in",
            None if opened.pending.is_some() || !opened.begins.is_never() => "Starting",
            None if opened.run.is_some() => "Listening",
            None if !self.saves_room(f) => "Ready",
            None if f.room.state == RoomState::Starting => "Starting",
            None => "Between takes",
        };
        let over = taking
            .map(|run| run.over)
            .filter(|over| *over > 0 && opened.position(f) >= *over);
        let waits = opened.session.is_some() && opened.has_unwritten();
        let (fact, quiet) = if !self.note.is_empty() {
            (self.note.clone(), false)
        } else if let Some(over) = over {
            // People go on after the last layer, and wonder why it is silent.
            (
                format!(
                    "your layers end at {}",
                    playing_time(real(over) / real(song.spec.sample_rate))
                ),
                true,
            )
        } else if let Some(job) = job {
            (
                format!(
                    "{}, {}",
                    self.job_name(f, song, job),
                    take_words(job.number)
                ),
                false,
            )
        } else if waits && !f.no_sounds.is_empty() {
            // The foot says why.
            ("Not saved".into(), false)
        } else if waits {
            ("Not saved yet: looking for the inputs".into(), false)
        } else if opened.session.is_some() {
            ("looking for the inputs with sound".into(), true)
        } else if opened.silent && opened.fresh {
            ("nothing was heard in this session".into(), true)
        } else {
            (title_of(f, song), true)
        };
        Header {
            state: state.into(),
            fact: text(fact),
            quiet,
            action: actions
                .contains_key("space")
                .then(|| self.space_words(song)),
        }
    }

    /// The name of the layer that somebody plays. While the recorder starts, nobody has played
    /// anything for a new one.
    fn job_name(&self, f: &Facts, song: &Song, job: &Run) -> String {
        if let Some(held) = layer_in(song, &job.layer).filter(|_| !job.fresh) {
            return held.name.clone();
        }
        if self.opened().pending.is_some() {
            return "new layer".into();
        }
        self.fresh_name(f, song)
    }

    /// The name that the new layer would get now.
    pub(super) fn fresh_name(&self, f: &Facts, song: &Song) -> String {
        let names: Vec<_> = self.new_row(f).iter().map(|row| row.name.clone()).collect();
        if names.is_empty() {
            return "new layer".into();
        }
        layer_name(song, &f.input_of(&f.tracks_of_rows(&names)), "")
    }

    pub(super) fn space_words(&self, song: &Song) -> String {
        let opened = self.opened();
        let is_early = opened
            .take_now()
            .is_some_and(|run| !run.inside && !run.has_played_early());
        if opened.pending.is_some() || !opened.begins.is_never() || is_early {
            return "cancel".into();
        }
        if opened.run.is_some() {
            return "stop".into();
        }
        if song.spec.layers.is_empty() && opened.fresh {
            return "record a new song".into();
        }
        if opened.place > 0 {
            return format!(
                "record a new layer from {}",
                place_words(song, opened.place)
            );
        }
        "record a new layer".into()
    }
}

impl OpenedSong {
    /// Shows the whole song, and gets wider when a take goes past its end.
    fn chart(&self, f: &Facts, song: &Song) -> Chart {
        let (position, length) = (self.position(f), length(song));
        let needed = seconds(length.max(position), song);
        let mut to = SHORTEST_CHART;
        while to < needed {
            to *= 2.0;
        }
        let stops = stops_of(song);
        let mut places: Vec<_> = stops
            .into_iter()
            .map(|stop| Place {
                at: seconds(stop.at, song),
                label: stop.label,
            })
            .collect();
        if self.run.is_some() && length == 0 {
            if places.is_empty() {
                places.push(Place {
                    at: 0.0,
                    label: "start".into(),
                });
            }
            places.push(Place {
                at: to,
                label: playing_time(to),
            });
        }
        Chart {
            from: 0.0,
            to,
            position: seconds(position, song),
            runs: self.run.is_some(),
            place: seconds(self.place, song),
            places,
            bars: bars(song).map(|bars| DrawnBars {
                at: 0.0,
                seconds: seconds(bars.line(1), song),
            }),
            chords: Vec::new(),
            sample_rate: unsigned(song.spec.sample_rate),
        }
    }

    /// The number before a take: the beat, or the seconds that are left.
    fn count(&self, f: &Facts, song: &Song) -> Option<Count> {
        let run = self.take_now().filter(|run| !run.inside)?;
        let position = self.position(f);
        let Some(click) = song.spec.click.as_ref().filter(|_| run.counted) else {
            let left = whole((seconds(run.at - position, song) - 0.02).ceil()).max(1);
            let words = if left == 1 { "second" } else { "seconds" };
            return Some(Count {
                number: unsigned(left),
                words: words.into(),
                dim: false,
            });
        };
        let beat = real(song.spec.sample_rate) * 60.0 / click.beats_per_minute;
        let beat_of = |place: i64| real(place - run.beat_one) / beat;
        let last = whole((beat_of(run.at) - 0.01).ceil()) - 1;
        let now = whole((beat_of(position) + EARLY_BEAT).floor())
            .max(nearest(beat_of(run.from())))
            .min(last);
        let bar = now.div_euclid(click.beats);
        let left = whole((beat_of(run.at) / real(click.beats) - 1e-6).ceil()) - bar;
        let words = if left > 1 {
            format!("{left} bars")
        } else {
            "last bar".into()
        };
        Some(Count {
            number: unsigned(now.rem_euclid(click.beats) + 1),
            words,
            dim: left > 1,
        })
    }
}
