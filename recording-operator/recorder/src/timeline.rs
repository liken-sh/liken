//! Where a moment of the session is in its files.
//!
//! The crystal of a sound card never runs at exactly the nominal rate. At
//! 100 ppm, a marker two hours into a session would be 0.72 seconds away
//! from its audio. So the audio has the real rate here, which follows from
//! the time that all of it took. The silence of a gap whose length is a time
//! of the machine's clock has the nominal rate, because the recorder made it
//! with that rate.

use std::ops::Range;

use jiff::Timestamp;

use crate::clock::{DRIFT_PPM, SECOND};
use crate::gaps::{Cause, Gap};
use crate::summary::Audio;
use crate::writer::MOST_STOPPED_SECONDS;

pub struct Timeline<'a> {
    audio: &'a Audio,
    /// `None` when every frame counts at the nominal rate.
    played: Option<Played>,
}

/// The part of a session that has the sound card's rate.
struct Played {
    frames: i128,
    /// The time that these frames took, in nanoseconds multiplied by the
    /// nominal rate. All times here have this unit, in which a frame at the
    /// nominal rate takes [`SECOND`]. So nothing is rounded before the end,
    /// and an offset can't go backward where the rate changes.
    time: i128,
    /// The silence that has the nominal rate, in order and without overlap.
    silences: Vec<Range<u64>>,
}

impl<'a> Timeline<'a> {
    pub fn new(audio: &'a Audio) -> Self {
        Self {
            audio,
            played: Played::new(audio),
        }
    }

    /// The frame that was played at `time`, or `None` when that is outside
    /// the audio.
    pub fn frame_at(&self, time: Timestamp) -> Option<u64> {
        let after = time.as_nanosecond() - self.audio.started_at.as_nanosecond();
        if after < 0 {
            return None;
        }
        let after = after * i128::from(self.audio.sample_rate);
        match &self.played {
            Some(_) if self.audio.ended_at < Some(time) => None,
            Some(played) => played.frame_after(after),
            None => u64::try_from(after / SECOND).ok(),
        }
        .filter(|frame| *frame <= self.audio.frames)
    }
}

impl Played {
    /// Returns `None` when the end of the audio isn't known, or when the
    /// machine's clock was changed during the session. The real rate would
    /// then move every marker, also those from before the change, which the
    /// nominal rate keeps right.
    fn new(audio: &Audio) -> Option<Self> {
        let lasted = audio.ended_at?.as_nanosecond() - audio.started_at.as_nanosecond();
        if audio.gaps.iter().any(|gap| has_wrong_length(gap, audio)) {
            return None;
        }
        let silences = silences(audio);
        let silent: u64 = silences.iter().map(|gap| gap.end - gap.start).sum();
        let frames = i128::from(audio.frames.checked_sub(silent)?);
        let time = lasted * i128::from(audio.sample_rate) - i128::from(silent) * SECOND;
        let difference = (frames * SECOND - time).abs();
        // A session of no time has no rate. When the clock moved backward,
        // the time is negative, and so is its limit.
        (frames > 0 && difference * 1_000_000 <= time * DRIFT_PPM).then_some(Self {
            frames,
            time,
            silences,
        })
    }

    fn frame_after(&self, after: i128) -> Option<u64> {
        // A frame of the sound card takes `time / frames`, so with every
        // time multiplied by `frames`, no division is left until the end.
        let mut left = after * self.frames;
        let nominal = SECOND * self.frames;
        let mut frame = 0;
        for silence in &self.silences {
            let audio = i128::from(silence.start - frame) * self.time;
            if left < audio {
                break;
            }
            left -= audio;
            frame = silence.start;
            let silent = i128::from(silence.end - silence.start) * nominal;
            if left < silent {
                return u64::try_from(left / nominal).ok().map(|more| frame + more);
            }
            left -= silent;
            frame = silence.end;
        }
        u64::try_from(left / self.time)
            .ok()
            .map(|more| frame + more)
    }
}

/// The parts of the files that have the nominal rate. Two gaps of the log
/// can cover the same frames, when the last one stands for all that a full
/// outbox had no space to log.
fn silences(audio: &Audio) -> Vec<Range<u64>> {
    let mut gaps: Vec<&Gap> = audio.gaps.iter().filter(|gap| gap.is_a_time()).collect();
    gaps.sort_by_key(|gap| gap.offset);
    let mut end = 0;
    let mut silences = Vec::new();
    for gap in gaps {
        let start = gap.offset.max(end);
        end = end.max(gap.end().min(audio.frames));
        if start < end {
            silences.push(start..end);
        }
    }
    silences
}

/// Whether the machine's clock gave a gap a length that the writer didn't
/// believe. A stop that seemed to take no time, or less, has the length 0,
/// and one of more than a day was cut. The frames and the clock then
/// disagree by an unknown time, which can be short enough to look like
/// drift.
fn has_wrong_length(gap: &Gap, audio: &Audio) -> bool {
    let most = MOST_STOPPED_SECONDS * u64::from(audio.sample_rate);
    gap.cause == Cause::RecorderStopped && (gap.frames == 0 || gap.frames >= most)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Duration;

    const HOUR: u64 = 3600;

    /// A session at 48 kHz that the machine's clock says took `seconds`.
    fn lasting(seconds: u64, frames: u64) -> Audio {
        let started_at: Timestamp = "2026-12-22T00:00:00Z".parse().unwrap();
        Audio {
            started_at,
            ended_at: Some(started_at + Duration::from_secs(seconds)),
            sample_rate: 48_000,
            frames,
            gaps: Vec::new(),
        }
    }

    fn frame_after(audio: &Audio, seconds: u64) -> Option<u64> {
        Timeline::new(audio).frame_at(audio.started_at + Duration::from_secs(seconds))
    }

    #[test]
    fn a_marker_follows_a_sound_card_that_is_faster_or_slower_than_its_nominal_rate() {
        // 100 ppm of two hours at 48 kHz are 34,560 frames.
        let nominal = 2 * HOUR * 48_000;
        let fast = lasting(2 * HOUR, nominal + 34_560);
        let slow = lasting(2 * HOUR, nominal - 34_560);
        let frames = [&fast, &slow].map(|audio| {
            [0, HOUR, 2 * HOUR, 2 * HOUR + 1].map(|seconds| frame_after(audio, seconds))
        });
        assert_eq!(
            frames,
            [
                [Some(0), Some(172_817_280), Some(345_634_560), None],
                [Some(0), Some(172_782_720), Some(345_565_440), None],
            ]
        );
    }

    #[test]
    fn a_rate_that_drift_can_not_explain_leaves_the_markers_at_the_nominal_rate() {
        // 800 ppm of 1000 seconds at 48 kHz are 38,400 frames.
        let nominal = 1000 * 48_000;
        let half_way = [
            nominal - 38_401,
            nominal - 38_400,
            nominal + 38_400,
            nominal + 38_401,
        ]
        .map(|frames| frame_after(&lasting(1000, frames), 500).unwrap());
        assert_eq!(
            half_way,
            [24_000_000, 23_980_800, 24_019_200, 24_000_000],
            "just past the limit, at it, at it, and just past it"
        );
    }

    #[test]
    fn a_clock_that_says_the_session_took_no_time_leaves_the_markers_at_the_nominal_rate() {
        let empty = lasting(0, 0);
        assert_eq!([0, 1].map(|s| frame_after(&empty, s)), [Some(0), None]);
        let mut backward = lasting(0, 48_000);
        backward.ended_at = Some(Timestamp::UNIX_EPOCH);
        assert_eq!(frame_after(&backward, 1), Some(48_000));
    }

    /// A session with one hour of audio on each side of a stop, whose clock
    /// says that it took `unexplained` seconds longer than its frames.
    fn stopped_for(seconds: u64, unexplained: u64) -> Audio {
        let mut audio = lasting(
            2 * HOUR + seconds + unexplained,
            (2 * HOUR + seconds) * 48_000,
        );
        audio.gaps = vec![Gap {
            offset: HOUR * 48_000,
            frames: seconds * 48_000,
            cause: Cause::RecorderStopped,
            exact: false,
        }];
        audio
    }

    #[test]
    fn a_stop_whose_length_was_cut_leaves_the_markers_at_the_nominal_rate() {
        // The unexplained time is within the limit for drift in all of them.
        let cut_to_a_day = stopped_for(24 * HOUR, 3);
        let clock_moved_backward = stopped_for(0, 3);
        let measured = stopped_for(HOUR, 3);
        let half_an_hour = [cut_to_a_day, clock_moved_backward, measured]
            .map(|audio| frame_after(&audio, HOUR / 2).unwrap());
        assert_eq!(half_an_hour, [86_400_000, 86_400_000, 86_364_014]);
    }

    #[test]
    fn a_short_session_moves_its_markers_by_no_more_than_the_error_of_its_end() {
        // The last cycle of these five seconds started 3 ms late.
        let mut audio = lasting(5, 5 * 48_000);
        audio.ended_at = audio.ended_at.map(|time| time + Duration::from_millis(3));
        let frames = [1, 4].map(|seconds| frame_after(&audio, seconds).unwrap());
        assert_eq!(frames, [47_971, 191_884]);
    }

    #[test]
    fn a_marker_after_a_long_stop_names_the_audio_that_was_played_then() {
        // A sound card that is 100 ppm fast records a minute, nothing for
        // ten hours, and then an hour. The stop follows the machine's clock.
        let played = |seconds: u64| seconds * 48_000 + seconds * 48_000 / 10_000;
        let stop = 10 * HOUR * 48_000;
        let mut audio = lasting(60 + 11 * HOUR, played(60) + stop + played(HOUR));
        audio.gaps = vec![Gap {
            offset: played(60),
            frames: stop,
            cause: Cause::RecorderStopped,
            exact: false,
        }];
        let frame = frame_after(&audio, 60 + 10 * HOUR);
        assert_eq!(frame, Some(played(60) + stop));
    }

    /// Every kind of gap, and whether the machine's clock gave its length.
    const KINDS: [(Cause, bool, bool); 14] = [
        (Cause::RecorderStopped, false, true),
        (Cause::SignalLost, false, true),
        (Cause::ConnectionLost, false, true),
        (Cause::ClockChanged, false, true),
        (Cause::ClockJumped, false, true),
        (Cause::Overrun, false, true),
        (Cause::ClockJumped, true, false),
        (Cause::RecorderBehind, true, false),
        (Cause::RecorderBehind, false, false),
        (Cause::OutboxFull, true, false),
        (Cause::OutboxFull, false, false),
        (Cause::OutboxFailed, true, false),
        (Cause::OutboxFailed, false, false),
        (Cause::RecorderStopped, true, false),
    ];

    /// A stretch of a session, with the times and the frames at which it
    /// really began and ended.
    struct Stretch {
        nanoseconds: [i128; 2],
        frames: [u64; 2],
        silent: bool,
    }

    /// A session whose sound card has a random drift, with two gaps of each
    /// kind in a random order.
    struct Generated {
        audio: Audio,
        stretches: Vec<Stretch>,
    }

    /// Numbers that look random and are the same in every run (xorshift).
    struct Random(u64);

    impl Random {
        fn below(&mut self, limit: u64) -> u64 {
            self.0 ^= self.0 << 13;
            self.0 ^= self.0 >> 7;
            self.0 ^= self.0 << 17;
            self.0 % limit
        }
    }

    impl Generated {
        fn new(seed: u64) -> Self {
            let mut random = Random(seed.wrapping_mul(0x9E37_79B9_7F4A_7C15));
            let ppm = i128::from(random.below(1401)) - 700;
            let of_the_card = |frames: u64| {
                i128::from(frames) * SECOND * 1_000_000 / (48_000 * (1_000_000 + ppm))
            };
            let mut kinds = [KINDS, KINDS].concat();
            let mut session = Self {
                audio: lasting(0, 0),
                stretches: Vec::new(),
            };
            while !kinds.is_empty() {
                let frames = 48_000 + random.below(600 * 48_000);
                session.add(frames, of_the_card(frames), false);
                let kind = random.below(kinds.len() as u64) as usize;
                let (cause, exact, by_the_machine) = kinds.swap_remove(kind);
                // From a millisecond to about three hours, and the short ones
                // as often as the long ones.
                let most = 48 << random.below(24);
                let frames = 48 + random.below(most);
                session.audio.gaps.push(Gap {
                    offset: session.audio.frames,
                    frames,
                    cause,
                    exact,
                });
                // The writer rounds a time down to whole frames.
                let rest = i128::from(random.below(20_000));
                let nanoseconds = if by_the_machine {
                    i128::from(frames) * SECOND / 48_000 + rest
                } else {
                    of_the_card(frames)
                };
                session.add(frames, nanoseconds, true);
            }
            session.add(48_000, of_the_card(48_000), false);
            // The log has the gaps in the order in which they were found, and
            // the last one can cover others that it has already.
            session.audio.gaps.reverse();
            let all = session.audio.gaps[0];
            session.audio.gaps.push(all);
            session.audio.ended_at = Some(session.at(session.length()));
            session
        }

        fn add(&mut self, frames: u64, nanoseconds: i128, silent: bool) {
            let (start, first) = (self.length(), self.audio.frames);
            self.audio.frames += frames;
            self.stretches.push(Stretch {
                nanoseconds: [start, start + nanoseconds],
                frames: [first, first + frames],
                silent,
            });
        }

        fn length(&self) -> i128 {
            self.stretches.last().map_or(0, |last| last.nanoseconds[1])
        }

        fn at(&self, nanoseconds: i128) -> Timestamp {
            Timestamp::from_nanosecond(self.audio.started_at.as_nanosecond() + nanoseconds).unwrap()
        }

        /// The offsets that markers get at these times.
        fn frames_at(&self, times: &[i128]) -> Vec<Option<u64>> {
            let timeline = Timeline::new(&self.audio);
            times
                .iter()
                .map(|time| timeline.frame_at(self.at(*time)))
                .collect()
        }
    }

    /// More than a frame for the rounding of each gap whose length is a
    /// time.
    const ROUNDING: u64 = 14;

    const SESSIONS: Range<u64> = 1..200;

    #[test]
    fn a_marker_is_never_before_one_with_an_earlier_time() {
        for seed in SESSIONS {
            let session = Generated::new(seed);
            let frame = SECOND / 48_000;
            let mut times: Vec<i128> = session
                .stretches
                .iter()
                .flat_map(|stretch| stretch.nanoseconds)
                .flat_map(|edge| (-32..=32).map(move |step| edge + step * frame / 2))
                .chain((0..=1000).map(|part| session.length() * part / 1000))
                .filter(|time| (0..=session.length()).contains(time))
                .collect();
            times.sort_unstable();
            let frames = session.frames_at(&times);
            assert!(frames.iter().all(Option::is_some), "in session {seed}");
            assert!(frames.is_sorted(), "in session {seed}");
            let ends = [frames[0], frames[frames.len() - 1]];
            assert_eq!(ends, [Some(0), Some(session.audio.frames)]);
        }
    }

    #[test]
    fn a_marker_in_a_gap_lands_in_that_gap() {
        for seed in SESSIONS {
            let session = Generated::new(seed);
            let gaps = session.stretches.iter().filter(|stretch| stretch.silent);
            for gap in gaps {
                let margin = i128::from(ROUNDING) * SECOND / 48_000;
                let [start, end] = gap.nanoseconds;
                let times = [start + margin, (start + end) / 2, end - margin];
                let [first, last] = gap.frames;
                let inside = session
                    .frames_at(&times)
                    .iter()
                    .all(|frame| frame.is_some_and(|frame| (first..last).contains(&frame)));
                assert!(inside, "in session {seed} at the gap {:?}", gap.frames);
            }
        }
    }

    #[test]
    fn a_marker_is_at_the_frame_that_was_played_at_its_time() {
        for seed in SESSIONS {
            let session = Generated::new(seed);
            let error = session
                .stretches
                .iter()
                .flat_map(|stretch| {
                    [0, 1].map(|end| (stretch.nanoseconds[end], stretch.frames[end]))
                })
                .map(|(time, frame)| session.frames_at(&[time])[0].unwrap().abs_diff(frame))
                .max();
            assert!(
                error <= Some(ROUNDING),
                "{error:?} frames in session {seed}"
            );
        }
    }
}
