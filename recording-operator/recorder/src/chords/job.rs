//! `recorder name-chords`: the chords of a session that is in the archive.
//!
//! It runs in a Job of its own after the archive has the session. It only reads the tracks, and it
//! writes `chords.yaml`. The names are the ones of a person who hears a song some seconds late,
//! because the net has all of the sound. The file has only what the finder is sure of.

use std::fs;
use std::io::{self, ErrorKind, Read};
use std::path::{Component, Path, PathBuf};
use std::sync::Arc;
use std::time::Instant;

use chord_ear::net::Model;
use serde::{Deserialize, Serialize};

use super::file::{ChordFile, Input, Session};
use super::folder::Folder;
use super::stretch::{self, Failure as NoChords};
use super::track::{Fault, Stretch, TrackError};
use super::{count, model};
use crate::report::{self, Failure, Reason};
use crate::summary::{CHORDS_FILE_NAME, FILE_NAME};

/// The arguments of `recorder name-chords`.
#[derive(Clone, Debug, PartialEq)]
pub struct Flags {
    pub archive: PathBuf,
    /// The directory of the session in the archive, and the uid of its Recording.
    pub directory: String,
    pub uid: String,
    /// The directory of another net than the program's own.
    pub model: Option<PathBuf>,
    pub inputs: Vec<Input>,
    /// Where the kubelet reads the report.
    pub report: PathBuf,
}

impl Flags {
    pub fn parse(arguments: &[String]) -> Result<Self, String> {
        let mut flags = Self {
            archive: "/archive".into(),
            directory: String::new(),
            uid: String::new(),
            model: None,
            inputs: Vec::new(),
            report: "/dev/termination-log".into(),
        };
        let known = [
            "--archive",
            "--directory",
            "--uid",
            "--model",
            "--input",
            "--report",
        ];
        for argument in super::command::pairs(arguments, &known) {
            let (name, value) = argument?;
            match name {
                "--archive" => flags.archive = value.into(),
                "--directory" => flags.directory = value.to_owned(),
                "--uid" => flags.uid = value.to_owned(),
                "--model" => flags.model = Some(value.into()),
                "--input" => flags.inputs.push(input(value)?),
                _ => flags.report = value.into(),
            }
        }
        if !is_local(&flags.directory) || flags.uid.is_empty() || flags.inputs.is_empty() {
            return Err(format!(
                "the arguments of name-chords are {arguments:?}, want --directory and --uid once, and --input for each input"
            ));
        }
        Ok(flags)
    }
}

/// Whether a path has a name and leads nowhere above.
fn is_local(path: &str) -> bool {
    let mut depth = 0;
    let stays = Path::new(path).components().all(|part| {
        depth += match part {
            Component::Normal(_) => 1,
            Component::CurDir => 0,
            Component::ParentDir => -1,
            _ => return false,
        };
        depth >= 0
    });
    !path.is_empty() && stays
}

/// Reads a name and its tracks, such as `piano=piano-left,piano-right`.
fn input(text: &str) -> Result<Input, String> {
    let (name, tracks) = text.split_once('=').unwrap_or((text, ""));
    let tracks: Vec<String> = tracks.split(',').map(str::to_owned).collect();
    if name.is_empty() || !tracks.iter().all(|track| is_name(track)) {
        return Err(format!(
            "--input: got {text:?}, want a name, an equals sign, and tracks, such as piano=piano-left,piano-right"
        ));
    }
    Ok(Input {
        name: name.to_owned(),
        tracks,
    })
}

/// Whether a text is a DNS label, as the name of a track.
pub fn is_name(text: &str) -> bool {
    let is_edge = |each: Option<u8>| {
        each.is_some_and(|each| each.is_ascii_lowercase() || each.is_ascii_digit())
    };
    let bytes = text.as_bytes();
    bytes.len() <= 63
        && is_edge(bytes.first().copied())
        && is_edge(bytes.last().copied())
        && bytes
            .iter()
            .all(|&each| is_edge(Some(each)) || each == b'-')
}

/// The termination message. Its failures have the form and the reasons of the archive's report.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Report {
    /// The name of the net that named the chords. Absent when there is no file.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    /// Why it isn't the net of `--model`.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub model_failure: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub failed: Vec<Failure>,
}

impl Report {
    /// The exit status of the run, which means the same as the one of `archive`.
    pub fn exit_status(&self) -> u8 {
        match self.failed.first() {
            None => 0,
            Some(failure) if failure.reason.can_retry() => 1,
            Some(_) => 3,
        }
    }

    /// The report as JSON that fits in a termination message.
    pub fn to_termination_message(&self) -> String {
        let mut report = self.clone();
        let mut longest = report::MOST_BYTES / 2;
        loop {
            // Every field has a type that JSON can hold.
            let json = serde_json::to_string(&report).unwrap_or_default();
            if json.len() <= report::MOST_BYTES || longest == 0 {
                return json;
            }
            let messages = report.failed.iter_mut().map(|failure| &mut failure.message);
            for text in messages.chain(&mut report.model_failure) {
                cut(text, longest);
            }
            longest /= 2;
        }
    }
}

/// Cuts a text to some bytes, and never splits a character.
pub fn cut(text: &mut String, longest: usize) {
    const DOTS: &str = "...";
    if text.len() > longest {
        text.truncate(text.floor_char_boundary(longest.saturating_sub(DOTS.len())));
        text.push_str(DOTS);
    }
}

/// Writes the file, and returns the report. `log` gets a line for each step.
pub fn run(flags: &Flags, log: impl Fn(&str)) -> Report {
    let (model, model_failure) = model::load(flags.model.as_deref());
    if let Some(failure) = &model_failure {
        log(&format!(
            "can't use the model, so it takes its own: {failure}"
        ));
    }
    let mut report = Report {
        model_failure,
        ..Report::default()
    };
    match write(flags, &model, &log) {
        Ok(name) => report.model = name,
        Err(failure) => {
            log(&failure.message);
            report.failed.push(failure);
        }
    }
    report
}

fn failure(file: &str, reason: Reason, message: String) -> Failure {
    Failure {
        file: Some(file.to_owned()),
        reason,
        message,
    }
}

/// Something that another run can do.
fn failed(what: String) -> impl Fn(io::Error) -> Failure {
    move |error| {
        let message = format!("{what}: {error}");
        failure(CHORDS_FILE_NAME, Reason::CopyFailed, message)
    }
}

/// Returns the name of the net that the file has.
fn write(flags: &Flags, model: &Arc<Model>, log: &impl Fn(&str)) -> Result<String, Failure> {
    let folder = open(flags)?;
    let session = read_session(&folder, flags)?;
    if let Some(name) = written(&folder, flags)? {
        return Ok(name);
    }
    let mut inputs = Vec::new();
    for input in &flags.inputs {
        let began = Instant::now();
        let stretch = Stretch {
            tracks: input.tracks.clone(),
            rate: session.sample_rate,
            from: 0,
            frames: session.frames,
        };
        let chords = stretch::chords(&folder, &stretch, None, model, || true).map_err(no_chords)?;
        let named = chords.iter().filter(|chord| chord.name.is_some()).count();
        log(&format!(
            "found {} of {} in {:.3} s",
            count(named, "chord"),
            input.name,
            began.elapsed().as_secs_f64()
        ));
        inputs.push((input.clone(), chords));
    }
    let file = ChordFile {
        session,
        model: model.name.clone(),
        inputs,
    };
    file.write(&folder)
        .map_err(failed(format!("writing {CHORDS_FILE_NAME}")))?;
    Ok(file.model)
}

/// Says what a track that can't be read means for an archive. Nobody writes these tracks any more,
/// so one that isn't there or that is too short needs a person.
fn no_chords(why: NoChords) -> Failure {
    let TrackError { file, fault } = match why {
        NoChords::Track(error) => error,
        NoChords::Ear(message) => {
            return failure(CHORDS_FILE_NAME, Reason::CopyFailed, message);
        }
        NoChords::Stopped => {
            return failure(
                CHORDS_FILE_NAME,
                Reason::CopyFailed,
                "it was stopped".into(),
            );
        }
    };
    match fault {
        Fault::Volume(error) if error.kind() == ErrorKind::NotFound => {
            failure(&file, Reason::Missing, format!("the archive has no {file}"))
        }
        Fault::NoTrack(_) | Fault::Short { .. } => {
            let message = format!("{file} isn't the track that session.yaml describes: {fault}");
            failure(&file, Reason::NameConflict, message)
        }
        Fault::Volume(_) => {
            let message = TrackError {
                file: file.clone(),
                fault,
            }
            .to_string();
            failure(&file, Reason::CopyFailed, message)
        }
    }
}

fn no_session(directory: &str) -> Failure {
    let message = format!("the archive has no {directory}/{FILE_NAME}");
    failure(FILE_NAME, Reason::Missing, message)
}

/// Opens the session's directory. A link in the archive can't lead out of it.
fn open(flags: &Flags) -> Result<Folder, Failure> {
    let archive = Folder::open(&flags.archive).map_err(failed("opening the archive".into()))?;
    let directory = &flags.directory;
    archive
        .folder(directory)
        .map_err(|error| match error.kind() {
            ErrorKind::NotFound => no_session(directory),
            _ => failed(format!("opening {directory}"))(error),
        })
}

/// Returns a file of the session's directory, or `None` when it isn't there.
fn contents(folder: &Folder, name: &str) -> Result<Option<Vec<u8>>, Failure> {
    let read = || -> io::Result<Vec<u8>> {
        let mut body = Vec::new();
        folder.open_file(name)?.read_to_end(&mut body)?;
        Ok(body)
    };
    match read() {
        Ok(body) => Ok(Some(body)),
        Err(error) if error.kind() == ErrorKind::NotFound => Ok(None),
        Err(error) => Err(failed(format!("reading {name}"))(error)),
    }
}

fn read_session(folder: &Folder, flags: &Flags) -> Result<Session, Failure> {
    let Flags { directory, uid, .. } = flags;
    let body = contents(folder, FILE_NAME)?.ok_or_else(|| no_session(directory))?;
    let conflict = |message| failure(FILE_NAME, Reason::NameConflict, message);
    let lacks = |why: &str| {
        conflict(format!(
            "{directory}/{FILE_NAME} doesn't have the sample rate and the length of the tracks ({why})"
        ))
    };
    let session: Session =
        serde_yaml_ng::from_slice(&body).map_err(|error| lacks(&error.to_string()))?;
    if session.sample_rate == 0 {
        return Err(lacks("sampleRate is missing"));
    }
    if session.uid != *uid {
        return Err(conflict(format!(
            "{directory} belongs to the Recording with uid {}, and this one has uid {uid}",
            session.uid
        )));
    }
    Ok(session)
}

/// Returns the model of a file that an earlier pod of the Job finished, and `None` when there is
/// no file. A file of anybody else stays as it is.
fn written(folder: &Folder, flags: &Flags) -> Result<Option<String>, Failure> {
    #[derive(Default, Deserialize)]
    #[serde(default)]
    struct Written {
        uid: String,
        model: String,
    }
    let Some(body) = contents(folder, CHORDS_FILE_NAME)? else {
        return Ok(None);
    };
    match serde_yaml_ng::from_slice::<Written>(&body) {
        Ok(written) if written.uid == flags.uid => {
            Ok(Some(written.model).filter(|model| !model.is_empty()))
        }
        _ => Err(failure(
            CHORDS_FILE_NAME,
            Reason::NameConflict,
            format!(
                "the archive already has a different file at {}/{CHORDS_FILE_NAME}",
                flags.directory
            ),
        )),
    }
}

/// Runs the command, leaves the report for the kubelet, and returns the exit status.
pub fn name_chords(arguments: &[String]) -> u8 {
    let log = |line: &str| eprintln!("name-chords: {line}");
    let (message, path, status) = match Flags::parse(arguments) {
        Ok(flags) => {
            let report = run(&flags, log);
            let message = report.to_termination_message();
            (message, flags.report, report.exit_status())
        }
        Err(mut message) => {
            cut(&mut message, report::MOST_BYTES);
            (message, "/dev/termination-log".into(), 2)
        }
    };
    println!("{message}");
    if let Err(error) = fs::write(path, &message) {
        log(&format!("writing the report: {error}"));
    }
    status
}
