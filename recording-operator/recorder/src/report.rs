//! The JSON report of an archive or discard run, which the operator reads
//! from the termination message of the `Job`'s container.

use jiff::Timestamp;
use serde::{Deserialize, Serialize};

/// The kubelet keeps this many bytes of a termination message. It cuts a
/// longer one, which would no longer be JSON.
pub const MOST_BYTES: usize = 4096;

/// Why something wasn't archived.
#[derive(Clone, Copy, Debug, Deserialize, Eq, PartialEq, Serialize)]
pub enum Reason {
    /// Another process has the session's directory in the outbox.
    OutboxLocked,
    /// The session's directory can't be read or repaired.
    OutboxFailed,
    /// Reading, writing, or naming a file failed.
    CopyFailed,
    /// The archive returned other bytes than were written.
    VerifyFailed,
    /// The archive has a different file with this name.
    NameConflict,
    /// The file, or the whole session, is neither in the outbox nor in the
    /// archive.
    Missing,
    /// The session's directory in the outbox has a file that isn't one of
    /// the session's tracks. The run leaves it there.
    UnknownFile,
}

impl Reason {
    /// Whether another run can succeed without a person's help.
    pub fn can_retry(self) -> bool {
        !matches!(self, Self::NameConflict | Self::Missing | Self::UnknownFile)
    }
}

#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Failure {
    /// Absent when the failure is about the whole session.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub file: Option<String>,
    pub reason: Reason,
    pub message: String,
}

/// What became of the notes of one instrument.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Notes {
    pub instrument: String,
    /// The notes in the MIDI file.
    pub count: u64,
    /// How many times the recorder lost something.
    pub lost: u64,
    /// Why the archive has no MIDI file, or not the one that a run put there.
    /// Absent when it has.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub reason: Option<Reason>,
    /// The same for a person, or what the file doesn't have.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Report {
    pub directory: String,
    /// Whether the archive has the whole session: this run checked every
    /// track and the summary there, and nothing failed. The operator
    /// needs this to confirm the session, because `archived` can be
    /// shortened.
    pub complete: bool,
    /// Absent when the session never recorded any audio.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub started_at: Option<Timestamp>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sample_rate: Option<u32>,
    /// The length of every track, including the silence of the gaps.
    pub frames: u64,
    pub gaps: u64,
    pub gap_frames: u64,
    /// Every file that is in the archive now and was verified, by this
    /// run or an earlier one.
    pub archived: Vec<String>,
    pub failed: Vec<Failure>,
    /// One entry for each instrument. Absent when the session has none.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub notes: Vec<Notes>,
    /// True when the report leaves out some files or part of a message,
    /// because it would be too long.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub shortened: bool,
}

impl Report {
    /// The exit status of the run: 0 when everything is archived, 3 when
    /// only a person can fix what's left, and 1 when another run can.
    pub fn exit_status(&self) -> u8 {
        if self.failed.is_empty() {
            0
        } else if self.failed.iter().any(|failure| failure.reason.can_retry()) {
            1
        } else {
            3
        }
    }

    /// The report as JSON that fits in a termination message. The
    /// failures matter most, so the names of the archived files go first.
    /// Only the lists get shorter. The operator needs every other
    /// field, whatever the length of the lists.
    pub fn to_termination_message(&self) -> String {
        let mut report = self.clone();
        let mut json = to_json(&report);
        let mut longest = 200;
        while json.len() > MOST_BYTES {
            report.shortened = true;
            if longest > 0 {
                for failure in &mut report.failed {
                    shorten(&mut failure.message, longest);
                }
                for message in report.notes.iter_mut().filter_map(|n| n.message.as_mut()) {
                    shorten(message, longest);
                }
                longest /= 2;
            } else if report.archived.pop().is_none()
                && report.notes.pop().is_none()
                && report.failed.pop().is_none()
            {
                break;
            }
            json = to_json(&report);
        }
        json
    }
}

fn to_json(report: &Report) -> String {
    // Every field has a type that JSON can hold.
    serde_json::to_string(report).unwrap_or_default()
}

/// Cuts the middle out of a long message. The operation is at its start
/// and the cause is at its end.
fn shorten(message: &mut String, characters: usize) {
    let count = message.chars().count();
    if count > characters {
        let half = characters / 2;
        let start: String = message.chars().take(half).collect();
        let end: String = message.chars().skip(count - half).collect();
        *message = format!("{start}...{end}");
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_example_reports_are_what_the_recorder_writes() {
        for (example, status) in [
            (include_str!("../testdata/report.json"), 0),
            (include_str!("../testdata/report-failed.json"), 3),
            (include_str!("../testdata/report-empty.json"), 0),
            (include_str!("../testdata/report-notes.json"), 0),
            (include_str!("../testdata/report-discard.json"), 0),
        ] {
            let report: Report = serde_json::from_str(example).unwrap();
            assert_eq!(format!("{}\n", report.to_termination_message()), example);
            assert_eq!(report.exit_status(), status);
        }
    }

    fn failure(name: usize, reason: Reason) -> Failure {
        Failure {
            file: Some(format!("{name:060}.wav")),
            reason,
            message: format!("copying {}: No space left on device", "x".repeat(500)),
        }
    }

    #[test]
    fn a_run_that_can_succeed_later_has_another_exit_status_than_one_that_cannot() {
        let status = |reasons: &[Reason]| {
            Report {
                failed: reasons.iter().map(|reason| failure(0, *reason)).collect(),
                ..Report::default()
            }
            .exit_status()
        };
        assert_eq!(status(&[Reason::NameConflict, Reason::Missing]), 3);
        assert_eq!(status(&[Reason::NameConflict, Reason::CopyFailed]), 1);
    }

    #[test]
    fn a_report_of_many_files_still_fits_and_is_still_json() {
        for tracks in [10, 32, 128] {
            let report = Report {
                archived: (0..tracks).map(|n| format!("{n:060}.wav")).collect(),
                failed: (0..tracks)
                    .map(|n| failure(n, Reason::CopyFailed))
                    .collect(),
                notes: (0..tracks)
                    .map(|n| Notes {
                        instrument: format!("{n:060}"),
                        message: Some("x".repeat(500)),
                        ..Notes::default()
                    })
                    .collect(),
                ..Report::default()
            };
            let message = report.to_termination_message();
            assert!(message.len() <= MOST_BYTES, "{} bytes", message.len());
            let read: Report = serde_json::from_str(&message).unwrap();
            assert!(read.shortened && !read.failed.is_empty());
            assert_eq!(read.failed[0].file, report.failed[0].file);
        }
    }

    #[test]
    fn a_long_message_keeps_its_start_and_its_cause() {
        let mut message = failure(0, Reason::CopyFailed).message;
        shorten(&mut message, 60);
        assert!(message.starts_with("copying x"), "got {message}");
        assert!(
            message.ends_with("x: No space left on device"),
            "got {message}"
        );
    }
}
