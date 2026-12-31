//! `recorder archive`: moves a finished session from the outbox to the
//! archive.
//!
//! A crash can stop this between any two steps. At each of those moments
//! every track has a whole copy in the outbox or in the archive, and the
//! next run continues from what it finds. No file records the progress,
//! because such a file could disagree with the tracks.
//!
//! The local files go only after the summary is in the archive. The summary
//! has their hashes, and a hash of the archived file would prove nothing,
//! because that file could have changed by then.
//!
//! The MIDI files come after the tracks, in [`notes`].

mod notes;

use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};

use crate::copy::{self, Naming, Sha};
use crate::gaps;
use crate::lock::{self, Lock};
use crate::outbox::{Outbox, POSITION_FILE_NAME};
use crate::overview;
use crate::report::{Failure, Reason, Report};
use crate::session::Session;
use crate::summary::{self, Alignment, Audio, CHORDS_FILE_NAME, Earlier, NotesSums, Sum, Sums};
use crate::volume::{Disk, sync_directory};
use crate::wav;

/// Archives a session, and reports what happened to each file.
pub fn run(session: &Session, outbox: &Path, archive: &Path) -> Report {
    let mut archiver = Archiver {
        session,
        source: outbox.join(&session.uid),
        root: archive.to_owned(),
        target: archive.join(&session.directory),
        naming: Naming::Rename,
        pause: &mut lock::pause,
        step: &mut || (),
        report: Report {
            directory: session.directory.clone(),
            ..Report::default()
        },
    };
    archiver.run();
    archiver.report
}

/// Checks a track that an earlier run archived, without the local file to
/// compare it with.
///
/// That run compared every byte before it deleted the local file. What
/// this can still find is a file that something shortened or replaced
/// since then, by its length and its header, which follow from the
/// summary. It doesn't find other bytes in the audio. Finding those would
/// mean reading the whole session again for each new marker.
fn check_archived(target: &Path, audio: &Audio) -> io::Result<Result<(), String>> {
    let want_bytes = wav::file_bytes(audio.frames) + wav::padding_bytes(audio.frames);
    let mut file = fs::File::open(target)?;
    let bytes = file.metadata()?.len();
    if bytes != want_bytes {
        return Ok(Err(format!("got {bytes} bytes, want {want_bytes} bytes")));
    }
    let want = wav::header(audio.sample_rate, audio.frames);
    let mut header = [0; wav::HEADER_BYTES as usize];
    file.read_exact(&mut header)?;
    if header != want {
        return Ok(Err(format!(
            "its header isn't the one of {} frames at {} Hz",
            audio.frames, audio.sample_rate
        )));
    }
    Ok(Ok(()))
}

/// Returns the sum of a file with chords, or `None` when it's the file of
/// another session. A person may have changed it, so this looks only for the
/// `uid`, which is among the first lines.
fn chords_of(path: &Path, uid: &str) -> io::Result<Option<Sum>> {
    let mut start = Vec::new();
    let file = fs::File::open(path)?;
    let bytes = file.metadata()?.len();
    file.take(4096).read_to_end(&mut start)?;
    let uid = format!("uid: {uid}");
    if !String::from_utf8_lossy(&start).lines().any(|l| l == uid) {
        eprintln!("recorder: {CHORDS_FILE_NAME} belongs to another session");
        return Ok(None);
    }
    let sha256 = copy::to_hex(&copy::hash_file(path)?);
    Ok(Some(Sum { bytes, sha256 }))
}

struct Archiver<'a> {
    session: &'a Session,
    source: PathBuf,
    root: PathBuf,
    target: PathBuf,
    naming: Naming,
    pause: &'a mut dyn FnMut(),
    /// Runs between every two changes to the files. A test stops the run
    /// there.
    step: &'a mut dyn FnMut(),
    report: Report,
}

impl Archiver<'_> {
    fn run(&mut self) {
        self.archive_session();
        // Every track, and the summary, is either in `archived` or in
        // `failed`. A session without audio has neither.
        self.report.complete = self.report.failed.is_empty();
    }

    fn archive_session(&mut self) {
        // A session that recorded nothing has a directory too, because the
        // recorder creates it first. So without one, either an earlier run
        // archived the session, or this is the wrong volume. Creating it
        // here would make the second case look like a session without audio.
        let lock = match Lock::acquire(&self.source, self.pause) {
            Ok(Some(lock)) => Some(lock),
            Ok(None) => {
                let message = lock::held_message(&self.source);
                return self.fail(None, Reason::OutboxLocked, message);
            }
            Err(error) if error.kind() == io::ErrorKind::NotFound => None,
            Err(error) => {
                let message = format!("locking {}: {error}", self.source.display());
                return self.fail(None, Reason::OutboxFailed, message);
            }
        };
        (self.step)();
        // This comes first, because no track may go to the directory of
        // another session.
        let earlier = match self.earlier_summary() {
            Ok(earlier) => earlier,
            Err(failure) => return self.report.failed.push(failure),
        };
        if lock.is_none() {
            return match earlier {
                Some(earlier) => self.archive(&earlier.audio, earlier.sums, earlier.notes),
                None => {
                    let message = format!(
                        "the outbox has no {}, and the archive has no {} of this session",
                        self.source.display(),
                        summary::FILE_NAME
                    );
                    self.fail(None, Reason::Missing, message);
                }
            };
        }
        let (earlier, sums, notes) = match earlier {
            Some(earlier) => (Some(earlier.audio), earlier.sums, earlier.notes),
            None => (None, Sums::new(), NotesSums::new()),
        };
        let audio = match self.repair() {
            // The first summary decides the end of the audio, also when it
            // has none. The offsets of its markers depend on that end, and
            // `remove_outbox` can have deleted the position while the log
            // is still there.
            Ok(Some(audio)) => Some(Audio {
                ended_at: earlier.map_or(audio.ended_at, |earlier| earlier.ended_at),
                ..audio
            }),
            Ok(None) => earlier,
            Err(error) => return self.fail(None, Reason::OutboxFailed, error.to_string()),
        };
        // Without any audio there are no tracks, and nothing to describe.
        if let Some(audio) = audio {
            self.archive(&audio, sums, notes);
        }
        if let Err(error) = self.find_unknown_files() {
            return self.fail(None, Reason::OutboxFailed, error.to_string());
        }
        if self.report.failed.is_empty()
            && let Err(error) = self.remove_outbox()
        {
            let message = format!("removing {}: {error}", self.source.display());
            self.fail(None, Reason::OutboxFailed, message);
        }
    }

    fn fail(&mut self, file: Option<String>, reason: Reason, message: String) {
        self.report.failed.push(Failure {
            file,
            reason,
            message,
        });
    }

    /// Reads the summary that an earlier run wrote.
    fn earlier_summary(&self) -> Result<Option<Earlier>, Failure> {
        let path = self.target.join(summary::FILE_NAME);
        let failure = |reason, message| Failure {
            file: Some(summary::FILE_NAME.into()),
            reason,
            message,
        };
        let yaml = match fs::read(&path) {
            Ok(yaml) => yaml,
            Err(error) if error.kind() == io::ErrorKind::NotFound => return Ok(None),
            Err(error) => {
                let message = format!("reading {}: {error}", path.display());
                return Err(failure(Reason::CopyFailed, message));
            }
        };
        match summary::parse(&yaml) {
            Ok(earlier) if earlier.uid == self.session.uid => Ok(Some(earlier)),
            Ok(Earlier { uid, .. }) => Err(failure(
                Reason::NameConflict,
                format!(
                    "{} belongs to the Recording with uid {uid}, and this one has uid {}",
                    self.session.directory, self.session.uid
                ),
            )),
            Err(error) => Err(failure(
                Reason::NameConflict,
                format!("{}: {error}", self.conflict(summary::FILE_NAME)),
            )),
        }
    }

    /// Repairs what a crash of the recorder left in the outbox, and
    /// returns what its log says about the audio.
    fn repair(&self) -> io::Result<Option<Audio>> {
        // The other tracks are in the archive already. Opening them here
        // would make new, silent files for them.
        let names: Vec<String> = self
            .session
            .tracks
            .iter()
            .map(|track| track.file_name())
            .filter(|name| self.source.join(name).exists())
            .collect();
        let mut outbox = Outbox::open(Disk, &self.source, &names)?;
        outbox.pad()?;
        outbox.sync_tracks()?;
        let Some(start) = outbox.log().start() else {
            return Ok(None);
        };
        // The archived tracks have the same length, because the first run
        // repaired every track before it archived one.
        let archived = self.session.tracks.iter().filter_map(|track| {
            let metadata = fs::metadata(self.target.join(track.file_name())).ok()?;
            Some(wav::frames_in(metadata.len()))
        });
        let frames = if names.is_empty() {
            archived.max().unwrap_or(0).max(outbox.frames())
        } else {
            outbox.frames()
        };
        Ok(Some(Audio {
            started_at: start.started_at,
            ended_at: outbox.played_at(frames)?,
            sample_rate: start.sample_rate,
            frames,
            gaps: outbox.log().gaps().to_vec(),
        }))
    }

    /// `sums` and `notes` have the sizes and the hashes that an earlier run
    /// recorded.
    fn archive(&mut self, audio: &Audio, mut sums: Sums, mut notes: NotesSums) {
        self.report.started_at = Some(audio.started_at);
        self.report.sample_rate = Some(audio.sample_rate);
        self.report.frames = audio.frames;
        self.report.gaps = audio.gaps.len() as u64;
        self.report.gap_frames = audio.gaps.iter().map(|gap| gap.frames).sum();
        if let Err(error) = self.create_target() {
            let message = format!("creating {}: {error}", self.target.display());
            return self.fail(None, Reason::CopyFailed, message);
        }
        (self.step)();
        let mut copied = Vec::new();
        for track in &self.session.tracks {
            let name = track.file_name();
            match self.archive_track(&name, audio) {
                Ok(sum) => {
                    if let Some(sum) = sum {
                        sums.insert(name.clone(), sum);
                        copied.push(name.clone());
                    }
                    self.report.archived.push(name);
                }
                Err((reason, message)) => self.fail(Some(name), reason, message),
            }
        }
        self.archive_notes(audio, &mut notes);
        self.archive_overview();
        let chords = self.chords();
        if chords.is_some() {
            self.report.archived.push(CHORDS_FILE_NAME.to_owned());
        }
        let name = summary::FILE_NAME.to_owned();
        match self.write_summary(audio, &sums, &notes, chords.as_ref()) {
            Ok(()) => self.report.archived.push(name),
            Err((reason, message)) => return self.fail(Some(name), reason, message),
        }
        for name in copied {
            if let Err(error) = fs::remove_file(self.source.join(&name)) {
                let message = format!("deleting the local copy of {name}: {error}");
                self.fail(Some(name), Reason::CopyFailed, message);
            }
            (self.step)();
        }
    }

    /// Creates the session's directory, and returns when the storage has
    /// it and each directory above it. The archive's root must exist. If a
    /// volume isn't mounted there, the files would go to the container's own
    /// disk and disappear with it.
    fn create_target(&self) -> io::Result<()> {
        fs::read_dir(&self.root)?;
        fs::create_dir_all(&self.target)?;
        for directory in self.target.ancestors().skip(1) {
            sync_directory(directory)?;
            if directory == self.root {
                break;
            }
        }
        Ok(())
    }

    /// Copies the overview beside the tracks. Everything in it is in the audio
    /// too, so a failure never keeps a session from being archived.
    fn archive_overview(&mut self) {
        let name = overview::FILE_NAME;
        let local = self.source.join(name);
        let target = self.target.join(name);
        let partial = self.target.join(format!(".{name}.partial"));
        if target.exists() {
            // A crash can have stopped the last run before it removed this.
            let _ = copy::remove_if_exists(&partial);
        } else if local.exists()
            && let Err((_, message)) = self.copy_track(&local, &partial, &target, name)
        {
            eprintln!("recorder: {message}");
            let _ = copy::remove_if_exists(&partial);
        }
    }

    /// Returns the sum of the file with the session's chords, when the archive
    /// has one. The operator's program writes it after the first run. It can be
    /// made again from the audio, so no fault of it fails a session.
    fn chords(&self) -> Option<Sum> {
        let path = self.target.join(CHORDS_FILE_NAME);
        let sum = chords_of(&path, &self.session.uid);
        sum.unwrap_or_else(|error| {
            if error.kind() != io::ErrorKind::NotFound {
                eprintln!("recorder: reading {CHORDS_FILE_NAME}: {error}");
            }
            None
        })
    }

    /// Returns the sum of the local file, or `None` when an earlier run
    /// deleted that.
    fn archive_track(
        &mut self,
        name: &str,
        audio: &Audio,
    ) -> Result<Option<Sum>, (Reason, String)> {
        let local = self.source.join(name);
        let target = self.target.join(name);
        let partial = self.target.join(format!(".{name}.partial"));
        let failed = |doing: &str| {
            let doing = format!("{doing} {name}");
            move |error: io::Error| (Reason::CopyFailed, format!("{doing}: {error}"))
        };

        let is_archived = target.try_exists().map_err(failed("looking for"))?;
        if !local.try_exists().map_err(failed("looking for"))? {
            if !is_archived {
                let message = format!("{name} is neither in the outbox nor in the archive");
                return Err((Reason::Missing, message));
            }
            return check_archived(&target, audio)
                .map_err(failed("checking"))?
                .map(|()| None)
                .map_err(|difference| {
                    let message = format!("{}: {difference}", self.conflict(name));
                    (Reason::NameConflict, message)
                });
        }
        let bytes = fs::metadata(&local).map_err(failed("reading"))?.len();
        let sha = if is_archived {
            let want = copy::hash_file(&local).map_err(failed("reading"))?;
            let got = copy::hash_from_storage(&target).map_err(failed("verifying"))?;
            if got != want {
                return Err((Reason::NameConflict, self.conflict(name)));
            }
            copy::remove_if_exists(&partial).map_err(failed("cleaning up after"))?;
            want
        } else {
            self.copy_track(&local, &partial, &target, name)
                .inspect_err(|_| {
                    // A part of a copy would keep space that the next run
                    // needs.
                    let _ = copy::remove_if_exists(&partial);
                })?
        };
        (self.step)();
        // The storage must have the new name before the old file goes.
        sync_directory(&self.target).map_err(failed("syncing the directory of"))?;
        (self.step)();
        Ok(Some(Sum {
            bytes,
            sha256: copy::to_hex(&sha),
        }))
    }

    fn copy_track(
        &mut self,
        local: &Path,
        partial: &Path,
        target: &Path,
        name: &str,
    ) -> Result<Sha, (Reason, String)> {
        let copying = |error: io::Error| (Reason::CopyFailed, format!("copying {name}: {error}"));
        let want = copy::copy(local, partial).map_err(copying)?;
        self.place(want, partial, target, name)
    }

    /// Reads a synced copy back, and gives it its name.
    fn place(
        &mut self,
        want: Sha,
        partial: &Path,
        target: &Path,
        name: &str,
    ) -> Result<Sha, (Reason, String)> {
        let copying = |error: io::Error| (Reason::CopyFailed, format!("copying {name}: {error}"));
        (self.step)();
        let got = copy::hash_from_storage(partial).map_err(copying)?;
        if got != want {
            let message = format!("the copy of {name} has other bytes than the original");
            return Err((Reason::VerifyFailed, message));
        }
        (self.step)();
        match copy::rename_without_replacing(partial, target, self.naming, &mut *self.step) {
            Ok(()) => Ok(want),
            Err(error) if error.kind() == io::ErrorKind::AlreadyExists => {
                // An NFS client sends a request again when the answer to it
                // is lost. The server has then done it already, and answers
                // that the name is taken.
                if copy::hash_from_storage(target).map_err(copying)? == want {
                    copy::remove_if_exists(partial).map_err(copying)?;
                    return Ok(want);
                }
                Err((Reason::NameConflict, self.conflict(name)))
            }
            Err(error) => Err((Reason::CopyFailed, format!("naming {name}: {error}"))),
        }
    }

    fn conflict(&self, name: &str) -> String {
        format!(
            "the archive already has a different file at {}/{name}",
            self.session.directory
        )
    }

    /// Replaces the summary in one step, so a reader finds the old one or
    /// the new one. The tracks and the gap log are deleted after this, so
    /// the summary is read back first, like a track.
    fn write_summary(
        &mut self,
        audio: &Audio,
        sums: &Sums,
        notes: &NotesSums,
        chords: Option<&Sum>,
    ) -> Result<(), (Reason, String)> {
        let name = summary::FILE_NAME;
        let writing = |error: io::Error| (Reason::CopyFailed, format!("writing {name}: {error}"));
        let partial = self.target.join(format!(".{name}.partial"));
        let alignment = self.alignment(audio);
        let yaml =
            summary::write(self.session, audio, sums, notes, chords, alignment).map_err(writing)?;
        fs::write(&partial, &yaml).map_err(writing)?;
        fs::File::open(&partial)
            .and_then(|file| file.sync_all())
            .map_err(writing)?;
        (self.step)();
        if copy::hash_from_storage(&partial).map_err(writing)? != copy::hash_bytes(&yaml) {
            let _ = copy::remove_if_exists(&partial);
            let message = format!("the archive returned another {name} than was written");
            return Err((Reason::VerifyFailed, message));
        }
        fs::rename(&partial, self.target.join(name)).map_err(writing)?;
        (self.step)();
        sync_directory(&self.target).map_err(writing)?;
        (self.step)();
        Ok(())
    }

    /// Finds out how the files line up with those of the session that they
    /// should line up with. That session is in the directory above, because its
    /// own run of the archive comes first.
    fn alignment(&self, audio: &Audio) -> Alignment {
        let Some(uid) = &self.session.align_to else {
            return Alignment::None;
        };
        let above = self
            .target
            .parent()
            .and_then(|directory| fs::read(directory.join(summary::FILE_NAME)).ok())
            .and_then(|yaml| summary::parse(&yaml).ok())
            .filter(|session| session.uid == *uid);
        let others = above.as_ref().map(|session| &session.audio.gaps[..]);
        Alignment::new(&audio.gaps, others)
    }

    /// Reports each file in the outbox that no track explains. It could
    /// be audio, so the run never deletes it.
    fn find_unknown_files(&mut self) -> io::Result<()> {
        let mut names: Vec<String> = fs::read_dir(&self.source)?
            .map(|entry| Ok(entry?.file_name().to_string_lossy().into_owned()))
            .collect::<io::Result<_>>()?;
        names.sort();
        let tracks: Vec<String> = self.session.tracks.iter().map(|t| t.file_name()).collect();
        for name in names {
            let own = [
                gaps::FILE_NAME,
                POSITION_FILE_NAME,
                overview::FILE_NAME,
                lock::FILE_NAME,
            ];
            // Without instruments, nothing read the notes, and the archive
            // doesn't have them.
            let is_read = name == crate::notes::FILE_NAME && !self.session.instruments.is_empty();
            if !own.contains(&name.as_str()) && !is_read && !tracks.contains(&name) {
                let message = format!("the outbox has {name}, which isn't a track of the session");
                self.fail(Some(name), Reason::UnknownFile, message);
            }
        }
        Ok(())
    }

    /// Deletes what the outbox still has of the session. The summary has
    /// everything that the gap log said, and the MIDI files what the log of
    /// the notes said.
    fn remove_outbox(&mut self) -> io::Result<()> {
        for name in [
            POSITION_FILE_NAME,
            crate::notes::FILE_NAME,
            overview::FILE_NAME,
            gaps::FILE_NAME,
            lock::FILE_NAME,
        ] {
            copy::remove_if_exists(&self.source.join(name))?;
            (self.step)();
        }
        fs::remove_dir(&self.source)
    }
}

#[cfg(test)]
mod tests;
