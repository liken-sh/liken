//! How a program knows that audio is missing.
//!
//! PipeWire gives each cycle of its graph a clock reading, and hands the
//! program one block of audio in each cycle. The detector compares the
//! reading of each block with the reading of the block before it. Audio
//! can go missing in three ways, and each one shows in a different part
//! of the reading:
//!
//! - The position moves further than the audio that arrived, or PipeWire
//!   marks a discontinuity.
//! - The total overrun time grows. The ALSA driver moves the position
//!   forward by one cycle after an overrun, however much the sound card
//!   dropped (`alsa_recover` in spa/plugins/alsa/alsa-pcm.c), so the
//!   position alone would hide that loss.
//! - Blocks stop arriving, and the position stands still until they
//!   return. Only the time of the cycle shows how long that took.
//!
//! The position and the time measure the same thing with two clocks. So
//! the detector also keeps the difference between them for the whole
//! session, and a loss that no other sign explains shows up there.

/// Why audio is missing.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum Cause {
    /// PipeWire's clock jumped, or PipeWire marked a discontinuity.
    ClockJumped,
    /// The sound card's buffer filled before PipeWire read it.
    Overrun,
    /// The program was so slow that the [ring](crate::ring) filled.
    Behind,
    /// The interface delivered no audio, as when it's switched off, or
    /// the program lost its link to it.
    SignalLost,
    /// The connection to PipeWire ended.
    ConnectionLost,
    /// Another clock took over PipeWire's graph, or the graph changed its
    /// sample rate.
    ClockChanged,
}

/// What the program reads from PipeWire's `spa_io_clock` in one cycle.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Reading {
    pub clock_id: u32,
    /// PipeWire set `SPA_IO_CLOCK_FLAG_DISCONT`.
    pub discontinuity: bool,
    /// The driver's position at the start of the cycle, and the length
    /// of the cycle, in samples at `rate`.
    pub position: u64,
    pub duration: u64,
    pub rate: u32,
    /// The start of the cycle on `CLOCK_MONOTONIC`, in nanoseconds.
    pub nanoseconds: u64,
    /// The driver's estimate of all the audio it has lost to overruns,
    /// in samples at `rate`.
    pub overrun: u64,
}

impl Reading {
    /// The reading of the cycle before. An asynchronous node gets the audio that a node other
    /// than the driver had in that one.
    pub fn one_cycle_before(self) -> Self {
        let nanoseconds = self.duration * 1_000_000_000 / u64::from(self.rate.max(1));
        Self {
            position: self.position.wrapping_sub(self.duration),
            nanoseconds: self.nanoseconds.saturating_sub(nanoseconds),
            ..self
        }
    }
}

/// One block of audio as it came from PipeWire, without the samples.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Arrival {
    /// Each connection to PipeWire and each stream has its own number.
    /// Positions from two connections, two streams, or two clocks have
    /// no relation to each other.
    pub connection: u32,
    pub stream: u32,
    /// The number that PipeWire's daemon chose when it started. It says
    /// whether another process reads the clock of the same daemon.
    pub cookie: u32,
    /// Why the time since the previous stream has no audio.
    pub reopened: Cause,
    pub reading: Reading,
    pub frames: u32,
    /// The frames that arrived before this block and didn't fit in the
    /// ring.
    pub dropped: u64,
}

impl Arrival {
    /// Whether both blocks have the reading of the same cycle.
    fn has_reading_of(&self, other: &Self) -> bool {
        self.has_clock_of(other)
            && self.reading.position == other.reading.position
            && self.reading.nanoseconds == other.reading.nanoseconds
    }

    fn has_clock_of(&self, other: &Self) -> bool {
        (self.connection, self.stream, self.reading.clock_id)
            == (other.connection, other.stream, other.reading.clock_id)
    }

    fn next_position(&self) -> u64 {
        self.reading.position + self.reading.duration
    }

    /// The length of the block's own cycle, in samples of the driver, for a
    /// block whose reading can be the one of the next cycle.
    ///
    /// The driver moves the position by the length of the cycle that ended,
    /// and then writes the length of the new one (`update_time` in
    /// spa/plugins/alsa/alsa-pcm.c). So when the quantum changes, the length
    /// in a late reading isn't the one of the block. The block itself has
    /// one frame for each sample of its cycle, unless PipeWire resamples.
    /// Then only the reading's own length is left to go by.
    fn cycle(&self, sample_rate: u32) -> u64 {
        if self.reading.rate == sample_rate {
            u64::from(self.frames)
        } else {
            self.reading.duration
        }
    }

    /// Whether the position is one cycle further than `expected`, as in a
    /// late reading. `previous` is the length of the cycle before this
    /// block.
    ///
    /// When PipeWire resamples, nothing says whether the quantum changed
    /// before this block or after it, so its cycle can have either length. A
    /// wrong guess only makes the blocks wait. They move back only when two
    /// of them have the same reading, and a cycle that is really missing
    /// never causes that.
    fn skips_one_cycle(&self, expected: u64, previous: u64, sample_rate: u32) -> bool {
        let jump = self.reading.position.checked_sub(expected);
        jump == Some(self.cycle(sample_rate))
            || (self.reading.rate != sample_rate && jump == Some(previous))
    }
}

/// Gives each block the reading of its own cycle, when all of them have the
/// reading of the next one. `first_cycle` is the length of the first block's
/// cycle, in samples of the driver.
fn move_back_one_cycle(late: &mut [&mut Arrival], first_cycle: u64) {
    let Some(first) = late.first() else { return };
    let next = first.reading;
    // When the quantum changes, the driver can wait for the length of either
    // cycle before it starts the new one. The new length can make this time
    // too early, and the next reading makes up for that. It can also make it
    // too late, by less than the two cycles that the detector tolerates.
    let elapsed = next.duration * 1_000_000_000 / u64::from(next.rate);
    let mut own = Reading {
        position: next.position.saturating_sub(first_cycle),
        duration: first_cycle,
        nanoseconds: next.nanoseconds.saturating_sub(elapsed),
        ..next
    };
    for arrival in late {
        own = std::mem::replace(&mut arrival.reading, own);
    }
}

/// How many blocks can wait until it's clear whether their readings are
/// late.
const MOST_WAITING: usize = 16;

/// Corrects the readings that were taken one cycle late.
///
/// The driver and the program run on different threads. When the program
/// wakes late, the driver may have started the next cycle already, and the
/// program then finds the reading of that one. The reading jumps by one
/// cycle, exactly as if a cycle were missing. The difference shows at the
/// first block that is on time again: its reading is the same as the one
/// before it. So blocks after such a jump wait until that happens, or until
/// there are [`MOST_WAITING`] of them.
#[derive(Debug, Default)]
pub struct Readings {
    /// The last block that doesn't wait anymore.
    last: Option<Arrival>,
}

impl Readings {
    /// Notes a block that doesn't wait anymore.
    pub fn pass(&mut self, arrival: &Arrival) {
        self.last = Some(*arrival);
    }

    /// Takes the blocks that wait, and the one that arrived after them.
    /// Returns whether the waiting ones are final now. The new one waits in
    /// any case, because its own reading can be late. `sample_rate` is the
    /// one of the blocks.
    pub fn settle<'a>(
        &self,
        waiting: impl Iterator<Item = &'a mut Arrival>,
        next: &Arrival,
        sample_rate: u32,
    ) -> bool {
        let mut waiting: Vec<&mut Arrival> = waiting.collect();
        let (Some(first), Some(newest)) = (
            waiting.first().map(|arrival| **arrival),
            waiting.last().map(|arrival| **arrival),
        ) else {
            return true;
        };
        // Without a block before them on the same clock, there is nothing
        // to jump from, and only the equal readings can tell.
        let last = self.last.filter(|last| last.has_clock_of(&first));
        let jumped = last.is_none_or(|last| {
            first.skips_one_cycle(last.next_position(), last.reading.duration, sample_rate)
                && first.dropped == 0
                && !first.reading.discontinuity
        });
        if jumped && newest.has_reading_of(next) {
            let first_cycle = last.map_or(first.cycle(sample_rate), |last| {
                first.reading.position - last.next_position()
            });
            move_back_one_cycle(&mut waiting, first_cycle);
        } else if jumped
            && last.is_some()
            && waiting.len() < MOST_WAITING
            && newest.has_clock_of(next)
            && next.reading.position == newest.next_position()
        {
            return false;
        }
        true
    }
}

/// Audio that is missing before a block.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Loss {
    pub cause: Cause,
    pub frames: u64,
    pub exact: bool,
}

pub const SECOND: i128 = 1_000_000_000;

/// How far the time can run ahead of the audio before the detector
/// believes that audio is missing, in nanoseconds. A cycle starts late
/// when the driver's thread wakes late, and the next cycle makes up for
/// that, so a short lead means nothing. A lead of less than two cycles
/// means nothing either, when that's longer.
pub const TOLERANCE: i128 = SECOND / 10;

/// How much faster one clock may run than the other, in parts per
/// million. The sound card's crystal sets the pace of the audio, and the
/// time is Linux's monotonic clock. NTP changes the speed of that clock by
/// up to 500 ppm (`MAXFREQ` in Linux's kernel/time/ntp.c). The crystals of
/// the sound card and of the machine each add their own error, which is
/// under 150 ppm for a common one.
///
/// The detector forgives a lead at this rate. Without that, a clock that
/// is off by 100 ppm would add a gap of 100 ms every 17 minutes to a
/// recording that misses nothing. The price is that losses under
/// `TOLERANCE` that add up to less than this, about 3 seconds in an hour,
/// look like drift. They would also have to leave no other sign.
///
/// After a jump of the position, the drift of the whole jump arrives at once.
/// So a loss during the jump that leaves no other sign can be longer than
/// `TOLERANCE` by this rate, about 1.4 seconds for half an hour, and still
/// look like drift.
///
/// The offsets of the markers use the same limit. A session whose real
/// rate is further from the nominal one had its clock changed.
pub const DRIFT_PPM: i128 = 800;

/// How far the two clocks can drift apart in a time.
fn drift(nanoseconds: i128) -> i128 {
    nanoseconds * DRIFT_PPM / 1_000_000
}

#[derive(Debug)]
struct Previous {
    connection: u32,
    stream: u32,
    clock_id: u32,
    next_position: u64,
    end_nanoseconds: i128,
    overrun: u64,
}

/// Compares each block with the one before it.
#[derive(Debug, Default)]
pub struct Detector {
    previous: Option<Previous>,
    /// How far the time has run ahead of the audio and the losses that
    /// were counted, in nanoseconds.
    lead: i128,
}

impl Detector {
    /// Returns the audio that is missing between the last block and this
    /// one, in frames at `sample_rate`. The first block has nothing
    /// before it to compare with.
    pub fn observe(&mut self, arrival: &Arrival, sample_rate: u32) -> Vec<Loss> {
        let reading = &arrival.reading;
        let same_rate = reading.rate == sample_rate;
        let block_nanoseconds = i128::from(arrival.frames) * SECOND / i128::from(sample_rate);
        let next = Previous {
            connection: arrival.connection,
            stream: arrival.stream,
            clock_id: reading.clock_id,
            // When PipeWire resamples, the frames that arrive don't
            // match the driver's samples one for one.
            next_position: reading.position
                + if same_rate {
                    u64::from(arrival.frames)
                } else {
                    reading.duration
                },
            end_nanoseconds: i128::from(reading.nanoseconds) + block_nanoseconds,
            overrun: reading.overrun,
        };
        let Some(previous) = self.previous.replace(next) else {
            return Vec::new();
        };

        let tolerance =
            TOLERANCE.max(2 * i128::from(reading.duration) * SECOND / i128::from(reading.rate));
        // The time can also fall behind the audio, by the lateness of the
        // cycle that the count began with. Further than that, it says
        // nothing, and must not hide the next loss.
        self.lead = (self.lead + i128::from(reading.nanoseconds) - previous.end_nanoseconds)
            .max(-tolerance);
        let mut losses = Losses {
            lead: &mut self.lead,
            sample_rate: i128::from(sample_rate),
            found: Vec::new(),
        };

        let new_clock = if arrival.connection != previous.connection {
            Some(Cause::ConnectionLost)
        } else if arrival.stream != previous.stream {
            Some(arrival.reopened)
        } else if reading.clock_id != previous.clock_id {
            Some(Cause::ClockChanged)
        } else {
            None
        };
        if let Some(cause) = new_clock {
            losses.add_lead(cause);
            return losses.found;
        }

        let jump = (i128::from(reading.position) - i128::from(previous.next_position))
            * i128::from(sample_rate)
            / i128::from(reading.rate);
        let dropped = i128::from(arrival.dropped);
        let overran = reading.overrun > previous.overrun;

        // A position that went backward, or further than the time that
        // passed, says nothing about how much audio is missing. Believing
        // it could add hours of silence. The sound card can run faster than
        // the time, by the drift of all the time that passed.
        let possible = losses.frames(*losses.lead + tolerance + drift(*losses.lead).max(0));
        if reading.discontinuity || jump < 0 || jump > possible {
            let missing = losses.frames(*losses.lead).max(0);
            losses.add(Cause::Behind, dropped.min(missing), false);
            losses.add_lead(if overran {
                Cause::Overrun
            } else {
                Cause::ClockJumped
            });
            return losses.found;
        }

        // One missing cycle looks like a reading that is one cycle late.
        // [`Readings`] corrects those, unless too many come in a row. The
        // length is exact only without resampling, and a late reading has
        // then jumped by the length of its block.
        let one_cycle = jump == i128::from(arrival.frames);
        let dropped = dropped.min(jump);
        losses.add(Cause::Behind, dropped, same_rate);
        losses.add(
            Cause::ClockJumped,
            jump - dropped,
            same_rate && !(one_cycle && dropped == 0),
        );
        // The clocks also drift apart during a jump, which can be hours long
        // when the disk stalls and the ring drops the audio.
        let jump_nanoseconds = jump * SECOND / i128::from(sample_rate);
        // The driver's own estimate leaves out the audio that the card's
        // buffer still had when the driver threw it away, which can be
        // most of the loss.
        if overran {
            losses.add_lead(Cause::Overrun);
        } else if *losses.lead > tolerance + drift(jump_nanoseconds) {
            losses.add_lead(Cause::SignalLost);
        }

        let found = losses.found;
        let forgiven = drift(jump_nanoseconds + block_nanoseconds);
        self.lead -= self.lead.clamp(-forgiven, forgiven);
        found
    }
}

/// The losses before one block. Each one that is added explains a part of
/// the lead.
struct Losses<'a> {
    lead: &'a mut i128,
    sample_rate: i128,
    found: Vec<Loss>,
}

impl Losses<'_> {
    fn frames(&self, nanoseconds: i128) -> i128 {
        nanoseconds * self.sample_rate / SECOND
    }

    fn add(&mut self, cause: Cause, frames: i128, exact: bool) {
        if frames > 0 {
            *self.lead -= frames * SECOND / self.sample_rate;
            self.found.push(Loss {
                cause,
                frames: frames as u64,
                exact,
            });
        }
    }

    /// Adds a loss that is as long as the rest of the lead, even when
    /// that is nothing. The audio on the two sides of it isn't
    /// continuous, whatever the clocks say about the time between them.
    fn add_lead(&mut self, cause: Cause) {
        let frames = self.frames(*self.lead).max(0);
        *self.lead -= frames * SECOND / self.sample_rate;
        self.found.push(Loss {
            cause,
            frames: frames as u64,
            exact: false,
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const RATE: u32 = 48_000;
    const FRAMES: u32 = 1024;
    /// The position and the time of the second block, when nothing is
    /// missing.
    const NEXT: u64 = 1_000_000 + FRAMES as u64;
    const NEXT_NANOSECONDS: u64 = 5_000_000_000 + nanoseconds(FRAMES as u64);

    const fn nanoseconds(frames: u64) -> u64 {
        frames * 1_000_000_000 / RATE as u64
    }

    fn block(position: u64, nanoseconds: u64) -> Arrival {
        Arrival {
            connection: 1,
            stream: 1,
            cookie: 9,
            reopened: Cause::SignalLost,
            reading: Reading {
                clock_id: 40,
                discontinuity: false,
                position,
                duration: u64::from(FRAMES),
                rate: RATE,
                nanoseconds,
                overrun: 700,
            },
            frames: FRAMES,
            dropped: 0,
        }
    }

    /// What the detector reports for `second` after a block that ends
    /// where `block(NEXT, NEXT_NANOSECONDS)` starts.
    fn after_a_first_block(second: Arrival) -> Vec<Loss> {
        let mut detector = Detector::default();
        assert_eq!(detector.observe(&block(1_000_000, 5_000_000_000), RATE), []);
        detector.observe(&second, RATE)
    }

    fn exact(cause: Cause, frames: u64) -> Loss {
        Loss {
            cause,
            frames,
            exact: true,
        }
    }

    fn estimated(cause: Cause, frames: u64) -> Loss {
        Loss {
            cause,
            frames,
            exact: false,
        }
    }

    #[test]
    fn blocks_in_sequence_lose_nothing() {
        assert_eq!(after_a_first_block(block(NEXT, NEXT_NANOSECONDS)), []);
    }

    #[test]
    fn jitter_in_the_time_of_a_cycle_is_not_a_loss() {
        for jitter in [-15_000_000, 15_000_000] {
            let at = NEXT_NANOSECONDS.strict_add_signed(jitter);
            assert_eq!(after_a_first_block(block(NEXT, at)), []);
        }
    }

    #[test]
    fn a_position_that_jumps_gives_an_exact_length() {
        let second = block(NEXT + 2048, NEXT_NANOSECONDS + nanoseconds(2048));
        assert_eq!(
            after_a_first_block(second),
            [exact(Cause::ClockJumped, 2048)]
        );
    }

    #[test]
    fn a_jump_as_long_as_the_block_is_an_estimate_when_the_quantum_changes_too() {
        // The block can have the reading of the shorter cycle after its own.
        let mut second = block(NEXT + 1024, NEXT_NANOSECONDS + nanoseconds(1024));
        second.reading.duration = 512;
        assert_eq!(
            after_a_first_block(second),
            [estimated(Cause::ClockJumped, 1024)]
        );
    }

    #[test]
    fn a_block_with_fewer_frames_than_its_cycle_shows_as_a_loss_before_the_next_one() {
        let mut detector = Detector::default();
        let mut short = block(1_000_000, 5_000_000_000);
        short.frames = 1000;
        detector.observe(&short, RATE);
        assert_eq!(
            detector.observe(&block(NEXT, NEXT_NANOSECONDS), RATE),
            [exact(Cause::ClockJumped, 24)]
        );
    }

    #[test]
    fn an_overrun_is_as_long_as_the_time_that_passed_and_not_as_the_estimate() {
        // The card's buffer of 32768 frames was full 100 frames ago. The
        // driver throws all of it away, and counts the 100 frames, a cycle,
        // and its start delay.
        let lost = 32_768 + 100;
        let mut second = block(NEXT, NEXT_NANOSECONDS + nanoseconds(lost));
        second.reading.overrun += 1124;
        assert_eq!(
            after_a_first_block(second),
            [estimated(Cause::Overrun, lost)]
        );
    }

    #[test]
    fn an_overrun_that_took_no_time_is_still_a_gap() {
        let mut second = block(NEXT, NEXT_NANOSECONDS);
        second.reading.overrun = u64::MAX;
        assert_eq!(after_a_first_block(second), [estimated(Cause::Overrun, 0)]);
    }

    #[test]
    fn a_jump_and_an_overrun_in_one_cycle_are_two_losses() {
        let mut second = block(NEXT + 2048, NEXT_NANOSECONDS + nanoseconds(2548));
        second.reading.overrun += 300;
        assert_eq!(
            after_a_first_block(second),
            [
                exact(Cause::ClockJumped, 2048),
                estimated(Cause::Overrun, 500)
            ]
        );
    }

    /// Plays blocks whose position is always continuous. `late` gives the
    /// time that passes between one block and the next, beyond the length
    /// of the block. Returns the frames that were lost, by the detector's
    /// count and by the clock.
    fn play(blocks: u64, late: impl Fn(u64) -> i64) -> (u64, i64) {
        let mut detector = Detector::default();
        let (mut nanoseconds_now, mut lost) = (5_000_000_000_u64, 0);
        let start = nanoseconds_now;
        for index in 0..blocks {
            let arrival = block(index * u64::from(FRAMES), nanoseconds_now);
            let losses = detector.observe(&arrival, RATE);
            lost += losses.iter().map(|loss| loss.frames).sum::<u64>();
            if index + 1 < blocks {
                nanoseconds_now = (nanoseconds_now + nanoseconds(u64::from(FRAMES)))
                    .strict_add_signed(late(index));
            }
        }
        let played = nanoseconds((blocks - 1) * u64::from(FRAMES));
        let missing = (nanoseconds_now - start) as i64 - played as i64;
        (lost, missing * i64::from(RATE) / 1_000_000_000)
    }

    #[test]
    fn short_losses_are_counted_although_the_position_hides_each_of_them() {
        // A block lasts 21 ms. The first case loses 0.9 s after every
        // block, and the second one 30 ms after every 100 blocks.
        for (every, nanoseconds) in [(1, 900_000_000), (100, 30_000_000)] {
            let (counted, lost) = play(3000, |index| i64::from(index % every == 0) * nanoseconds);
            // The last loss can still be too short to believe, and a
            // part of the others looks like drift. The other frame is a
            // rounded one.
            let hidden = 1 + lost - counted as i64;
            let most = i64::from(RATE) / 10 + lost / 2;
            assert!(
                (0..=most).contains(&hidden),
                "lost {lost} frames in parts of {nanoseconds} ns, counted {counted}"
            );
        }
    }

    #[test]
    fn two_losses_that_the_position_hides_leave_no_gap_when_they_are_short() {
        let late = |index| match index {
            400 => 20_000_000,
            1337 => 30_000_000,
            _ => 0,
        };
        let (counted, lost) = play(2000, late);
        assert_eq!(counted, 0, "of {lost} lost frames");
    }

    #[test]
    fn four_hours_of_drift_between_the_clocks_is_not_a_loss() {
        let blocks = 4 * 3600 * u64::from(RATE) / u64::from(FRAMES);
        for ppm in [-700, -100, 100, 700] {
            let late = nanoseconds(u64::from(FRAMES)) as i64 * ppm / 1_000_000;
            let (counted, drift) = play(blocks, |_| late);
            assert_eq!(counted, 0, "after a drift of {drift} frames");
        }
    }

    #[test]
    fn a_loss_after_hours_of_drift_has_its_own_length() {
        let blocks = 3600 * u64::from(RATE) / u64::from(FRAMES);
        let drift = nanoseconds(u64::from(FRAMES)) as i64 / 10_000;
        for sign in [-1, 1] {
            let (counted, _) = play(blocks, |index| {
                sign * drift + i64::from(index == blocks - 10) * 500_000_000
            });
            assert!(
                counted.abs_diff(24_000) < 10,
                "lost 24000 frames, counted {counted}"
            );
        }
    }

    #[test]
    fn a_marked_discontinuity_takes_its_length_from_the_time() {
        let mut second = block(9, NEXT_NANOSECONDS + nanoseconds(4800));
        second.reading.discontinuity = true;
        assert_eq!(
            after_a_first_block(second),
            [estimated(Cause::ClockJumped, 4800)]
        );
    }

    #[test]
    fn a_marked_discontinuity_counts_when_no_time_passed() {
        let mut second = block(NEXT, NEXT_NANOSECONDS);
        second.reading.discontinuity = true;
        assert_eq!(
            after_a_first_block(second),
            [estimated(Cause::ClockJumped, 0)]
        );
    }

    #[test]
    fn a_discontinuity_during_an_overrun_is_one_loss() {
        let mut second = block(9, NEXT_NANOSECONDS + nanoseconds(4800));
        second.reading.discontinuity = true;
        second.reading.overrun += 800;
        assert_eq!(
            after_a_first_block(second),
            [estimated(Cause::Overrun, 4800)]
        );
    }

    #[test]
    fn a_position_that_cannot_be_right_takes_its_length_from_the_time() {
        for position in [NEXT - 1, NEXT + 100 * u64::from(RATE)] {
            let second = block(position, NEXT_NANOSECONDS + nanoseconds(4800));
            assert_eq!(
                after_a_first_block(second),
                [estimated(Cause::ClockJumped, 4800)]
            );
        }
    }

    #[test]
    fn a_position_that_stood_still_while_no_blocks_came_is_a_lost_signal() {
        let minute = 60 * u64::from(RATE);
        let second = block(NEXT, NEXT_NANOSECONDS + nanoseconds(minute));
        assert_eq!(
            after_a_first_block(second),
            [estimated(Cause::SignalLost, minute)]
        );
    }

    #[test]
    fn a_position_that_kept_counting_while_no_blocks_came_gives_an_exact_length() {
        let minute = 60 * u64::from(RATE);
        let second = block(NEXT + minute, NEXT_NANOSECONDS + nanoseconds(minute));
        assert_eq!(
            after_a_first_block(second),
            [exact(Cause::ClockJumped, minute)]
        );
    }

    #[test]
    fn the_drift_of_the_clocks_during_a_long_jump_is_not_a_loss() {
        // The disk stalled for 30 minutes, and the ring dropped the audio.
        let dropped = 1800 * u64::from(RATE);
        for ppm in [-700, -150, 150, 700] {
            let drift = nanoseconds(dropped) as i64 / 1_000_000 * ppm;
            let time = (NEXT_NANOSECONDS + nanoseconds(dropped)).strict_add_signed(drift);
            let mut second = block(NEXT + dropped, time);
            second.dropped = dropped;
            assert_eq!(
                after_a_first_block(second),
                [exact(Cause::Behind, dropped)],
                "with a drift of {ppm} ppm"
            );
        }
    }

    #[test]
    fn a_loss_after_a_long_jump_has_its_own_length() {
        let jump = 300 * u64::from(RATE);
        for drift in [-45_000_000, 45_000_000] {
            let mut detector = Detector::default();
            detector.observe(&block(1_000_000, 5_000_000_000), RATE);
            let time = (NEXT_NANOSECONDS + nanoseconds(jump)).strict_add_signed(drift);
            detector.observe(&block(NEXT + jump, time), RATE);
            let mut third = block(
                NEXT + jump + u64::from(FRAMES),
                time + nanoseconds(u64::from(FRAMES) + 9600),
            );
            third.reading.overrun += 1;
            let [loss] = detector.observe(&third, RATE)[..] else {
                panic!("want one loss");
            };
            assert!(
                loss.frames.abs_diff(9600) < 10,
                "lost 9600 frames, counted {} after a drift of {drift} ns",
                loss.frames
            );
        }
    }

    #[test]
    fn frames_that_the_ring_dropped_are_named_as_the_recorders_own_loss() {
        let mut second = block(NEXT + 3072, NEXT_NANOSECONDS + nanoseconds(3072));
        second.dropped = 2048;
        assert_eq!(
            after_a_first_block(second),
            [exact(Cause::Behind, 2048), exact(Cause::ClockJumped, 1024)]
        );
    }

    #[test]
    fn positions_are_never_compared_across_a_new_connection_stream_or_clock() {
        let later = NEXT_NANOSECONDS + nanoseconds(96_000);
        // The position that would look continuous, so a comparison would
        // report no loss.
        let new_connection = Arrival {
            connection: 2,
            stream: 2,
            ..block(NEXT, later)
        };
        let new_stream = Arrival {
            stream: 2,
            ..block(NEXT, later)
        };
        let new_rate = Arrival {
            reopened: Cause::ClockChanged,
            ..new_stream
        };
        let mut new_clock = block(NEXT, later);
        new_clock.reading.clock_id = 41;
        for (second, cause) in [
            (new_connection, Cause::ConnectionLost),
            (new_stream, Cause::SignalLost),
            (new_rate, Cause::ClockChanged),
            (new_clock, Cause::ClockChanged),
        ] {
            assert_eq!(after_a_first_block(second), [estimated(cause, 96_000)]);
        }
    }

    #[test]
    fn a_new_stream_that_starts_at_once_is_still_a_gap() {
        let second = Arrival {
            stream: 2,
            ..block(3, NEXT_NANOSECONDS - 1_000_000)
        };
        assert_eq!(
            after_a_first_block(second),
            [estimated(Cause::SignalLost, 0)]
        );
    }

    #[test]
    fn a_late_reading_at_another_rate_gets_the_length_of_the_cycle_before_it() {
        let at_96_khz = |position, duration, frames| {
            let mut arrival = block(position, 5_000_000_000 + nanoseconds(position / 2));
            arrival.reading.rate = 96_000;
            arrival.reading.duration = duration;
            arrival.frames = frames;
            arrival
        };
        let mut readings = Readings::default();
        readings.pass(&at_96_khz(0, 2048, 1024));
        // The quantum halves after this block, and its reading is already
        // the one of the shorter cycle.
        let mut late = at_96_khz(4096, 1024, 1024);
        let next = at_96_khz(4096, 1024, 512);
        assert!(readings.settle([&mut late].into_iter(), &next, RATE));
        assert_eq!((late.reading.position, late.reading.duration), (2048, 2048));
    }

    #[test]
    fn a_length_measured_by_a_clock_at_another_rate_is_converted_and_estimated() {
        let mut detector = Detector::default();
        let resampled = |position, nanoseconds| {
            let mut arrival = block(position, nanoseconds);
            arrival.reading.rate = 96_000;
            arrival.reading.duration = 2048;
            arrival
        };
        detector.observe(&resampled(0, 5_000_000_000), RATE);
        let second = resampled(2048 + 4096, NEXT_NANOSECONDS + nanoseconds(2048));
        assert_eq!(
            detector.observe(&second, RATE),
            [estimated(Cause::ClockJumped, 2048)]
        );
    }
}
