//! What the writer's thread tells the rest of the recorder about the audio
//! that it saved.
//!
//! The writer never waits for anyone here. It takes locks that others hold
//! only to copy some memory, and what it says can't fail.

use std::sync::{Arc, Mutex};

use crate::gaps::Gap;
use crate::levels::Levels;
use crate::midi::ports::Wake;
use crate::overview::{Tracks, lock};
use crate::time::monotonic;

/// How often the notes get an anchor and a sync, in nanoseconds of audio.
/// It's the cadence of the audio's syncs, so a crash loses no more notes than
/// audio.
const ANCHOR_NANOSECONDS: u64 = 2_000_000_000;

/// A moment at which the audio in the files ended.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Anchor {
    /// `CLOCK_MONOTONIC`, in nanoseconds. PipeWire uses this clock, and so
    /// does the kernel for each MIDI message.
    pub at: u64,
    pub frame: u64,
    pub sample_rate: u32,
}

/// One block that the files have now.
#[derive(Clone, Copy, Debug)]
pub struct Saved<'a> {
    /// The end of the audio after this block.
    pub anchor: Anchor,
    pub frames: usize,
    pub samples: &'a [f32],
}

#[derive(Default)]
struct Moment {
    /// The length of the files when the recorder opened them.
    begin: Option<u64>,
    newest: Option<Anchor>,
    /// The time of the last anchor for which the keeper was woken.
    woken_for: Option<u64>,
    is_due: bool,
    closing: bool,
}

#[derive(Clone)]
pub struct Beside(Arc<Shared>);

struct Shared {
    tracks: Mutex<Tracks>,
    moment: Mutex<Moment>,
    levels: Levels,
    wake: Wake,
}

/// What the keeper's thread has to do.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Due {
    pub newest: Option<Anchor>,
    /// Whether it's time to write the anchor down, and to sync.
    pub anchor: bool,
    pub closing: bool,
}

impl Beside {
    /// `wake` ends the wait of the keeper's thread.
    pub fn new(tracks: usize, levels: Levels, wake: Wake) -> Self {
        Self(Arc::new(Shared {
            tracks: Mutex::new(Tracks::new(tracks)),
            moment: Mutex::default(),
            levels,
            wake,
        }))
    }

    /// Notes what the files have before this recorder adds anything.
    pub fn begin(&self, frames: u64, sample_rate: Option<u32>, gaps: &[Gap]) {
        lock(&self.0.moment).begin = Some(frames);
        if let Some(sample_rate) = sample_rate {
            lock(&self.0.tracks).begin(frames, sample_rate, gaps);
        }
    }

    /// Hears one block. The writer's thread calls this after each write.
    pub fn saved(&self, block: Saved) {
        let anchor = block.anchor;
        let offset = anchor.frame.saturating_sub(block.frames as u64);
        let sums =
            lock(&self.0.tracks).hear(offset, anchor.sample_rate, block.frames, block.samples);
        self.0
            .levels
            .hear(sums, block.frames as u64, anchor.at, monotonic());
        let mut moment = lock(&self.0.moment);
        moment.newest = Some(anchor);
        let since = moment.woken_for.map(|at| anchor.at.saturating_sub(at));
        if since.is_none_or(|since| since >= ANCHOR_NANOSECONDS) {
            moment.woken_for = Some(anchor.at);
            moment.is_due = true;
            self.0.wake.wake();
        }
    }

    /// Hears that the storage has every block so far.
    pub fn synced(&self) {
        lock(&self.0.tracks).mark();
    }

    /// Hears that every block since then is lost.
    pub fn cut(&self) {
        lock(&self.0.tracks).cut();
    }

    /// Tells the keeper to save what it has, and to end.
    pub fn close(&self) {
        lock(&self.0.moment).closing = true;
        self.0.wake.wake();
    }

    /// The length of the files when the recorder opened them.
    pub fn begun_at(&self) -> u64 {
        lock(&self.0.moment).begin.unwrap_or(0)
    }

    pub fn due(&self) -> Due {
        let mut moment = lock(&self.0.moment);
        Due {
            newest: moment.newest,
            anchor: std::mem::take(&mut moment.is_due) || moment.closing,
            closing: moment.closing,
        }
    }

    pub fn tracks(&self) -> &Mutex<Tracks> {
        &self.0.tracks
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn at(milliseconds: u64) -> Anchor {
        Anchor {
            at: milliseconds * 1_000_000,
            frame: milliseconds,
            sample_rate: 1000,
        }
    }

    fn beside() -> Beside {
        Beside::new(1, Levels::new(1), Wake::new().unwrap())
    }

    #[test]
    fn an_anchor_is_due_at_the_first_block_and_then_with_each_sync_of_the_audio() {
        let beside = beside();
        beside.begin(0, None, &[]);
        assert_eq!(beside.due(), Due::default());
        let mut due = Vec::new();
        for milliseconds in (500..=5000).step_by(500) {
            let samples = [0.5; 500];
            beside.saved(Saved {
                anchor: at(milliseconds),
                frames: 500,
                samples: &samples,
            });
            let now = beside.due();
            assert_eq!(now.newest, Some(at(milliseconds)));
            if now.anchor {
                due.push(milliseconds);
            }
        }
        assert_eq!(due, [500, 2500, 4500]);
        assert_eq!(lock(beside.tracks()).seconds(), 5);
    }

    #[test]
    fn the_end_has_the_last_anchor() {
        let beside = beside();
        beside.begin(7, Some(1000), &[]);
        assert_eq!(beside.begun_at(), 7);
        beside.close();
        let due = beside.due();
        assert!(due.anchor && due.closing);
    }
}
