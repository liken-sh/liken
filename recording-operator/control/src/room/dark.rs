//! When the screen goes black. A Ready screen lights a room where people do other things, so
//! it goes black after the `darkAfter` of the Recorder. Any other picture has something that a
//! person needs to see.
//!
//! With `spec.live`, somebody who plays an instrument lights the screen too. Other sound
//! restarts the time of a lit screen, and leaves a dark one dark. With `spec.tuner`, a note
//! that somebody holds for half a second also lights it. The state of the tuner itself, also a
//! failed one, does neither.

use recording::Recorder;
use screen_contract::{LastState, Line, State};

use crate::recorder::OnScreen;
use crate::time::{Span, Time};

/// What somebody in the room does without the space bar.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Activity {
    /// It's about an instrument: a key that moved, sound on one of its returns, or a note that
    /// the tuner heard for half a second.
    pub plays: bool,
    /// It's about every other channel, and about a song that is split.
    pub sounds: bool,
}

/// How long the screen has shown nothing but Ready. It's only in memory, so a new pod starts
/// with a lit screen and the full time.
#[derive(Clone, Debug, Default)]
pub struct Darkness {
    /// When that began. It's never while there is something else.
    since: Time,
    /// In how long the screen has to go black. It's absent when that isn't ahead.
    pub due: Option<Span>,
}

impl Darkness {
    /// Starts the time again.
    pub fn light_up(&mut self) {
        self.since = Time::NEVER;
    }

    /// Says whether the screen is black instead of showing a line. `waits` means that the
    /// result of a press is still to come, or that a song plays.
    pub fn covers(
        &mut self,
        line: &Line,
        recorder: Option<&Recorder>,
        waits: bool,
        does: Activity,
        now: Time,
    ) -> bool {
        self.due = None;
        let Some(recorder) = recorder.filter(|_| !waits && is_idle(line)) else {
            self.light_up();
            return false;
        };
        let after = recorder.spec.dark_time();
        let is_lit = self.since.is_never() || after.is_none_or(|after| now < self.since + after);
        if self.since.is_never() || does.plays || does.sounds && is_lit {
            self.since = now;
        }
        let Some(after) = after else {
            return false;
        };
        let left = self.since + after - now;
        if left <= Span::ZERO {
            return true;
        }
        self.due = Some(left);
        false
    }
}

/// Says whether a line says nothing but Ready. The last session is part of it once it's saved,
/// or when it has no audio to save.
fn is_idle(line: &Line) -> bool {
    line.state == State::Ready
        && line.message.as_deref().is_none_or(str::is_empty)
        && line.unsaved.is_none()
        && line
            .last
            .as_ref()
            .is_none_or(|last| matches!(last.state, LastState::Saved | LastState::Empty))
}
