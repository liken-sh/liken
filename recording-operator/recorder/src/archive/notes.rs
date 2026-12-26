//! The MIDI files of a session.
//!
//! The audio comes first, so nothing here can hold it up. After that, the run
//! fails only when another run can save more:
//!
//! - Without a log there is nothing to save. The report says so.
//! - A log that the outbox can't read, or a file that the archive doesn't
//!   take, fails the run. The log stays in the outbox for the next one.
//! - A log with broken lines makes a file of all the others. The archive gets
//!   the log too, because a later release or a person may read more of it.

use std::io::{self, BufWriter};

use super::Archiver;
use crate::copy::{self, Output};
use crate::notes::FILE_NAME;
use crate::notes::score::{self, Fault};
use crate::report::{Notes, Reason};
use crate::session::Instrument;
use crate::summary::{Audio, NotesSum, NotesSums, Sum};
use crate::volume::sync_directory;

/// How much of a MIDI file goes to the archive with one write.
const OUTPUT_BYTES: usize = 256 * 1024;

/// Why an instrument's file isn't in the archive as it should be.
enum Trouble {
    /// The archive refused it. The run fails, and another one tries again.
    Archive(Reason, String),
    /// The notes are missing or changed, and no run can change that.
    Notes(Reason, String),
    /// The log is good, and the format can't have it.
    Format(String),
}

/// What the outbox has of the notes.
enum Log {
    Missing,
    /// The outbox failed to read it.
    Failed(String),
    /// It has this many broken lines.
    Read(u64),
}

impl Archiver<'_> {
    /// Archives the notes of each instrument, and the log when the files don't
    /// have all of it. `sums` has the files that an
    /// earlier run archived, and gets the ones of this run.
    pub(super) fn archive_notes(&mut self, audio: &Audio, sums: &mut NotesSums) {
        let session = self.session;
        if session.instruments.is_empty() {
            return;
        }
        let log = match score::broken_lines(&self.source.join(FILE_NAME)) {
            Ok(None) => Log::Missing,
            Ok(Some(broken)) => Log::Read(broken),
            Err(error) => {
                let message = format!("reading {FILE_NAME}: {error}");
                let name = FILE_NAME.to_owned();
                self.fail(Some(name), Reason::OutboxFailed, message.clone());
                Log::Failed(message)
            }
        };
        let mut keeps_log = matches!(log, Log::Read(1..));
        for instrument in &session.instruments {
            let name = instrument.file_name();
            let mut report = Notes {
                instrument: instrument.name.clone(),
                ..Notes::default()
            };
            match self.archive_instrument(instrument, audio, sums.get(&name), &log) {
                Ok((sum, warning)) => {
                    (report.count, report.lost) = (sum.count, sum.lost);
                    report.message = warning;
                    self.report.archived.push(name.clone());
                    sums.insert(name, sum);
                }
                Err(Trouble::Archive(reason, message)) => {
                    // `failed` has the message, and a report has little
                    // space.
                    report.reason = Some(reason);
                    self.fail(Some(name), reason, message);
                }
                Err(Trouble::Notes(reason, message)) => {
                    eprintln!("recorder: {}: {message}", instrument.name);
                    (report.reason, report.message) = (Some(reason), Some(message));
                }
                Err(Trouble::Format(message)) => {
                    eprintln!("recorder: {}: {message}", instrument.name);
                    (report.reason, report.message) = (Some(Reason::CopyFailed), Some(message));
                    keeps_log = true;
                }
            }
            self.report.notes.push(report);
        }
        if keeps_log {
            let name = FILE_NAME.to_owned();
            match self.archive_track(&name, audio) {
                Ok(_) => self.report.archived.push(name),
                Err((reason, message)) => self.fail(Some(name), reason, message),
            }
        }
    }

    /// Returns what the archive has, and what a person should know about it.
    fn archive_instrument(
        &mut self,
        instrument: &Instrument,
        audio: &Audio,
        earlier: Option<&NotesSum>,
        log: &Log,
    ) -> Result<(NotesSum, Option<String>), Trouble> {
        let name = instrument.file_name();
        let target = self.target.join(&name);
        let failed = |doing: &str| {
            let doing = format!("{doing} {name}");
            move |error: io::Error| {
                Trouble::Archive(Reason::CopyFailed, format!("{doing}: {error}"))
            }
        };
        // The file is smaller than a track, so this reads all of it.
        let archived = match copy::hash_from_storage(&target) {
            Ok(sha) => Some(sha),
            Err(error) if error.kind() == io::ErrorKind::NotFound => None,
            Err(error) => return Err(failed("verifying")(error)),
        };
        if let (Some(earlier), Some(archived)) = (earlier, archived)
            && copy::to_hex(&archived) == earlier.sum.sha256
        {
            return Ok((earlier.clone(), warning(0, log)));
        }
        let broken = match log {
            Log::Read(broken) => *broken,
            Log::Failed(message) => {
                return Err(Trouble::Notes(Reason::OutboxFailed, message.clone()));
            }
            Log::Missing => {
                let (reason, message) = match (earlier, archived) {
                    (Some(_), Some(_)) => (Reason::NameConflict, self.conflict(&name)),
                    (Some(_), None) => {
                        let message = format!("the archive has no {name} any more");
                        (Reason::Missing, message)
                    }
                    (None, _) => (Reason::Missing, "no recorder saved any notes".to_owned()),
                };
                return Err(Trouble::Notes(reason, message));
            }
        };
        let make = |out: io::Result<Output>| {
            let mut out = BufWriter::with_capacity(OUTPUT_BYTES, out.map_err(failed("writing"))?);
            let path = self.source.join(FILE_NAME);
            let (rate, frames) = (audio.sample_rate, audio.frames);
            let score = score::write(&path, instrument, rate, frames, &mut out).map_err(
                |fault| match fault {
                    Fault::Log(error) => {
                        let message = format!("reading {FILE_NAME}: {error}");
                        Trouble::Archive(Reason::OutboxFailed, message)
                    }
                    Fault::Output(error) => failed("writing")(error),
                    Fault::Format(message) => Trouble::Format(message),
                },
            )?;
            let out = out.into_inner().map_err(|error| error.into_error());
            let (sha, bytes) = out.and_then(Output::finish).map_err(failed("writing"))?;
            Ok((score, sha, bytes))
        };
        let partial = self.target.join(format!(".{name}.partial"));
        let (score, sha, bytes) = match archived {
            // An earlier run ended before it wrote the summary.
            Some(archived) => {
                let made = make(Ok(Output::nowhere()))?;
                if made.1 != archived {
                    return Err(Trouble::Archive(Reason::NameConflict, self.conflict(&name)));
                }
                copy::remove_if_exists(&partial).map_err(failed("cleaning up after"))?;
                made
            }
            None => make(Output::create(&partial))
                .and_then(|made| {
                    self.place(made.1, &partial, &target, &name)
                        .map_err(|(reason, message)| Trouble::Archive(reason, message))?;
                    Ok(made)
                })
                .inspect_err(|_| {
                    // A part of a file would keep space that the next run
                    // needs.
                    let _ = copy::remove_if_exists(&partial);
                })?,
        };
        (self.step)();
        sync_directory(&self.target).map_err(failed("syncing the directory of"))?;
        (self.step)();
        let sum = NotesSum {
            count: score.count,
            // Nobody knows whose a broken line was, so each instrument has it.
            lost: score.lost + broken,
            sum: Sum {
                bytes,
                sha256: copy::to_hex(&sha),
            },
        };
        Ok((sum, warning(score.outside, log)))
    }
}

fn warning(outside: u64, log: &Log) -> Option<String> {
    let broken = match log {
        Log::Read(broken) => *broken,
        Log::Missing | Log::Failed(_) => 0,
    };
    let parts = [
        (outside, "notes came while no audio was saved"),
        (
            broken,
            "lines of the log are broken, and notes.jsonl has them",
        ),
    ];
    let parts: Vec<String> = parts
        .iter()
        .filter(|(count, _)| *count > 0)
        .map(|(count, what)| format!("{count} {what}"))
        .collect();
    (!parts.is_empty()).then(|| parts.join(", and "))
}

#[cfg(test)]
mod tests;
