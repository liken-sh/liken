//! Which lines go out, and when. A change of the levels or the notes waits for a moment after
//! the last line, and on a dark screen for the next beat. Every other change goes out at once.

use std::time::Duration;

use screen_contract::Line;
use tokio::time::Instant;

use super::Control;
use crate::encoding;
use crate::live_view::CLOCK_KEYS;
use crate::room::dark::Darkness;
use crate::room::picture::draw;
use crate::room::steady::steady;
use crate::time::{Span, Time};

/// The shortest time between two lines that differ only in what moves all the time, such as the
/// levels. A new state never waits.
const LINE_GAP: Span = Span::millis(50);

#[derive(Default)]
pub(super) struct Shown {
    /// The last line without its time, and when it went out.
    line: Option<Line>,
    at: Time,
    /// The same without everything that moves all the time.
    steady: Option<Line>,
    /// When a change has waited for `LINE_GAP`.
    pub line_at: Option<Instant>,
    pub darkness: Darkness,
    pub is_dark: bool,
    /// When the screen has to go black.
    pub dark_at: Option<Instant>,
}

impl Control {
    /// Sends the line when it is a new one, and when `is_beat` is true.
    pub(super) fn show(&mut self, is_beat: bool) {
        let now = self.now.now();
        self.session.forget_complaint(now);
        let mut next = self.draw(now);
        let waits = self.session.is_pressing(now)
            || self.pages.is_busy()
            || self.pages.field.is_some()
            || self.pages.chords.is_some();
        let facts = self.facts(now);
        let waits = waits || self.pages.clock_goes(&facts);
        let does = self.activity(now);
        let shown = &mut self.shown;
        let recorder = self.session.recorder.as_deref();
        next.dark = shown.darkness.covers(&next, recorder, waits, does, now);
        shown.is_dark = next.dark;
        let after = |left: Span| {
            let left = left.as_nanoseconds().max(0).unsigned_abs();
            Instant::now() + Duration::from_nanos(left)
        };
        shown.dark_at = shown.darkness.due.map(after);

        shown.line_at = None;
        let steady = Some(steady(&next));
        let time = next.now.replace(0.0);
        if steady == shown.steady {
            let is_same = shown.line.as_ref() == Some(&next);
            let wait = shown.at + LINE_GAP - now;
            if wait > Span::ZERO {
                if !next.dark && !is_same {
                    shown.line_at = Some(after(wait));
                }
                return;
            }
            if !is_beat && (next.dark || is_same) {
                return;
            }
        }
        (shown.steady, shown.at) = (steady, now);
        let before = shown.line.insert(next);
        before.now = time;
        match encoding::to_string(before) {
            Ok(line) => self.served.publish(line),
            // The screen shows Unknown after a silence.
            Err(why) => (self.log)(format!("encoding the picture: {why}")),
        }
        before.now = Some(0.0);
        self.session.loudness.shown = true;
        self.live.sent(now);
        self.splitter.sent();
    }

    fn draw(&mut self, now: Time) -> Line {
        let moment = self.moment(now);
        let mut line = draw(&self.session.sight, &self.session.heard, &moment);
        self.draw_live(&mut line, now);
        self.draw_tuner(&mut line, now);
        self.draw_play_along(&mut line, now);
        self.draw_page(&mut line, now);
        line
    }

    /// Adds the page to a line. A message about a key comes before the one of the room, and one
    /// about a muted playback after it.
    fn draw_page(&mut self, line: &mut Line, now: Time) {
        let facts = self.facts(now);
        let (page, message) = self.pages.draw(&facts);
        line.page = page;
        if self.layers.kit.is_some() {
            // The screen asks for a wave as soon as a page names it.
            let layers = self.pages.layers_of_waves().into_iter().collect();
            let address = self.layers.address().to_owned();
            self.served.waves.show(address, layers);
        }
        if let Some(song) = line
            .play_along
            .as_mut()
            .filter(|_| facts.clock.wanted.is_some())
        {
            song.rests = self.pages.clock_goes(&facts);
            for part in &mut song.parts {
                if CLOCK_KEYS.contains(&&*part.key.to_lowercase()) {
                    part.key.clear();
                }
            }
        }
        if !message.is_empty() {
            line.message = Some(message);
        }
        if line.message.as_deref().is_none_or(str::is_empty) {
            line.message = Some(self.pages.silence(&facts)).filter(|text| !text.is_empty());
        }
    }

    /// A line of the Sequencers changes nothing but the notes of the next picture. While that
    /// has to wait for `LINE_GAP`, nobody would see a picture, so none is drawn. A key, a level,
    /// and the clock wake the loop in another way.
    pub(super) fn waits_for_line(&mut self) -> bool {
        let wait = self.shown.at + LINE_GAP - self.now.now();
        if self.shown.at.is_never() || wait <= Span::ZERO || self.shown.is_dark {
            return false;
        }
        let left = Duration::from_nanos(wait.as_nanoseconds().unsigned_abs());
        let line_at = &mut self.shown.line_at;
        line_at.get_or_insert_with(|| Instant::now() + left);
        true
    }
}
