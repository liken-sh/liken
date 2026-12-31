use recording::Song;

use super::kept_layers;
use crate::numbers::{even, nearest, real};

/// How long somebody has before a take in a song without a tempo.
const LEAD_IN_SECONDS: i64 = 4;

/// The bar lines of a song, as frames of the song. Line 0 is frame 0.
#[derive(Clone, Copy, Debug)]
pub struct Bars {
    beats: i64,
    /// The length of a beat in frames, with its fraction.
    beat: f64,
    /// How far a place can be from a line and still be on it.
    close: f64,
}

/// Returns the bar lines of a song that has any. The lines follow the click, also when
/// the layers were played to another tempo. A song without a grid has lines only until its
/// first layer decides whether it gets one.
pub fn bars(song: &Song) -> Option<Bars> {
    if song.spec.grid.is_none() && kept_layers(&song.spec).next().is_some() {
        return None;
    }
    of_click(song)
}

fn of_click(song: &Song) -> Option<Bars> {
    let click = song.spec.click.as_ref()?;
    if click.beats_per_minute <= 0. || click.beats < 1 {
        return None;
    }
    let rate = real(song.spec.sample_rate);
    Some(Bars {
        beats: click.beats,
        beat: rate * 60. / click.beats_per_minute,
        close: rate / 50.,
    })
}

impl Bars {
    /// The frame of a beat, where 0 is the first one of the song. The player rounds in the
    /// same way, so a line is where the click sounds.
    fn beat(&self, number: i64) -> i64 {
        even(real(number) * self.beat)
    }

    /// The frame of a bar line.
    pub fn line(&self, number: i64) -> i64 {
        self.beat(number * self.beats)
    }

    /// The number of the line that is closest to a place, and whether the place is on it.
    pub fn nearest(&self, place: i64) -> (i64, bool) {
        let number = nearest(real(place) / (real(self.beats) * self.beat));
        (number, real(place - self.line(number)).abs() < self.close)
    }

    /// The last line before a place. A place on a line is neither before nor after it.
    pub fn before(&self, place: i64) -> i64 {
        let (number, on) = self.nearest(place);
        if on || self.line(number) > place {
            number - 1
        } else {
            number
        }
    }

    /// The first line after a place.
    pub fn after(&self, place: i64) -> i64 {
        let (number, on) = self.nearest(place);
        if on || self.line(number) < place {
            number + 1
        } else {
            number
        }
    }
}

/// Returns where a take from this place begins to run, and a frame on which a bar begins.
/// The count-in always starts with a beat 1. So from the middle of a bar, it starts at the
/// bar line before and is longer. When the place isn't on a beat, because the song has no
/// grid or its tempo changed, beat 1 is at the place.
pub fn count_in(song: &Song, place: i64) -> (i64, i64) {
    let (Some(click), Some(lines)) = (&song.spec.click, of_click(song)) else {
        return (place - LEAD_IN_SECONDS * song.spec.sample_rate, place);
    };
    let on_a_beat = bars(song).is_some_and(|bars| {
        let beat = bars.beat(nearest(real(place) / bars.beat));
        real(beat - place).abs() < bars.close
    });
    let beat_one = if on_a_beat { 0 } else { place };
    let count = click.count_in_bars;
    if count == 0 {
        return (place, beat_one);
    }
    if beat_one == place {
        return (place - lines.line(count), beat_one);
    }
    let (number, on) = lines.nearest(place);
    let number = if on { number } else { lines.before(place) };
    (lines.line(number - count), beat_one)
}
