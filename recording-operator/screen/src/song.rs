//! What the screen knows about the song that is open, beside its last line: how
//! far it plays, the sound of the take, and the waves of the layers.
mod fetch;
mod played;
mod playhead;
mod waves;

pub use fetch::Fetch;
pub use played::Played;
use playhead::Playhead;
pub use waves::{COUNT, Piece, Request, Wave, Waves, wanted};

use crate::contract::{Chart, Line, Page, PageName, State};

#[derive(Debug, Default)]
pub struct Song {
    playhead: Option<Playhead>,
    pub played: Played,
    pub waves: Waves,
}

impl Song {
    /// Takes a line that was made at `now`, on control's clock.
    pub(crate) fn hear(&mut self, line: &Line, now: f64) {
        let page = line
            .page
            .as_ref()
            .filter(|page| page.name == PageName::Song);
        let Some((page, chart)) = page.and_then(|page| Some((page, page.chart.as_ref()?))) else {
            *self = Self {
                waves: self.waves.closed(),
                ..Self::default()
            };
            return;
        };
        self.playhead = Some(Playhead::hear(self.playhead, chart, now));
        // The waves come first, because a take that is over becomes the wave of
        // its layer.
        self.waves.hear(page, &self.played);
        let saved = line.state == State::Recording;
        if chart.runs && (saved || !page.taking) {
            self.played.hear(&line.tracks, chart.position, page.taking);
        } else if !chart.runs {
            self.played = Played::default();
        }
    }

    /// The place that is heard at this second of control's clock.
    pub fn position(&self, now: f64) -> f64 {
        self.playhead.map_or(0., |head| head.at(now))
    }

    /// The seconds until the picture of a song that runs changes.
    pub fn next_step(&self, chart: &Chart, now: f64) -> f64 {
        let position = self.position(now);
        if position < 0. {
            return -position;
        }
        let step = step(chart);
        let pixel = ((position / step + 1e-6).floor() + 1.) * step - position;
        // The clock in the header has whole seconds.
        pixel.min(position.floor() + 1. - position).max(0.001)
    }
}

/// The shortest step of the position that somebody can see, in seconds. It is a
/// pixel of the chart on a page that is 1920 wide.
pub fn step(chart: &Chart) -> f64 {
    (chart.to - chart.from).max(1.) / 1340.
}

/// The page of a song, when it is the one that is open.
pub fn open(line: &Line) -> Option<&Page> {
    line.page
        .as_ref()
        .filter(|page| page.name == PageName::Song && page.chart.is_some())
}
