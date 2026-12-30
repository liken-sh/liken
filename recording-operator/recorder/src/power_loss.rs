//! Audio that a power loss took from files that already have its length.
//!
//! On ext4, each commit of the journal saves the length that a file has by
//! then. When another program syncs its own files, that can come before the
//! contents, and after a power loss the file has silence in their place. The
//! next program that opens the files looks for it here, so it costs nothing
//! while the recorder records.

use std::ops::Range;

use crate::gaps::{Gap, merged, uncovered};
use crate::samples::SAMPLE_BYTES;
use crate::volume::StoredFile;
use crate::wav;

/// How far from the end of the files to look without a saved position, in
/// seconds. A long session can have hundreds of thousands of holes in its
/// logged gaps, and to find them all would hold up the recording. With a
/// position, everything after it counts. A recorder syncs at least after every 3
/// seconds of audio, but a logged gap of any length can lie between two syncs.
pub const MOST_SECONDS: u64 = 10;

/// The size of ext4's blocks, in bytes.
const BLOCK_BYTES: u64 = 4096;

/// How much audio next to zeros shows whether a track had sound, in frames.
const NEARBY_FRAMES: u64 = 1024;

/// Fewer frames than this are an accident of quiet audio, or what is left
/// beside a gap that the log has.
const FEWEST_FRAMES: u64 = 16;

/// Returns the frames that a track doesn't have, although its length counts
/// them, without those of the `logged` gaps. The last sync saved the first
/// `saved` frames, so those are there. Without `saved`, frames before `recent`
/// don't count.
///
/// The filesystem knows every block that it never wrote, as a hole. So silence
/// that the source sent is no loss, because the recorder wrote it.
///
/// A block that a sync wrote in part is the exception. The disk has it, and the
/// rest of it is zeros until the next write. That is the block in which the
/// last sync ended, or the last one that the disk has when another program
/// called `sync(2)` since. Zeros at the end of these two count as a loss when
/// the track had sound next to them, or has nothing next to them. That can be
/// wrong by at most the 0.03 seconds of a block. Without `saved`, nothing
/// says where a sync ended, and only holes count.
///
/// This only adds to the log, and never keeps the files from opening. So what
/// can't be read counts as nothing found.
pub fn lost<F: StoredFile>(
    files: &[F],
    saved: Option<u64>,
    recent: u64,
    logged: &[Gap],
) -> Vec<Range<u64>> {
    let parts = files
        .iter()
        .filter_map(|file| Track::new(file, saved.unwrap_or(recent)))
        .flat_map(|track| {
            let mut parts = track.in_holes();
            parts.extend(saved.into_iter().flat_map(|saved| track.in_blocks(saved)));
            parts
        });
    merged(parts.collect())
        .into_iter()
        .flat_map(|part| uncovered(part, logged))
        .filter(|part| part.end - part.start >= FEWEST_FRAMES)
        .collect()
}

struct Track<'a, F> {
    file: &'a F,
    /// The length of the file, in bytes.
    length: u64,
    /// The holes after the frames that are surely there.
    holes: Vec<Range<u64>>,
}

impl<'a, F: StoredFile> Track<'a, F> {
    /// Finds the holes before anything reads the file. After that, Linux can
    /// say that they are data.
    fn new(file: &'a F, frames: u64) -> Option<Self> {
        let (start, length) = (wav::file_bytes(frames), file.byte_len().ok()?);
        (start < length).then(|| Self {
            file,
            length,
            holes: file.holes(start),
        })
    }

    fn in_holes(&self) -> Vec<Range<u64>> {
        let frames = |hole: &Range<u64>| wav::frames_in(hole.start)..self.frames_to(hole.end);
        self.holes.iter().map(frames).collect()
    }

    /// Finds the zeros at the ends of blocks that a sync can have written in
    /// part.
    fn in_blocks(&self, saved: u64) -> Vec<Range<u64>> {
        let block_of_the_sync = wav::file_bytes(saved).next_multiple_of(BLOCK_BYTES);
        let mut ends = vec![self.length, self.length.min(block_of_the_sync)];
        ends.extend(self.holes.iter().map(|hole| hole.start));
        ends.into_iter()
            .filter(|end| self.holes.iter().all(|hole| hole.end != *end))
            .filter_map(|end| self.zeros_before(saved, end))
            .collect()
    }

    /// Returns the frames of zeros that end the block before the byte `end`,
    /// or `None` when the source sent them.
    fn zeros_before(&self, saved: u64, end: u64) -> Option<Range<u64>> {
        let block = (end - 1) / BLOCK_BYTES * BLOCK_BYTES;
        let first = self.frames_to(block).max(saved);
        let whole = wav::frames_in(end).max(first);
        let begin = whole - self.zeros_at_the_end(first..whole)?;
        if begin == first {
            // All of it is zeros. When the block began after the last sync, no
            // sync wrote a part of it, so the source sent them.
            let nearby = self.nearby(saved, end);
            let silent = !nearby.is_empty()
                && self.zeros_at_the_end(nearby.clone())? == nearby.end - nearby.start;
            if first != saved || silent {
                return None;
            }
        }
        Some(begin..self.frames_to(end))
    }

    /// The frames before the last sync, or those after `end` when that sync
    /// saved none. It's empty when the disk has nothing there.
    fn nearby(&self, saved: u64, end: u64) -> Range<u64> {
        if saved > 0 {
            return saved.saturating_sub(NEARBY_FRAMES)..saved;
        }
        let later_hole = self.holes.iter().find(|hole| hole.start >= end);
        let written = wav::frames_in(later_hole.map_or(self.length, |hole| hole.start));
        let first = self.frames_to(end);
        first..written.clamp(first, first + NEARBY_FRAMES)
    }

    /// Returns the number of frames that have a byte before the byte `end`. A
    /// sample without one of its bytes is lost too. A part of a sample at the
    /// end of the file doesn't count.
    fn frames_to(&self, end: u64) -> u64 {
        end.saturating_sub(wav::HEADER_BYTES)
            .div_ceil(SAMPLE_BYTES)
            .min(wav::frames_in(self.length))
    }

    /// Returns how many of the last of these frames are zeros, or `None` when
    /// they can't be read.
    fn zeros_at_the_end(&self, frames: Range<u64>) -> Option<u64> {
        let bytes = wav::file_bytes(frames.start)..wav::file_bytes(frames.end);
        let audio = self.file.read_part(bytes).ok()?;
        let zeros = audio
            .rchunks_exact(SAMPLE_BYTES as usize)
            .take_while(|sample| **sample == [0; SAMPLE_BYTES as usize]);
        Some(zeros.count() as u64)
    }
}

#[cfg(test)]
mod tests {
    use std::fs;
    use std::ops::Range;
    use std::path::Path;

    use crate::gaps::{Cause, Gap, Start};
    use crate::outbox::Outbox;
    use crate::volume::limited::LimitedDisk;
    use crate::volume::{Disk, StoredFile, Volume};
    use crate::wav::{self, reader};

    const NAMES: [&str; 2] = ["kick.wav", "vocal.wav"];
    /// What the last sync saved. It ends inside the file's first block.
    const SAVED: u64 = 1000;
    /// What the recorder had written. It ends inside the third block.
    const WRITTEN: u64 = 4000;
    const SOUND: u8 = 1;
    const SILENCE: u8 = 0;

    /// What a power loss left of a track. Everything up to `SAVED` is there.
    #[derive(Clone, Copy)]
    struct Left {
        saved: u8,
        unsaved: u8,
        /// The blocks of the file whose contents reached the disk after the
        /// last sync.
        blocks: &'static [u64],
        frames: u64,
    }

    const WHOLE: Left = Left {
        saved: SOUND,
        unsaved: SOUND,
        blocks: &[0, 1, 2],
        frames: WRITTEN,
    };
    const EMPTY: Left = Left {
        blocks: &[],
        ..WHOLE
    };
    const MUTED: Left = Left {
        saved: SILENCE,
        unsaved: SILENCE,
        ..WHOLE
    };

    /// The files as ext4 leaves them when another program's commit has their
    /// new length: a block that the disk doesn't have is a hole, and the rest
    /// of the block in which the last sync ended is zeros.
    fn power_loss(directory: &Path, saved: u64, tracks: [Left; 2]) {
        let names = NAMES.map(String::from);
        let started_at = "2026-12-21T19:15:00Z".parse().unwrap();
        let mut outbox = Outbox::open(Disk, directory, &names).unwrap();
        outbox
            .start(Start {
                started_at,
                sample_rate: 48_000,
                clock: None,
            })
            .unwrap();
        let audio = tracks.map(|track| vec![track.saved; saved as usize * 3]);
        outbox.write(0, saved, &audio).unwrap();
        outbox.sync(started_at).unwrap();
        for (name, track) in NAMES.iter().zip(tracks) {
            let file = Disk.open(&directory.join(name)).unwrap();
            let end = wav::file_bytes(track.frames);
            file.resize(end).unwrap();
            for block in track.blocks {
                let from = (block * 4096).max(wav::file_bytes(saved));
                let to = ((block + 1) * 4096).min(end);
                let bytes = vec![track.unsaved; to.saturating_sub(from) as usize];
                file.put(&bytes, from).unwrap();
            }
        }
    }

    fn gaps_on(disk: impl Volume, directory: &Path) -> Vec<Gap> {
        let outbox = Outbox::open(disk, directory, &NAMES.map(String::from)).unwrap();
        outbox.log().gaps().to_vec()
    }

    /// Opens the files twice, because the second time must find nothing new.
    #[track_caller]
    fn gaps_after(directory: &Path) -> Vec<Gap> {
        let gaps = gaps_on(Disk, directory);
        assert_eq!(gaps_on(Disk, directory), gaps, "when opened again");
        gaps
    }

    /// Makes these frames of a track zeros, as a source sends them.
    fn silence(directory: &Path, name: &str, frames: Range<u64>) {
        let file = Disk.open(&directory.join(name)).unwrap();
        let zeros = vec![0; ((frames.end - frames.start) * 3) as usize];
        file.put(&zeros, wav::file_bytes(frames.start)).unwrap();
    }

    fn stopped(range: Range<u64>) -> Gap {
        Gap {
            offset: range.start,
            frames: range.end - range.start,
            cause: Cause::RecorderStopped,
            exact: true,
        }
    }

    #[track_caller]
    fn assert_lost(saved: u64, tracks: [Left; 2], lost: Option<Range<u64>>) {
        let directory = tempfile::tempdir().unwrap();
        power_loss(directory.path(), saved, tracks);
        let want: Vec<Gap> = lost.into_iter().map(stopped).collect();
        assert_eq!(gaps_after(directory.path()), want);
    }

    #[test]
    fn audio_that_is_there_after_the_last_sync_has_no_gap() {
        assert_lost(SAVED, [WHOLE, WHOLE], None);
    }

    #[test]
    fn silence_in_place_of_audio_after_the_last_sync_is_a_gap() {
        assert_lost(SAVED, [EMPTY, EMPTY], Some(SAVED..WRITTEN));
    }

    #[test]
    fn one_track_without_its_audio_is_a_gap_and_the_other_keeps_its_own() {
        let directory = tempfile::tempdir().unwrap();
        power_loss(directory.path(), SAVED, [WHOLE, EMPTY]);
        assert_eq!(gaps_after(directory.path()), [stopped(SAVED..WRITTEN)]);
        let kick = reader::samples(&directory.path().join("kick.wav"));
        assert_eq!(kick, [0x0001_0101; WRITTEN as usize]);
    }

    #[test]
    fn a_gap_covers_every_sample_of_which_a_byte_is_missing() {
        let first = Left {
            blocks: &[1, 2],
            ..WHOLE
        };
        let second = Left {
            blocks: &[0, 2],
            ..WHOLE
        };
        // The second block has the bytes from 4096 to 8192, and the first
        // sample begins at byte 80.
        assert_lost(SAVED, [WHOLE, first], Some(SAVED..1339));
        assert_lost(SAVED, [WHOLE, second], Some(1338..2704));
        assert_lost(SAVED, [first, second], Some(SAVED..2704));
    }

    /// Another program's `sync` writes the audio so far, and the file then
    /// grows to the end of that block without the audio.
    #[test]
    fn silence_that_ends_a_block_after_the_sync_of_another_program_is_a_gap() {
        let synced = 2000;
        let end = wav::frames_in(2 * 4096);
        let directory = tempfile::tempdir().unwrap();
        power_loss(directory.path(), SAVED, [WHOLE, WHOLE]);
        for name in NAMES {
            let file = Disk.open(&directory.path().join(name)).unwrap();
            file.resize(wav::file_bytes(end)).unwrap();
            silence(directory.path(), name, synced..end);
        }
        assert_eq!(gaps_after(directory.path()), [stopped(synced..end)]);
    }

    #[test]
    fn a_few_samples_of_zero_at_the_end_are_not_a_gap() {
        let directory = tempfile::tempdir().unwrap();
        power_loss(directory.path(), SAVED, [WHOLE, WHOLE]);
        silence(directory.path(), "kick.wav", WRITTEN - 3..WRITTEN);
        assert_eq!(gaps_after(directory.path()), []);
    }

    #[test]
    fn a_few_samples_of_zero_before_the_end_of_a_short_track_are_not_a_gap() {
        let directory = tempfile::tempdir().unwrap();
        let short = Left {
            blocks: &[0, 1],
            frames: 2000,
            ..WHOLE
        };
        power_loss(directory.path(), SAVED, [WHOLE, short]);
        silence(directory.path(), "vocal.wav", 1995..2000);
        assert_eq!(gaps_after(directory.path()), [stopped(2000..WRITTEN)]);
    }

    #[test]
    fn a_few_samples_of_zero_before_a_logged_gap_are_not_another_gap() {
        let directory = tempfile::tempdir().unwrap();
        power_loss(directory.path(), SAVED, [WHOLE, WHOLE]);
        let signal_lost = Gap {
            offset: WRITTEN,
            frames: 20_000,
            cause: Cause::SignalLost,
            exact: false,
        };
        let mut outbox = Outbox::open(Disk, directory.path(), &NAMES.map(String::from)).unwrap();
        outbox.log_gaps(&[signal_lost]).unwrap();
        outbox
            .write(signal_lost.end(), 1000, &[vec![1; 3000], vec![1; 3000]])
            .unwrap();
        silence(directory.path(), "kick.wav", WRITTEN - 5..WRITTEN);
        assert_eq!(gaps_after(directory.path()), [signal_lost]);
    }

    /// A sector that can't be read must not take the rest of the session.
    #[test]
    fn a_track_that_cant_be_read_still_opens_with_what_the_others_show() {
        let directory = tempfile::tempdir().unwrap();
        power_loss(directory.path(), SAVED, [EMPTY, WHOLE]);
        let disk = LimitedDisk::with_free(1_000_000);
        disk.unreadable.set(Some("vocal.wav"));
        assert_eq!(gaps_on(disk, directory.path()), [stopped(SAVED..WRITTEN)]);
    }

    #[test]
    fn a_short_track_and_a_silent_one_make_one_gap() {
        let short = Left {
            blocks: &[0, 1],
            frames: 2000,
            ..WHOLE
        };
        assert_lost(SAVED, [EMPTY, short], Some(SAVED..WRITTEN));
        assert_lost(SAVED, [WHOLE, short], Some(2000..WRITTEN));
    }

    #[test]
    fn a_loss_before_the_first_sync_is_a_gap_from_the_first_frame() {
        assert_lost(0, [EMPTY, EMPTY], Some(0..WRITTEN));
    }

    #[test]
    fn silence_that_the_source_sent_is_not_a_gap() {
        let stops = Left {
            unsaved: SILENCE,
            ..WHOLE
        };
        assert_lost(SAVED, [WHOLE, MUTED], None);
        assert_lost(SAVED, [MUTED, MUTED], None);
        assert_lost(0, [WHOLE, MUTED], None);
        // Silence that begins right after the last sync can't be told from a
        // loss inside the block in which that sync ended.
        assert_lost(SAVED, [WHOLE, stops], Some(SAVED..1339));
    }

    #[test]
    fn a_recorder_that_is_killed_loses_no_written_audio_and_logs_no_gap() {
        let audio = |frames: u64| [SOUND, SILENCE].map(|byte| vec![byte; frames as usize * 3]);
        for (saved, unsaved) in [
            (0, 2704),
            (1, 1),
            (1338, 15),
            (1339, 16),
            (1340, 1337),
            (5000, 9000),
        ] {
            let directory = tempfile::tempdir().unwrap();
            power_loss(
                directory.path(),
                saved,
                [WHOLE, MUTED].map(|track| Left {
                    blocks: &[],
                    frames: saved,
                    ..track
                }),
            );
            for (name, bytes) in NAMES.iter().zip(audio(unsaved)) {
                let file = Disk.open(&directory.path().join(name)).unwrap();
                file.put(&bytes, wav::file_bytes(saved)).unwrap();
            }
            let gaps = gaps_after(directory.path());
            assert_eq!(gaps, [], "{saved} saved and {unsaved} unsaved frames");
        }
    }

    #[test]
    fn audio_without_a_readable_position_is_kept() {
        let directory = tempfile::tempdir().unwrap();
        power_loss(directory.path(), SAVED, [WHOLE, MUTED]);
        fs::write(directory.path().join("position.json"), "").unwrap();
        assert_eq!(gaps_after(directory.path()), []);
    }

    #[test]
    fn a_hole_at_the_end_is_a_gap_also_without_a_readable_position() {
        let directory = tempfile::tempdir().unwrap();
        power_loss(directory.path(), SAVED, [WHOLE, EMPTY]);
        fs::write(directory.path().join("position.json"), "").unwrap();
        assert_eq!(gaps_after(directory.path()), [stopped(1338..WRITTEN)]);
    }
}
