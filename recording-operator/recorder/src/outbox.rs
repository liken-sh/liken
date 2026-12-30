//! A session's directory in the outbox: one WAV file for each track, the
//! gap log, and the last position that was saved.

use std::fs;
use std::io;
use std::path::{Path, PathBuf};

use jiff::Timestamp;
use serde::{Deserialize, Serialize};

use crate::gaps::{self, Cause, Gap, Line, Log, Start, merged, uncovered};
use crate::power_loss;
use crate::volume::{StoredFile, Volume, for_each, sync_all, sync_directory};
use crate::wav;

/// The name of the file that says when the saved audio ends.
pub const POSITION_FILE_NAME: &str = "position.json";

/// Every write of the position has this length, so it replaces the one
/// before it in place. The file fits in one sector of a disk, so a crash
/// leaves the old contents or the new ones.
const POSITION_BYTES: usize = 128;

/// How long every track should be, and the time at which that audio ended.
///
/// During a session, this is what the last sync saved. A recorder that
/// starts later uses it to find how long nothing was recording. A recorder
/// that ends writes it before its last sync, so files that are shorter show
/// that this sync failed.
#[derive(Clone, Copy, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Position {
    pub frames: u64,
    pub time: Timestamp,
}

/// The open files of a session. Whoever opens them holds the session's
/// [`Lock`](crate::lock::Lock).
pub struct Outbox<V: Volume> {
    volume: V,
    directory: PathBuf,
    paths: Vec<PathBuf>,
    /// Empty until the session's first audio.
    files: Vec<V::File>,
    log: Log<V::File>,
    position: V::File,
    /// The length of every track, in frames.
    frames: u64,
}

impl<V: Volume> Outbox<V> {
    /// Opens the directory, and repairs what a crash left in it: every
    /// track gets the same length and a correct header.
    pub fn open(volume: V, directory: &Path, file_names: &[String]) -> io::Result<Self> {
        let log = Log::open(volume.open(&directory.join(gaps::FILE_NAME))?)?;
        let position = volume.open(&directory.join(POSITION_FILE_NAME))?;
        let paths: Vec<PathBuf> = file_names.iter().map(|name| directory.join(name)).collect();
        let mut outbox = Self {
            volume,
            directory: directory.to_owned(),
            paths,
            files: Vec::new(),
            log,
            position,
            frames: 0,
        };
        match outbox.log.start() {
            Some(start) => {
                outbox.find_missing_tracks()?;
                outbox.files = outbox.open_tracks()?;
                outbox.align(start.sample_rate)?;
            }
            None => outbox.remove_empty_tracks()?,
        }
        sync_directory(directory)?;
        Ok(outbox)
    }

    /// `start` creates every file before it logs the start, so a file that
    /// isn't there had audio and was deleted. Making it again would put
    /// silence in its place.
    fn find_missing_tracks(&self) -> io::Result<()> {
        for path in &self.paths {
            if !path.try_exists()? {
                return Err(io::Error::new(
                    io::ErrorKind::NotFound,
                    format!(
                        "{}: the session has audio, and this file of it is missing",
                        path.display()
                    ),
                ));
            }
        }
        Ok(())
    }

    fn open_tracks(&self) -> io::Result<Vec<V::File>> {
        self.paths
            .iter()
            .map(|path| self.volume.open(path))
            .collect()
    }

    /// `start` creates the files before it logs the start, so files
    /// without a logged start come from a crash between the two and have
    /// no audio.
    fn remove_empty_tracks(&self) -> io::Result<()> {
        for path in &self.paths {
            let bytes = match fs::metadata(path) {
                Ok(metadata) => metadata.len(),
                Err(error) if error.kind() == io::ErrorKind::NotFound => continue,
                Err(error) => return Err(error),
            };
            if wav::frames_in(bytes) > 0 {
                return Err(io::Error::new(
                    io::ErrorKind::InvalidData,
                    format!(
                        "{}: the file has audio, and {} doesn't say when it starts",
                        path.display(),
                        gaps::FILE_NAME
                    ),
                ));
            }
            fs::remove_file(path)?;
        }
        Ok(())
    }

    /// Gives every track the length of the longest one, and logs what any of
    /// them lacks. A crash can stop the recorder between the writes of two
    /// tracks, and a power loss can keep a different amount of each file, or
    /// the length of a file without its audio.
    fn align(&mut self, sample_rate: u32) -> io::Result<()> {
        let lengths = self
            .files
            .iter()
            .map(|file| Ok(wav::frames_in(file.byte_len()?)))
            .collect::<io::Result<Vec<u64>>>()?;
        // A gap is logged before the files grow over it, so the log can
        // be ahead of them.
        let logged = self.log.gaps().iter().map(Gap::end).max().unwrap_or(0);
        let position = self.last_position()?.map(|position| position.frames);
        let positioned = position.unwrap_or(0);
        let end = lengths
            .iter()
            .copied()
            .fold(logged.max(positioned), u64::max);
        // Without any files, the archive has them, and nothing is missing.
        let longest = lengths.iter().copied().max().unwrap_or(end);
        let shortest = lengths.iter().copied().min().unwrap_or(end);
        // The storage reported this audio as saved and doesn't have it, or
        // the last sync of a recorder failed and it couldn't log that.
        let past_the_files = if positioned > longest {
            Cause::OutboxFailed
        } else {
            Cause::RecorderStopped
        };
        let recent = longest.saturating_sub(power_loss::MOST_SECONDS * u64::from(sample_rate));
        let mut stopped = power_loss::lost(&self.files, position, recent, self.log.gaps());
        stopped.push(shortest..longest);
        let missing: Vec<Line> = merged(stopped)
            .into_iter()
            .map(|range| (range, Cause::RecorderStopped))
            .chain([(longest..end, past_the_files)])
            .flat_map(|(range, cause)| {
                uncovered(range, self.log.gaps())
                    .into_iter()
                    .map(move |part| {
                        Line::Gap(Gap {
                            offset: part.start,
                            frames: part.end - part.start,
                            cause,
                            exact: true,
                        })
                    })
            })
            .collect();
        if !missing.is_empty() {
            self.log.append(&missing)?;
        }
        for (file, frames) in self.files.iter().zip(lengths) {
            // This removes a sample that was cut in the middle. Its bytes
            // would otherwise become part of the first sample of silence.
            file.resize(wav::file_bytes(frames))?;
            file.resize(wav::file_bytes(end))?;
            file.put(&wav::header(sample_rate, end), 0)?;
        }
        sync_all(&self.files)?;
        self.frames = end;
        Ok(())
    }

    /// Creates the tracks and logs the time of their first frame.
    pub fn start(&mut self, start: Start) -> io::Result<()> {
        let files = self.open_tracks()?;
        let header = wav::header(start.sample_rate, 0);
        let written = for_each(&files, |file| file.put(&header, 0));
        written.and(sync_all(&files))?;
        // Later writes replace these bytes, so they need no more space
        // when the disk is full.
        self.save_position(0, start.started_at)?;
        sync_directory(&self.directory)?;
        self.log.append(&[Line::Start(start)])?;
        self.files = files;
        Ok(())
    }

    pub fn log(&self) -> &Log<V::File> {
        &self.log
    }

    pub fn log_gaps(&mut self, gaps: &[Gap]) -> io::Result<()> {
        let lines: Vec<Line> = gaps.iter().copied().map(Line::Gap).collect();
        self.log.append(&lines)
    }

    /// Logs the gap at the end of the session, for which a full outbox has
    /// space too.
    pub fn log_last_gap(&mut self, gap: Gap) -> io::Result<()> {
        self.log.append_last(Line::Gap(gap))
    }

    pub fn frames(&self) -> u64 {
        self.frames
    }

    pub fn free_bytes(&self) -> io::Result<u64> {
        self.volume.free_bytes(&self.directory)
    }

    /// Writes one block to every track, at `offset` frames. Frames
    /// between the end of a file and the offset become a hole in the
    /// file, which reads as silence and takes no space.
    ///
    /// When a write fails, every track keeps the length that it had.
    pub fn write(&mut self, offset: u64, frames: u64, tracks: &[Vec<u8>]) -> io::Result<()> {
        let mut written = Ok(());
        for (file, bytes) in self.files.iter().zip(tracks) {
            written = written.and_then(|()| file.put(bytes, wav::file_bytes(offset)));
        }
        if written.is_err() {
            self.cut(self.frames);
        } else {
            self.frames = offset + frames;
        }
        written
    }

    /// Makes every track `frames` long.
    pub fn set_frames(&mut self, frames: u64) -> io::Result<()> {
        for file in &self.files {
            file.resize(wav::file_bytes(frames))?;
        }
        self.frames = frames;
        Ok(())
    }

    /// Shortens the tracks after an error. An error here changes nothing:
    /// the next write goes to the same offset, and `align` handles the
    /// rest after a restart.
    pub fn cut(&mut self, frames: u64) {
        let _ = self.set_frames(frames);
        self.frames = frames;
    }

    /// Writes the headers, and returns when the storage has the audio.
    /// `time` is the time at which the audio ends.
    pub fn sync(&mut self, time: Timestamp) -> io::Result<()> {
        self.sync_audio()?;
        // The audio is safe now, and an error here must not make the
        // caller count it as lost. The next start can use an older
        // position, because it adds the frames that were saved since.
        let _ = self.save_position(self.frames, time);
        Ok(())
    }

    /// Writes the headers, and returns when the storage has the audio. The
    /// position stays as it was.
    pub fn sync_audio(&mut self) -> io::Result<()> {
        let Some(start) = self.log.start() else {
            return Ok(());
        };
        let header = wav::header(start.sample_rate, self.frames);
        let written = for_each(&self.files, |file| file.put(&header, 0));
        written.and(sync_all(&self.files))
    }

    /// Notes that every track should have `frames` frames, and that the
    /// last of them was played at `time`. Returns when the storage has that.
    pub fn save_position(&self, frames: u64, time: Timestamp) -> io::Result<()> {
        let mut position = serde_json::to_vec(&Position { frames, time })?;
        position.resize(POSITION_BYTES - 1, b' ');
        position.push(b'\n');
        self.position.put(&position, 0)?;
        self.position.sync()
    }

    /// Adds the padding byte that a RIFF chunk with an odd length ends
    /// with. The recorder can still write after it, because the next
    /// frame replaces the byte. The byte needs a sync, like any other.
    pub fn pad(&mut self) -> io::Result<()> {
        let bytes = wav::file_bytes(self.frames) + wav::padding_bytes(self.frames);
        self.files.iter().try_for_each(|file| file.resize(bytes))
    }

    /// Returns when the storage has every track.
    pub fn sync_tracks(&self) -> io::Result<()> {
        sync_all(&self.files)
    }

    /// The position that was saved last, or `None` without a readable one.
    fn last_position(&self) -> io::Result<Option<Position>> {
        Ok(serde_json::from_slice(&self.position.read_all()?).ok())
    }

    /// The time at which the saved audio ends.
    pub fn saved_until(&self) -> io::Result<Option<Timestamp>> {
        let Some(start) = self.log.start() else {
            return Ok(None);
        };
        // Without a position, the count starts at the first frame.
        let ended_at = self
            .played_at(self.frames)?
            .unwrap_or_else(|| later(start.started_at, self.frames.into(), start.sample_rate));
        Ok(Some(ended_at))
    }

    /// The time at which audio of this length ended, counted from the last
    /// saved position, or `None` without a readable one.
    pub fn played_at(&self, frames: u64) -> io::Result<Option<Timestamp>> {
        let (Some(start), Some(position)) = (self.log.start(), self.last_position()?) else {
            return Ok(None);
        };
        // The files can have more audio than the last saved position,
        // because the position is written only at each sync.
        Ok(Some(later(
            position.time,
            i128::from(frames) - i128::from(position.frames),
            start.sample_rate,
        )))
    }
}

/// The time that is `frames` after `time`, or before it when `frames` is
/// negative.
pub fn later(time: Timestamp, frames: i128, sample_rate: u32) -> Timestamp {
    let nanoseconds = time.as_nanosecond() + frames * 1_000_000_000 / i128::from(sample_rate);
    // A time beyond jiff's limits comes only from a wrong clock.
    Timestamp::from_nanosecond(nanoseconds).unwrap_or(time)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::volume::Disk;
    use crate::volume::limited::LimitedDisk;
    use crate::wav::reader;

    const RATE: u32 = 48_000;

    fn started_at() -> Timestamp {
        "2026-12-21T19:15:00Z".parse().unwrap()
    }

    fn names() -> Vec<String> {
        vec!["kick.wav".into(), "vocal.wav".into()]
    }

    fn open(directory: &Path) -> Outbox<Disk> {
        Outbox::open(Disk, directory, &names()).unwrap()
    }

    /// An outbox with this many frames on both tracks. Every byte of the
    /// audio is 1, so each sample is 0x010101.
    fn recorded(directory: &Path, frames: u64) -> Outbox<Disk> {
        let mut outbox = open(directory);
        outbox
            .start(Start {
                started_at: started_at(),
                sample_rate: RATE,
                clock: None,
            })
            .unwrap();
        let bytes = vec![1; frames as usize * 3];
        outbox.write(0, frames, &[bytes.clone(), bytes]).unwrap();
        outbox
    }

    const SAMPLE: i32 = 0x0001_0101;

    /// The file is a valid WAV file with exactly these samples.
    fn assert_samples(path: &Path, want: &[i32]) {
        let wav = reader::read(path);
        assert_eq!((wav.sample_rate, wav.bits, wav.channels), (RATE, 24, 1));
        assert_eq!(reader::samples(path), want, "in {}", path.display());
    }

    #[test]
    fn a_file_cut_at_any_byte_opens_as_a_valid_file_with_the_audio_that_remains() {
        let directory = tempfile::tempdir().unwrap();
        drop(recorded(directory.path(), 4));
        let whole: Vec<Vec<u8>> = names()
            .iter()
            .map(|name| fs::read(directory.path().join(name)).unwrap())
            .collect();
        for bytes in 0..=whole[0].len() {
            for (name, contents) in names().iter().zip(&whole) {
                fs::write(directory.path().join(name), &contents[..bytes]).unwrap();
            }
            let outbox = open(directory.path());
            let frames = wav::frames_in(bytes as u64);
            assert_eq!(outbox.frames(), frames, "after a cut at byte {bytes}");
            for name in names() {
                assert_samples(&directory.path().join(name), &vec![SAMPLE; frames as usize]);
            }
        }
    }

    #[test]
    fn audio_that_no_header_counts_yet_is_kept() {
        let directory = tempfile::tempdir().unwrap();
        // A kill after the write leaves the header of an empty file.
        drop(recorded(directory.path(), 5));
        let kick = directory.path().join("kick.wav");
        assert_eq!(reader::read(&kick).data_bytes, 0);
        open(directory.path());
        assert_samples(&kick, &[SAMPLE; 5]);
    }

    #[test]
    fn tracks_of_different_lengths_become_equal_with_a_logged_gap() {
        let directory = tempfile::tempdir().unwrap();
        drop(recorded(directory.path(), 6));
        let vocal = directory.path().join("vocal.wav");
        // The cut is in the middle of the third sample.
        let file = Disk.open(&vocal).unwrap();
        file.resize(wav::file_bytes(2) + 1).unwrap();

        let outbox = open(directory.path());
        assert_eq!(outbox.frames(), 6);
        assert_eq!(
            outbox.log().gaps(),
            [Gap {
                offset: 2,
                frames: 4,
                cause: Cause::RecorderStopped,
                exact: true
            }]
        );
        assert_samples(&directory.path().join("kick.wav"), &[SAMPLE; 6]);
        assert_samples(&vocal, &[SAMPLE, SAMPLE, 0, 0, 0, 0]);
    }

    #[test]
    fn files_that_are_shorter_than_the_saved_position_have_a_gap_at_the_end() {
        let directory = tempfile::tempdir().unwrap();
        recorded(directory.path(), 6).sync(started_at()).unwrap();
        for name in names() {
            let file = Disk.open(&directory.path().join(name)).unwrap();
            file.resize(wav::file_bytes(4)).unwrap();
        }
        for _ in 0..2 {
            let outbox = open(directory.path());
            assert_eq!(
                outbox.log().gaps(),
                [Gap {
                    offset: 4,
                    frames: 2,
                    cause: Cause::OutboxFailed,
                    exact: true
                }]
            );
        }
        let want = [SAMPLE, SAMPLE, SAMPLE, SAMPLE, 0, 0];
        assert_samples(&directory.path().join("kick.wav"), &want);
    }

    #[test]
    fn a_gap_that_was_logged_before_the_files_grew_is_not_logged_again() {
        let directory = tempfile::tempdir().unwrap();
        let gap = Gap {
            offset: 6,
            frames: 10,
            cause: Cause::Overrun,
            exact: false,
        };
        recorded(directory.path(), 6).log_gaps(&[gap]).unwrap();
        for _ in 0..2 {
            let outbox = open(directory.path());
            assert_eq!((outbox.frames(), outbox.log().gaps()), (16, &[gap][..]));
        }
    }

    #[test]
    fn files_from_a_start_that_never_finished_are_made_again() {
        let directory = tempfile::tempdir().unwrap();
        let kick = directory.path().join("kick.wav");
        fs::write(&kick, wav::header(RATE, 0)).unwrap();
        open(directory.path());
        assert!(!kick.exists());
    }

    #[test]
    fn audio_that_no_log_explains_is_never_overwritten() {
        let directory = tempfile::tempdir().unwrap();
        let kick = directory.path().join("kick.wav");
        fs::write(&kick, [1; 100]).unwrap();
        let error = Outbox::open(Disk, directory.path(), &names())
            .err()
            .unwrap();
        assert!(
            error.to_string().contains("kick.wav: the file has audio"),
            "got {error}"
        );
        assert_eq!(fs::read(&kick).unwrap(), [1; 100]);
    }

    #[test]
    fn a_finished_file_has_an_even_length_and_can_still_grow() {
        let directory = tempfile::tempdir().unwrap();
        let kick = directory.path().join("kick.wav");
        let mut outbox = recorded(directory.path(), 5);
        outbox.sync(started_at()).unwrap();
        outbox.pad().unwrap();
        assert_eq!(
            fs::metadata(&kick).unwrap().len(),
            reader::read(&kick).claimed_bytes
        );

        let mut outbox = open(directory.path());
        assert_eq!(outbox.frames(), 5);
        outbox.write(5, 1, &[vec![1; 3], vec![1; 3]]).unwrap();
        outbox.sync(started_at()).unwrap();
        assert_samples(&kick, &[SAMPLE; 6]);
    }

    #[test]
    fn the_end_of_the_audio_is_counted_from_the_last_saved_position() {
        let directory = tempfile::tempdir().unwrap();
        let mut outbox = recorded(directory.path(), 48_000);
        // This clock says that a second of audio took three seconds.
        let time = later(started_at(), 3 * 48_000, RATE);
        outbox.sync(time).unwrap();
        let bytes = vec![1; 24_000 * 3];
        outbox
            .write(48_000, 24_000, &[bytes.clone(), bytes])
            .unwrap();
        let outbox = open(directory.path());
        assert_eq!(
            outbox.saved_until().unwrap(),
            Some(later(time, 24_000, RATE))
        );
    }

    #[test]
    fn the_end_of_the_audio_is_counted_from_the_start_without_a_saved_position() {
        let directory = tempfile::tempdir().unwrap();
        assert_eq!(open(directory.path()).saved_until().unwrap(), None);
        let outbox = recorded(directory.path(), 24_000);
        assert_eq!(
            outbox.saved_until().unwrap(),
            Some("2026-12-21T19:15:00.5Z".parse().unwrap())
        );
    }

    #[test]
    fn a_disk_that_fills_after_a_write_keeps_the_audio_and_the_time_of_its_end() {
        let directory = tempfile::tempdir().unwrap();
        let disk = LimitedDisk::with_free(1_000_000);
        let mut outbox = Outbox::open(disk.clone(), directory.path(), &names()).unwrap();
        outbox
            .start(Start {
                started_at: started_at(),
                sample_rate: RATE,
                clock: None,
            })
            .unwrap();
        outbox.write(0, 2, &[vec![1; 6], vec![1; 6]]).unwrap();
        disk.free.set(0);
        let time = later(started_at(), 48_000, RATE);
        outbox.sync(time).unwrap();
        assert_eq!(open(directory.path()).saved_until().unwrap(), Some(time));
        assert_samples(&directory.path().join("vocal.wav"), &[SAMPLE; 2]);
    }

    #[test]
    fn a_long_file_keeps_its_audio_when_it_becomes_rf64() {
        let directory = tempfile::tempdir().unwrap();
        let kick = directory.path().join("kick.wav");
        let mut outbox = recorded(directory.path(), 4);
        // The first offset ends below 4 GiB, and the second passes it.
        let before = 1_431_655_700;
        for offset in [before, before + 1000] {
            let gap = offset - outbox.frames();
            outbox
                .log_gaps(&[Gap {
                    offset: outbox.frames(),
                    frames: gap,
                    cause: Cause::SignalLost,
                    exact: false,
                }])
                .unwrap();
            outbox.write(offset, 2, &[vec![1; 6], vec![1; 6]]).unwrap();
            outbox.sync(started_at()).unwrap();
            let wav = reader::read(&kick);
            assert_eq!(wav.data_bytes, (offset + 2) * 3);
            assert_eq!(wav.id == "RF64", offset != before);
        }
        let file = fs::File::open(&kick).unwrap();
        let mut first = [0; 12];
        std::os::unix::fs::FileExt::read_exact_at(&file, &mut first, wav::HEADER_BYTES).unwrap();
        assert_eq!(first, [1; 12]);
        // The silence takes no space.
        let used = std::os::unix::fs::MetadataExt::blocks(&file.metadata().unwrap()) * 512;
        assert!(used < 1024 * 1024, "the file takes {used} bytes");
    }
}
