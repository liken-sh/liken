//! What becomes of a loop that somebody taught, or gave up, until the Recorder has it. The API
//! server can refuse a write or not answer. The page then goes on with the loop as it has to
//! be, and writes it again after a pause.

use recording::{Learn, Loop, LoopBegin};

use crate::facts::Facts;
use crate::pages::Pages;
use crate::time::{Span, Time};

/// The pause after the first write that failed. Each later one is twice as long, up to
/// [`LONGEST_PAUSE`].
const FIRST_PAUSE: Span = Span::seconds(1);
const LONGEST_PAUSE: Span = Span::seconds(30);

/// The loop as it has to be after somebody taught one. The Recorder can still say that they
/// teach it, from the bar in `of`.
#[derive(Clone, Debug)]
pub(crate) struct EndedTeaching {
    of: LoopBegin,
    pub chords: Loop,
    /// The bars of the Recorder at that time.
    before: Vec<String>,
}

/// What the page knows about its writes of the loop.
#[derive(Clone, Debug, Default)]
pub struct LoopSaving {
    pub(crate) ended: Option<EndedTeaching>,
    /// The writes in a row that failed. Until `again_at`, the page writes nothing by itself.
    pub(crate) failures: u32,
    again_at: Time,
    /// The complaint of the page about them, and the one about a J that was refused beside
    /// them.
    pub(crate) says: String,
    pub(crate) pressed: String,
}

/// The first bar of a loop that somebody teaches.
pub(super) fn begin_of(learn: &Learn) -> LoopBegin {
    LoopBegin {
        start_at: learn.start_at.clone(),
        bar: learn.bar,
        ..LoopBegin::default()
    }
}

impl LoopSaving {
    /// Takes a write that changed nothing.
    pub(crate) fn failed(&mut self, now: Time) {
        let pause = FIRST_PAUSE * (1 << self.failures.min(10));
        self.failures += 1;
        self.again_at = now + pause.min(LONGEST_PAUSE);
    }

    /// Whether the page has to keep quiet after a failure.
    pub(super) fn waits(&self, now: Time) -> bool {
        now < self.again_at
    }

    /// The time until the next try, and nothing when nothing failed.
    pub fn due(&self, now: Time) -> Option<Span> {
        self.waits(now)
            .then(|| (self.again_at - now).max(Span::millis(1)))
    }

    /// Forgets a teaching that somebody gave up in the bar where the next one begins. The
    /// Recorder may not know that yet.
    pub(super) fn begin(&mut self, of: &LoopBegin) {
        self.ended.take_if(|ended| ended.of == *of);
    }
}

impl Pages {
    /// The loop as the page shows it and as the keys change it.
    pub(crate) fn loop_now(&self, f: &Facts) -> Loop {
        let chords = f.clock.loop_now();
        match (&self.saving.ended, &chords.learn) {
            (Some(ended), Some(learn)) if begin_of(learn) == ended.of => ended.chords.clone(),
            _ => chords,
        }
    }

    /// Ends the teaching of a loop for good, whatever becomes of the write.
    pub(super) fn end_teaching_with(&mut self, f: &Facts, of: LoopBegin, chords: Loop) {
        self.taught = None;
        self.saving.ended = Some(EndedTeaching {
            of,
            chords: chords.clone(),
            before: f.clock.loop_now().bars,
        });
        self.write_loop(chords);
    }

    /// Writes the loop again that the Recorder doesn't have, and forgets it when the Recorder
    /// has it.
    pub(crate) fn follow_saving(&mut self, f: &Facts) {
        let Some(ended) = self.saving.ended.as_ref().filter(|_| !f.clock.unwritten) else {
            return;
        };
        let mut now = f.clock.loop_now();
        if now
            .learn
            .as_ref()
            .is_none_or(|learn| begin_of(learn) != ended.of)
        {
            self.saving.ended = None;
        } else if now.bars != ended.before {
            // Somebody else wrote these bars since then, so they stay, and only the teaching
            // ends.
            now.learn = None;
            self.end_teaching_with(f, ended.of.clone(), now);
        } else if !self.saving.waits(f.now) {
            self.write_loop(ended.chords.clone());
        }
    }
}
