use std::fs;
use std::path::PathBuf;

use super::*;
use crate::archive;
use crate::clock::{self, Reading};
use crate::levels::Levels;
use crate::midi::ports::Wake;
use crate::overview::lock;
use crate::report::Report;
use crate::session::Session;
use crate::session::tests::EXAMPLE;
use crate::summary::Audio;
use crate::timeline::Timeline;
use crate::volume::limited::LimitedDisk;
use crate::wav::reader;

const RATE: u32 = 1000;
/// The frames of one block. At this rate it lasts a tenth of a second.
const BLOCK: u64 = 100;
const TRACKS: [&str; 2] = ["kick.wav", "vocal.wav"];

/// A recorder's process and the interface that it records. The interface
/// has its own time, in frames since the test started, and plays one
/// block after another.
struct Studio {
    directory: PathBuf,
    disk: LimitedDisk,
    writer: Writer<LimitedDisk>,
    /// What the wall clock adds to the interface's time, in frames.
    wall_offset: i64,
    played: u64,
    /// The frames that the sound card lost to overruns. The position of
    /// PipeWire's clock doesn't show them.
    overrun: u64,
    /// The frames that the interface played while it delivered nothing. The
    /// position of PipeWire's clock doesn't show them either.
    unplugged: u64,
    /// How much faster the interface plays than its nominal rate, in parts
    /// per million.
    drift_ppm: i64,
    connection: u32,
    process: u32,
}

impl Studio {
    fn new(directory: &tempfile::TempDir) -> Self {
        let disk = LimitedDisk::with_free(u64::MAX);
        Self {
            directory: directory.path().to_owned(),
            writer: Self::start_process(&disk, directory.path()),
            disk,
            wall_offset: 0,
            played: 0,
            overrun: 0,
            unplugged: 0,
            drift_ppm: 0,
            connection: 1,
            process: 1,
        }
    }

    fn start_process(disk: &LimitedDisk, directory: &std::path::Path) -> Writer<LimitedDisk> {
        let names = TRACKS.map(String::from);
        let outbox = Outbox::open(disk.clone(), directory, &names).unwrap();
        Writer::new(outbox, TRACKS.len())
            .unwrap()
            .logging_clock(true)
    }

    /// Kills the process and starts another one.
    fn restart(&mut self) {
        self.writer = Self::start_process(&self.disk, &self.directory);
        self.process += 1;
        self.connection += 1;
    }

    fn now(&self) -> Now {
        let start: Timestamp = "2026-12-21T19:15:00Z".parse().unwrap();
        let rate = i128::from(RATE) * i128::from(1_000_000 + self.drift_ppm);
        let passed = i128::from(self.played) * 1_000_000_000_000_000 / rate;
        let wall = start.as_nanosecond() + passed;
        Now {
            wall: later(
                Timestamp::from_nanosecond(wall).unwrap(),
                self.wall_offset.into(),
                RATE,
            ),
            monotonic: 1_000_000_000_000 + passed as u64,
        }
    }

    /// The interface plays, and nothing reaches the recorder.
    fn miss(&mut self, frames: u64) {
        self.played += frames;
    }

    /// The interface plays, and its own buffer overflows.
    fn overrun(&mut self, frames: u64) {
        self.played += frames;
        self.overrun += frames;
    }

    /// The interface delivers nothing for a time.
    fn unplug(&mut self, frames: u64) {
        self.played += frames;
        self.unplugged += frames;
    }

    /// The interface plays one block, and the recorder receives it. The
    /// samples of the block at frame 300 are 301 on the first track and
    /// -301 on the second.
    fn play(&mut self) {
        let value = (self.played + 1) as f32 / 8_388_608.0;
        let samples = [[value; BLOCK as usize], [-value; BLOCK as usize]].concat();
        let position = self.played - self.overrun - self.unplugged;
        self.played += BLOCK;
        let now = self.now();
        let arrival = Arrival {
            connection: self.connection,
            stream: 1,
            cookie: 9,
            reopened: clock::Cause::SignalLost,
            reading: Reading {
                clock_id: 7,
                discontinuity: false,
                position,
                duration: BLOCK,
                rate: RATE,
                nanoseconds: now.monotonic,
                overrun: self.overrun,
            },
            frames: BLOCK as u32,
            dropped: 0,
        };
        self.writer.accept(&arrival, RATE, &samples, now);
    }

    fn play_blocks(&mut self, blocks: u64) {
        for _ in 0..blocks {
            self.play();
        }
    }

    fn sync(&mut self) {
        self.writer.sync(self.now());
    }

    fn finish(&mut self) {
        self.writer.finish(0).unwrap();
    }

    fn state(&self, waiting: Option<(Reason, String)>) -> State {
        self.writer.state(waiting, self.writer.free_bytes())
    }

    fn gaps(&self) -> Vec<Gap> {
        self.writer.outbox.log().gaps().to_vec()
    }

    /// Checks that every track is a valid file in which each frame has
    /// the sample that was played at that time, or silence where the log
    /// has a gap.
    fn assert_files_match_the_log(&self) {
        let gaps = self.gaps();
        for (name, sign) in TRACKS.iter().zip([1, -1]) {
            let samples = reader::samples(&self.directory.join(name));
            assert_eq!(
                samples.len() as u64,
                self.writer.end,
                "the length of {name}"
            );
            let wrong = samples.iter().enumerate().find(|(frame, sample)| {
                let frame = *frame as u64;
                let silent = gaps
                    .iter()
                    .any(|gap| (gap.offset..gap.end()).contains(&frame));
                let played = sign * (frame / BLOCK * BLOCK + 1) as i32;
                **sample != if silent { 0 } else { played }
            });
            assert_eq!(wrong, None, "in {name} with the gaps {gaps:?}");
        }
    }
}

fn gap(offset: u64, frames: u64, cause: Cause, exact: bool) -> Gap {
    Gap {
        offset,
        frames,
        cause,
        exact,
    }
}

#[test]
fn an_unbroken_session_is_the_audio_that_was_played() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(3);
    studio.sync();
    studio.play_blocks(2);
    studio.finish();
    studio.assert_files_match_the_log();
    let state = studio.state(None);
    assert_eq!(
        (state.capturing, state.frames, state.gaps, state.sample_rate),
        (true, 500, 0, Some(RATE))
    );
    assert_eq!(
        state.started_at.unwrap().to_string(),
        "2026-12-21T19:15:00Z",
        "the time of the first frame, not of the first block's arrival"
    );
}

#[test]
fn a_lost_block_becomes_silence_of_the_same_length_on_every_track() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    studio.miss(200);
    studio.play_blocks(1);
    studio.finish();
    assert_eq!(studio.gaps(), [gap(200, 200, Cause::ClockJumped, true)]);
    studio.assert_files_match_the_log();
}

#[test]
fn losses_of_two_kinds_before_one_block_are_logged_one_after_the_other() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(1);
    studio.miss(200);
    studio.overrun(50);
    studio.play_blocks(1);
    studio.finish();
    assert_eq!(
        studio.gaps(),
        [
            gap(100, 200, Cause::ClockJumped, true),
            gap(300, 50, Cause::Overrun, false)
        ]
    );
    let state = studio.state(None);
    assert_eq!((state.gaps, state.gap_frames, state.frames), (2, 250, 450));
}

/// The clock counts the frames of a jump and not those of an overrun, and the
/// files have both.
#[test]
fn the_state_says_which_frame_belongs_to_the_clock() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    assert_eq!(studio.state(None).clock, None);
    studio.play_blocks(1);
    let first = studio.state(None).clock.unwrap();
    assert_eq!((first.id, first.cookie, first.frame), (7, 9, 100));
    studio.miss(200);
    studio.play_blocks(1);
    let after_a_jump = studio.state(None).clock.unwrap();
    assert_eq!(
        after_a_jump.frame - after_a_jump.position,
        first.frame - first.position
    );
    studio.overrun(50);
    studio.play_blocks(1);
    let after_an_overrun = studio.state(None).clock.unwrap();
    assert_eq!(
        after_an_overrun.frame - after_an_overrun.position,
        first.frame - first.position + 50
    );
}

#[test]
fn a_replacement_continues_the_files_after_the_time_that_nothing_recorded() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(3);
    studio.sync();
    // The kill comes after a block that was written and not synced.
    studio.play_blocks(1);
    studio.miss(600);
    studio.restart();
    studio.play_blocks(2);
    studio.finish();
    assert_eq!(
        studio.gaps(),
        [gap(400, 600, Cause::RecorderStopped, false)]
    );
    studio.assert_files_match_the_log();
}

#[test]
fn a_replacement_that_receives_no_audio_changes_nothing_for_the_next_one() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(3);
    studio.sync();
    studio.miss(200);
    studio.restart();
    studio.finish();
    studio.miss(400);
    studio.restart();
    studio.play_blocks(1);
    studio.finish();
    assert_eq!(
        studio.gaps(),
        [gap(300, 600, Cause::RecorderStopped, false)]
    );
    studio.assert_files_match_the_log();
}

#[test]
fn a_long_outage_takes_no_space() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(1);
    // This is 259 MB on each track at this rate.
    let outage = 24 * 3600 * u64::from(RATE);
    studio.miss(outage);
    studio.restart();
    studio.play_blocks(1);
    studio.finish();
    assert_eq!(
        studio.gaps(),
        [gap(100, outage, Cause::RecorderStopped, false)]
    );
    let file = std::fs::metadata(directory.path().join("kick.wav")).unwrap();
    let used = std::os::unix::fs::MetadataExt::blocks(&file) * 512;
    assert!(
        file.len() > 250_000_000 && used < 1024 * 1024,
        "{used} bytes used"
    );
}

#[test]
fn a_clock_that_moved_backward_counts_as_no_time() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    studio.sync();
    studio.wall_offset = -3_600_000;
    studio.restart();
    studio.play_blocks(1);
    studio.finish();
    assert_eq!(studio.gaps(), [gap(200, 0, Cause::RecorderStopped, false)]);
    studio.assert_files_match_the_log();
}

#[test]
fn a_full_outbox_keeps_what_it_saved_and_resumes_after_a_gap() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(4);
    studio.sync();
    // The space runs out in the middle of the second track's block.
    studio.disk.free.set(BLOCK * SAMPLE_BYTES + 10);
    studio.play_blocks(1);
    let state = studio.state(None);
    assert_eq!(
        (state.capturing, state.reason),
        (false, Some(Reason::OutboxFull))
    );
    assert_eq!((state.gaps, state.gap_frames, state.frames), (1, 100, 500));
    let message = state.message.unwrap();
    assert!(
        message.contains("0 bytes free") && message.contains("60000"),
        "got {message}"
    );

    // A little space isn't enough to resume.
    studio.disk.free.set(10_000);
    studio.play_blocks(30);
    assert_eq!(studio.state(None).reason, Some(Reason::OutboxFull));
    for name in TRACKS {
        let samples = reader::samples(&directory.path().join(name));
        assert_eq!(samples.len(), 400, "{name} keeps the saved audio");
    }

    studio.disk.free.set(1_000_000);
    studio.play_blocks(20);
    assert_eq!(studio.state(None).reason, None);
    studio.finish();
    studio.assert_files_match_the_log();
    let gaps = studio.gaps();
    assert_eq!((gaps.len(), gaps[0].offset), (1, 400));
    assert_eq!((gaps[0].cause, gaps[0].exact), (Cause::OutboxFull, true));
}

#[test]
fn a_session_that_ends_while_the_outbox_is_full_logs_what_it_lost() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    studio.disk.free.set(0);
    studio.play_blocks(3);
    // Enough for the log, and not enough to resume.
    studio.disk.free.set(1000);
    studio.finish();
    assert_eq!(studio.gaps(), [gap(200, 300, Cause::OutboxFull, true)]);
    studio.assert_files_match_the_log();
}

#[test]
fn audio_that_a_failed_sync_lost_becomes_a_gap_at_its_own_offset() {
    for (errno, cause, fails_at_begin) in [
        (rustix::io::Errno::NOSPC, Cause::OutboxFull, false),
        (rustix::io::Errno::NOSPC, Cause::OutboxFull, true),
        (rustix::io::Errno::IO, Cause::OutboxFailed, false),
    ] {
        let directory = tempfile::tempdir().unwrap();
        let mut studio = Studio::new(&directory);
        studio.disk.fails_at_begin.set(fails_at_begin);
        studio.play_blocks(2);
        studio.sync();
        studio.miss(100);
        studio.play_blocks(3);
        studio.disk.sync_error.set(Some(errno.raw_os_error()));
        studio.sync();
        assert!(!studio.state(None).capturing);
        studio.disk.sync_error.set(None);
        studio.play_blocks(20);
        studio.finish();
        studio.assert_files_match_the_log();
        let lost: Vec<(u64, Cause)> = studio.gaps().iter().map(|g| (g.offset, g.cause)).collect();
        assert_eq!(lost, [(200, Cause::ClockJumped), (300, cause)]);
    }
}

#[test]
fn a_moment_in_which_many_tracks_fail_costs_no_more_than_one_track() {
    const MANY: usize = 18;
    for failing in [1, MANY as u32] {
        let directory = tempfile::tempdir().unwrap();
        let disk = LimitedDisk::with_free(u64::MAX);
        let names: Vec<String> = (0..MANY).map(|track| format!("{track}.wav")).collect();
        let outbox = Outbox::open(disk.clone(), directory.path(), &names).unwrap();
        let mut writer = Writer::new(outbox, MANY).unwrap();
        let start: Timestamp = "2026-12-21T19:15:00Z".parse().unwrap();
        // A sync comes after each second. The tracks fail in the tenth.
        for block in 1..=600 {
            let frames = block * BLOCK;
            let now = Now {
                wall: later(start, frames.into(), RATE),
                monotonic: 1_000_000_000_000 + frames * 1_000_000,
            };
            let arrival = Arrival {
                connection: 1,
                stream: 1,
                cookie: 9,
                reopened: clock::Cause::SignalLost,
                reading: Reading {
                    clock_id: 7,
                    discontinuity: false,
                    position: frames - BLOCK,
                    duration: BLOCK,
                    rate: RATE,
                    nanoseconds: now.monotonic,
                    overrun: 0,
                },
                frames: BLOCK as u32,
                dropped: 0,
            };
            writer.accept(&arrival, RATE, &[0.5; MANY * BLOCK as usize], now);
            if block == 100 {
                disk.burst.set(failing);
            }
            if block % 10 == 0 {
                writer.sync(now);
            }
        }
        writer.finish(0).unwrap();
        // The second since the last sync, and the blocks until the recorder
        // tries again.
        let lost = gap(9000, 1900, Cause::OutboxFailed, true);
        assert_eq!(writer.outbox.log().gaps(), [lost], "{failing} fail");
    }
}

#[test]
fn audio_before_a_session_could_start_is_not_a_gap() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.disk.free.set(20);
    studio.play_blocks(3);
    let state = studio.state(None);
    assert_eq!(
        (state.reason, state.frames, state.gaps),
        (Some(Reason::OutboxFull), 0, 0)
    );
    studio.disk.free.set(u64::MAX / 2);
    studio.play_blocks(20);
    studio.finish();
    let state = studio.state(None);
    assert_eq!((state.capturing, state.gaps), (true, 0));
    assert!(state.frames >= 900, "got {} frames", state.frames);
}

#[test]
fn frames_that_the_ring_dropped_at_the_very_end_are_a_gap() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(1);
    studio.writer.finish(150).unwrap();
    assert_eq!(studio.gaps(), [gap(100, 150, Cause::RecorderBehind, true)]);
    studio.assert_files_match_the_log();
}

#[test]
fn a_reason_from_pipewire_shows_only_while_the_outbox_works() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    let waiting = || Some((Reason::SignalLost, "quiet".to_string()));
    assert_eq!(studio.state(waiting()).reason, Some(Reason::SignalLost));
    studio.play_blocks(1);
    studio.disk.free.set(0);
    studio.play_blocks(1);
    assert_eq!(studio.state(waiting()).reason, Some(Reason::OutboxFull));
}

#[test]
fn audio_at_another_rate_is_refused_and_leaves_a_gap_of_its_length() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    // The graph runs at twice the rate, so a block has twice the frames.
    let position = studio.played;
    studio.miss(BLOCK);
    let now = studio.now();
    let arrival = Arrival {
        connection: 1,
        stream: 1,
        cookie: 9,
        reopened: clock::Cause::SignalLost,
        reading: Reading {
            clock_id: 7,
            discontinuity: false,
            position,
            duration: 2 * BLOCK,
            rate: 2 * RATE,
            nanoseconds: now.monotonic,
            overrun: 0,
        },
        frames: 2 * BLOCK as u32,
        dropped: 0,
    };
    let samples = vec![0.1; 4 * BLOCK as usize];
    studio.writer.accept(&arrival, 2 * RATE, &samples, now);
    studio.finish();
    assert_eq!(studio.gaps(), [gap(200, 100, Cause::ClockChanged, false)]);
    assert_eq!(studio.writer.end, 300);
    studio.assert_files_match_the_log();
}

#[test]
fn a_session_with_a_missing_track_is_refused_by_its_name() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(5);
    studio.sync();
    let vocal = directory.path().join("vocal.wav");
    std::fs::remove_file(&vocal).unwrap();
    let names = TRACKS.map(String::from);
    let error = Outbox::open(crate::volume::Disk, directory.path(), &names)
        .err()
        .unwrap();
    assert!(error.to_string().contains("vocal.wav"), "got {error}");
    assert!(!vocal.exists());
}

#[test]
fn a_loss_in_a_full_outbox_at_the_end_is_in_the_log_that_the_archive_reads() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    studio.sync();
    studio.disk.free.set(0);
    studio.play_blocks(300);
    studio.finish();
    let names = TRACKS.map(String::from);
    let outbox = Outbox::open(crate::volume::Disk, directory.path(), &names).unwrap();
    assert_eq!(
        (outbox.frames(), outbox.log().gaps()),
        (30_200, &[gap(200, 30_000, Cause::OutboxFull, true)][..])
    );
}

#[test]
fn silence_before_a_recorder_ends_is_counted_by_the_next_one() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    studio.sync();
    studio.play_blocks(3);
    let errno = rustix::io::Errno::IO.raw_os_error();
    studio.disk.sync_error.set(Some(errno));
    studio.sync();
    studio.disk.sync_error.set(None);
    // The mixer is off for 600 seconds, and then the recorder is replaced.
    studio.miss(600_000);
    studio.finish();
    studio.miss(100);
    studio.restart();
    studio.play_blocks(1);
    assert_eq!(studio.writer.end, studio.played);
}

#[test]
fn any_number_of_losses_in_a_full_outbox_fits_in_the_log() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    studio.sync();
    studio.disk.free.set(0);
    for _ in 0..2000 {
        studio.miss(50);
        studio.play_blocks(1);
    }
    studio.finish();
    let gaps = studio.gaps();
    assert_eq!(gaps.iter().map(|gap| gap.frames).sum::<u64>(), 300_000);
    assert_eq!(
        gaps.last().map(|gap| (gap.end(), gap.exact)),
        Some((300_200, false))
    );
    // The first ones have their own lines.
    assert_eq!(
        gaps[..2],
        [
            gap(200, 50, Cause::ClockJumped, true),
            gap(250, 100, Cause::OutboxFull, true)
        ]
    );
}

#[test]
fn a_log_with_space_for_one_line_gets_one_gap_that_covers_the_rest() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    studio.sync();
    studio.disk.free.set(0);
    // Losses that were logged while the outbox had no space for audio.
    let line = gap(0, 0, Cause::Overrun, true);
    while studio.writer.outbox.log_gaps(&[line]).is_ok() {}
    for _ in 0..3 {
        studio.miss(50);
        studio.play_blocks(1);
    }
    studio.finish();
    let last = *studio.gaps().last().unwrap();
    assert_eq!(last, gap(200, 450, Cause::OutboxFull, false));
    studio.assert_files_match_the_log();
}

/// Archives the session, and counts the silent frames of the first track in
/// the archive. No sample of the test's audio is silent.
fn archive(studio: &Studio) -> (Report, u64) {
    let mut session = Session::parse(EXAMPLE).unwrap();
    session.uid = studio
        .directory
        .file_name()
        .unwrap()
        .to_str()
        .unwrap()
        .into();
    session
        .tracks
        .retain(|track| TRACKS.contains(&track.file_name().as_str()));
    let root = tempfile::tempdir().unwrap();
    let report = archive::run(&session, studio.directory.parent().unwrap(), root.path());
    let kick = reader::samples(&root.path().join(&session.directory).join("kick.wav"));
    let silent = kick.iter().filter(|sample| **sample == 0).count();
    (report, silent as u64)
}

#[test]
fn audio_that_the_last_sync_lost_is_a_gap_in_the_archive() {
    // The log can still be written in the first case. In the second one,
    // only the position that was saved before the audio says how long the
    // files should be.
    let cases: [&[&str]; 2] = [&[".wav"], &[".wav", ".jsonl"]];
    for failing in cases {
        let directory = tempfile::tempdir().unwrap();
        let mut studio = Studio::new(&directory);
        studio.play_blocks(3);
        studio.sync();
        studio.play_blocks(2);
        let errno = rustix::io::Errno::IO.raw_os_error();
        studio.disk.sync_error.set(Some(errno));
        studio.disk.sync_error_in.set(Some(failing));
        let error = studio.writer.finish(0).unwrap_err();
        assert_eq!(error.raw_os_error(), Some(errno));
        let state = studio.state(None);
        assert_eq!((state.frames, state.gap_frames), (500, 200));
        let (report, silent) = archive(&studio);
        assert_eq!(
            (report.complete, report.frames, report.gap_frames, silent),
            (true, 500, 200, 200),
            "when the syncs of {failing:?} fail"
        );
    }
}

#[test]
fn a_disk_that_refuses_every_sync_at_the_end_leaves_only_real_audio() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(3);
    studio.sync();
    studio.play_blocks(2);
    let errno = rustix::io::Errno::IO.raw_os_error();
    studio.disk.sync_error.set(Some(errno));
    studio.writer.finish(0).unwrap_err();
    let (report, silent) = archive(&studio);
    assert_eq!((report.frames, report.gap_frames, silent), (300, 0, 0));
}

#[test]
fn a_loss_that_the_log_had_no_space_for_is_a_gap_in_the_archive() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(3);
    studio.sync();
    let errno = rustix::io::Errno::IO.raw_os_error();
    studio.disk.sync_error.set(Some(errno));
    studio.disk.sync_error_in.set(Some(&[".jsonl"]));
    studio.miss(100);
    studio.play_blocks(1);
    studio.writer.finish(0).unwrap_err();
    let (report, silent) = archive(&studio);
    assert_eq!((report.frames, report.gap_frames, silent), (500, 200, 200));
}

#[test]
fn a_recorder_is_not_capturing_until_a_sync_succeeds_again() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    studio.sync();
    let errno = rustix::io::Errno::IO.raw_os_error();
    studio.disk.sync_error.set(Some(errno));
    studio.disk.sync_error_in.set(Some(&[".wav"]));
    studio.play_blocks(20);
    studio.sync();
    // The recorder syncs every 2 seconds, which is every 20 blocks here.
    for block in 1..=100 {
        studio.play();
        let state = studio.state(None);
        assert_eq!(
            state.reason,
            Some(Reason::OutboxFailed),
            "{block} blocks after the failed sync"
        );
        if block % 20 == 0 {
            studio.sync();
        }
    }
    studio.disk.sync_error.set(None);
    studio.play_blocks(10);
    assert!(studio.state(None).capturing);
    studio.finish();
    studio.assert_files_match_the_log();
}

#[test]
fn a_disk_that_gets_space_back_captures_again_with_the_next_retry() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(2);
    studio.sync();
    studio.disk.free.set(0);
    studio.play_blocks(5);
    assert!(!studio.state(None).capturing);
    studio.disk.free.set(1_000_000);
    // A retry comes every second, which is every 10 blocks here.
    studio.play_blocks(10);
    assert!(studio.state(None).capturing);
}

#[test]
fn the_silence_for_a_stopped_recorder_is_at_most_a_day_long() {
    let day = 24 * 3600 * u64::from(RATE);
    let century = 100 * 365 * day;
    for (stopped, silence) in [
        (day - 1, day - 1),
        (day, day),
        (day + 1, day),
        (century, day),
    ] {
        let directory = tempfile::tempdir().unwrap();
        let mut studio = Studio::new(&directory);
        studio.play_blocks(1);
        studio.sync();
        studio.restart();
        // The machine's clock jumps ahead between the two recorders.
        studio.wall_offset = stopped as i64;
        studio.play_blocks(2);
        assert_eq!(studio.state(None).message, None, "after {stopped} frames");
        studio.finish();
        assert_eq!(
            studio.gaps(),
            [gap(100, silence, Cause::RecorderStopped, false)]
        );
        let names = TRACKS.map(String::from);
        let outbox = Outbox::open(crate::volume::Disk, directory.path(), &names).unwrap();
        assert_eq!(outbox.frames(), 300 + silence);
    }
}

/// The first sample of each block says when it was played, so this finds
/// the frame that a moment of the interface's time really has in the files.
fn frame_of(samples: &[i32], played: u64) -> u64 {
    samples
        .iter()
        .position(|sample| *sample == played as i32 + 1)
        .unwrap() as u64
}

#[test]
fn a_marker_finds_its_audio_after_every_kind_of_gap() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.drift_ppm = 500;
    // Each gap lasts 200 seconds, in which this interface plays 100 frames
    // more than its nominal rate says.
    let gap = 200 * u64::from(RATE);
    let make_a_gap: [fn(&mut Studio, u64); 6] = [
        |studio, gap| {
            studio.miss(gap);
            // The detector takes the drift of a jump out of the length of
            // the next gap that it measures, unless enough audio comes first.
            studio.play_blocks(4000);
        },
        |studio, gap| studio.overrun(gap),
        |studio, gap| studio.unplug(gap),
        |studio, gap| {
            studio.miss(gap);
            studio.connection += 1;
        },
        |studio, gap| {
            studio.miss(gap);
            studio.restart();
        },
        |studio, gap| {
            studio.disk.free.set(0);
            studio.play_blocks(gap / BLOCK);
            studio.disk.free.set(u64::MAX);
        },
    ];
    let mut moments = Vec::new();
    for make_a_gap in make_a_gap.iter().chain(&make_a_gap) {
        studio.play_blocks(300);
        studio.sync();
        make_a_gap(&mut studio, gap);
        studio.play_blocks(20);
        moments.push((studio.played, studio.now().wall));
    }
    studio.play_blocks(300);
    studio.finish();

    let outbox = &studio.writer.outbox;
    let start = outbox.log().start().unwrap();
    let audio = Audio {
        started_at: start.started_at,
        ended_at: outbox.played_at(outbox.frames()).unwrap(),
        sample_rate: start.sample_rate,
        frames: outbox.frames(),
        gaps: outbox.log().gaps().to_vec(),
    };
    let timeline = Timeline::new(&audio);
    let samples = reader::samples(&directory.path().join("kick.wav"));
    let errors: Vec<i64> = moments
        .iter()
        .map(|(played, time)| {
            timeline.frame_at(*time).unwrap() as i64 - frame_of(&samples, *played) as i64
        })
        .collect();
    let gaps: Vec<_> = audio
        .gaps
        .iter()
        .map(|gap| (gap.cause, gap.exact))
        .collect();
    assert!(
        errors.iter().all(|error| error.abs() <= 3),
        "the markers are {errors:?} frames from their audio, with the gaps {gaps:?}"
    );
}

#[test]
fn the_rest_of_the_recorder_hears_where_each_saved_block_ended() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    studio.play_blocks(9);
    studio.finish();
    studio.restart();
    let beside = Beside::new(2, Levels::new(2), Wake::new().unwrap());
    let writer = Studio::start_process(&studio.disk, &studio.directory);
    studio.writer = writer.telling(beside.clone());
    assert_eq!((beside.begun_at(), beside.due().newest), (900, None));
    studio.miss(300);
    studio.play_blocks(9);
    let want = Anchor {
        at: studio.now().monotonic,
        frame: 2100,
        sample_rate: RATE,
    };
    assert_eq!(beside.due().newest, Some(want));
    assert_eq!(lock(beside.tracks()).gaps(), [(0, 2)]);

    // A block that the outbox refuses isn't in the files, so nobody hears it.
    studio.disk.free.set(0);
    studio.play();
    assert_eq!(beside.due().newest, Some(want));
}

#[test]
fn audio_that_a_failed_sync_lost_leaves_the_overview_too() {
    let directory = tempfile::tempdir().unwrap();
    let mut studio = Studio::new(&directory);
    let beside = Beside::new(2, Levels::new(2), Wake::new().unwrap());
    studio.writer = studio.writer.telling(beside.clone());
    studio.play_blocks(10);
    studio.sync();
    studio.play_blocks(20);
    let failure = rustix::io::Errno::IO.raw_os_error();
    studio.disk.sync_error.set(Some(failure));
    studio.sync();
    studio.disk.sync_error.set(None);
    studio.play_blocks(20);
    studio.finish();
    studio.assert_files_match_the_log();
    let gap = studio.gaps()[0];
    let resumed = gap.end().div_ceil(RATE.into()) as usize;
    assert_eq!(gap.offset, 1000);
    let tracks = lock(beside.tracks());
    assert_eq!(tracks.gaps()[0].0, 1);
    let (peaks, _) = tracks.copy(0, tracks.seconds());
    let silent = |second: usize| serde_json::to_string(&peaks[second]).unwrap() == "null";
    assert!(
        !silent(0) && (1..resumed - 1).all(silent) && !silent(4),
        "{peaks:?}"
    );
}

/// Another recorder of the same interface, whose files line up with those
/// of the studio's.
struct PlayAlongState {
    writer: Writer<LimitedDisk>,
    disk: LimitedDisk,
    cookie: u32,
}

impl PlayAlongState {
    fn new(directory: &tempfile::TempDir, session: &Studio, cookie: u32) -> Self {
        let disk = LimitedDisk::with_free(u64::MAX);
        let outbox = Outbox::open(disk.clone(), directory.path(), &["song.wav".into()]).unwrap();
        let reference = Reference::read(&session.directory.join(gaps::FILE_NAME)).unwrap();
        Self {
            writer: Writer::new(outbox, 1).unwrap().aligned_to(reference),
            disk,
            cookie,
        }
    }

    /// Gets the block that the studio plays next, which has the same reading
    /// for both.
    fn play_with(&mut self, session: &mut Studio) {
        let position = session.played - session.overrun - session.unplugged;
        let sample = (session.played + 1) as f32 / 8_388_608.0;
        session.play();
        let now = session.now();
        let arrival = Arrival {
            connection: 1,
            stream: 1,
            cookie: self.cookie,
            reopened: clock::Cause::SignalLost,
            reading: Reading {
                clock_id: 7,
                discontinuity: false,
                position,
                duration: BLOCK,
                rate: RATE,
                nanoseconds: now.monotonic,
                overrun: session.overrun,
            },
            frames: BLOCK as u32,
            dropped: 0,
        };
        self.writer
            .accept(&arrival, RATE, &[sample; BLOCK as usize], now);
    }

    fn gaps(&self) -> Vec<Gap> {
        self.writer.outbox.log().gaps().to_vec()
    }
}

#[test]
fn files_that_line_up_with_a_session_have_its_first_frame_and_its_time() {
    let directories = [(); 2].map(|()| tempfile::tempdir().unwrap());
    let mut session = Studio::new(&directories[0]);
    session.play_blocks(5);
    let mut backing = PlayAlongState::new(&directories[1], &session, 9);
    for _ in 0..3 {
        backing.play_with(&mut session);
    }
    backing.writer.finish(0).unwrap();
    session.finish();

    let [ours, theirs] = [&backing.writer, &session.writer].map(|writer| {
        let start = writer.outbox.log().start().unwrap();
        (start.started_at, start.sample_rate)
    });
    assert_eq!(ours, theirs);
    assert_eq!(
        backing.gaps(),
        [gap(0, 500, Cause::RecorderStopped, true)],
        "the time before the song's recorder"
    );
    let kick = reader::samples(&directories[0].path().join("kick.wav"));
    let heard = reader::samples(&directories[1].path().join("song.wav"));
    assert_eq!(heard[..500], [0; 500]);
    assert_eq!(heard[500..], kick[500..]);
}

/// The recorder of the sequencers has a timeline and no audio.
#[test]
fn a_session_without_tracks_counts_the_frames_of_the_other_one() {
    let directories = [(); 2].map(|()| tempfile::tempdir().unwrap());
    let mut session = Studio::new(&directories[0]);
    session.play_blocks(5);
    let disk = LimitedDisk::with_free(u64::MAX);
    let start_process = || {
        let reference = Reference::read(&directories[0].path().join(gaps::FILE_NAME)).unwrap();
        let outbox = Outbox::open(disk.clone(), directories[1].path(), &[]).unwrap();
        Writer::new(outbox, 0).unwrap().aligned_to(reference)
    };
    let mut listen = |writer: &mut Writer<LimitedDisk>, connection| {
        let position = session.played;
        session.play();
        let now = session.now();
        let arrival = Arrival {
            connection,
            stream: 1,
            cookie: 9,
            reopened: clock::Cause::SignalLost,
            reading: Reading {
                clock_id: 7,
                discontinuity: false,
                position,
                duration: BLOCK,
                rate: RATE,
                nanoseconds: now.monotonic,
                overrun: 0,
            },
            frames: BLOCK as u32,
            dropped: 0,
        };
        writer.accept(&arrival, RATE, &[], now);
        writer.sync(now);
    };
    let mut first = start_process();
    listen(&mut first, 1);
    listen(&mut first, 1);
    assert!(first.state(None, None).capturing);
    assert_eq!(first.end, 700);
    drop(first);

    let mut second = start_process();
    listen(&mut second, 2);
    second.finish(0).unwrap();
    assert_eq!(second.end, 800);
    assert_eq!(
        second.outbox.log().gaps()[0],
        gap(0, 500, Cause::RecorderStopped, true)
    );
}

#[test]
fn audio_from_before_the_first_frame_of_the_session_is_left_out() {
    let directories = [(); 2].map(|()| tempfile::tempdir().unwrap());
    let mut session = Studio::new(&directories[0]);
    session.play_blocks(5);
    let mut backing = PlayAlongState::new(&directories[1], &session, 9);
    // The first frame of the session is two blocks after the song's first
    // block.
    let start = &mut backing.writer.align_to.as_mut().unwrap().start;
    start.clock.as_mut().unwrap().position += 2 * BLOCK;
    start.clock.as_mut().unwrap().nanoseconds += 200_000_000;
    let another = tempfile::tempdir().unwrap();
    let mut other = Studio::new(&another);
    for _ in 0..4 {
        backing.play_with(&mut other);
    }
    assert_eq!((backing.gaps(), backing.writer.end), (vec![], 2 * BLOCK));
}

#[test]
fn files_line_up_by_the_time_when_pipewire_started_again() {
    let directories = [(); 2].map(|()| tempfile::tempdir().unwrap());
    let mut session = Studio::new(&directories[0]);
    session.play_blocks(5);
    let mut backing = PlayAlongState::new(&directories[1], &session, 10);
    backing.play_with(&mut session);
    assert_eq!(backing.gaps(), [gap(0, 500, Cause::RecorderStopped, false)]);
}

#[test]
fn files_line_up_after_an_overrun_in_the_session() {
    let directories = [(); 2].map(|()| tempfile::tempdir().unwrap());
    let mut session = Studio::new(&directories[0]);
    session.play_blocks(5);
    let mut backing = PlayAlongState::new(&directories[1], &session, 9);
    // It is too short for the time to tell.
    session.overrun(50);
    session.play_blocks(1);
    backing.play_with(&mut session);
    backing.writer.finish(0).unwrap();
    session.finish();
    assert_eq!(backing.gaps(), [gap(0, 650, Cause::RecorderStopped, false)]);
    let kick = reader::samples(&directories[0].path().join("kick.wav"));
    let heard = reader::samples(&directories[1].path().join("song.wav"));
    assert_eq!(heard[650..], kick[650..]);
}

#[test]
fn a_log_has_the_clock_only_when_the_session_file_asks_for_it() {
    for asked in [false, true] {
        let directory = tempfile::tempdir().unwrap();
        let mut studio = Studio::new(&directory);
        studio.writer = studio.writer.logging_clock(asked);
        studio.play();
        let log = fs::read_to_string(directory.path().join(gaps::FILE_NAME)).unwrap();
        assert_eq!(log.contains("clock"), asked, "{log}");
    }
}

#[test]
fn an_estimate_of_no_time_is_in_the_log_too() {
    let directories = [(); 2].map(|()| tempfile::tempdir().unwrap());
    let mut session = Studio::new(&directories[0]);
    session.play_blocks(1);
    let mut backing = PlayAlongState::new(&directories[1], &session, 10);
    let another = tempfile::tempdir().unwrap();
    let mut other = Studio::new(&another);
    backing.play_with(&mut other);
    assert_eq!(backing.gaps(), [gap(0, 0, Cause::RecorderStopped, false)]);
}

#[test]
fn a_recorder_leaves_the_space_that_another_session_needs_and_resumes_when_there_is_more() {
    let directories = [(); 2].map(|()| tempfile::tempdir().unwrap());
    let mut session = Studio::new(&directories[0]);
    session.play_blocks(1);
    let mut backing = PlayAlongState::new(&directories[1], &session, 9);
    backing.writer.keep_free = 100_000;
    backing.play_with(&mut session);
    backing.writer.sync(session.now());
    backing.disk.free.set(99_999);
    backing.play_with(&mut session);
    let state = backing.writer.state(None, Some(99_999));
    assert_eq!(
        (state.capturing, state.reason, state.message.as_deref()),
        (
            false,
            Some(Reason::OutboxReserved),
            Some(
                "The outbox has 99999 bytes free, and the recorder leaves them to the session. Recording resumes when it has 130000"
            )
        )
    );
    // It needs ten seconds of audio more than what it leaves.
    backing.disk.free.set(129_999);
    for _ in 0..10 {
        backing.play_with(&mut session);
    }
    assert!(!backing.writer.state(None, None).capturing);
    backing.disk.free.set(200_000);
    for _ in 0..12 {
        backing.play_with(&mut session);
    }
    assert!(backing.writer.state(None, None).capturing);
    let lost = backing.gaps()[1];
    assert_eq!(
        (lost.offset, lost.cause, lost.exact),
        (200, Cause::OutboxFull, true)
    );
}
