//! `session.yaml`, which a person reads next to the tracks.

use std::collections::BTreeMap;
use std::io;

use jiff::Timestamp;
use serde::{Deserialize, Serialize};

use crate::gaps::{Cause, Gap};
use crate::session::{Group, Part, Role, Session, Song, Wiring};
use crate::timeline::Timeline;

/// The name of the summary in the archive directory.
pub const FILE_NAME: &str = "session.yaml";

/// The names of the chords, which another program writes beside the summary.
pub const CHORDS_FILE_NAME: &str = "chords.yaml";

/// What only the recorder knows about a session's audio.
#[derive(Clone, Debug, PartialEq)]
pub struct Audio {
    pub started_at: Timestamp,
    /// The time at which the last frame was played. It's `None` when the
    /// outbox didn't say it, and for a session whose first summary doesn't
    /// have it.
    pub ended_at: Option<Timestamp>,
    pub sample_rate: u32,
    pub frames: u64,
    pub gaps: Vec<Gap>,
}

/// The size and the hash of a track's file, as the outbox had it.
#[derive(Clone, Debug, PartialEq)]
pub struct Sum {
    pub bytes: u64,
    /// In hexadecimal, as `sha256sum` prints it.
    pub sha256: String,
}

/// The sums of a session's tracks, by the names of the files.
pub type Sums = BTreeMap<String, Sum>;

/// The MIDI file of an instrument, as the run that archived it made it.
#[derive(Clone, Debug, PartialEq)]
pub struct NotesSum {
    pub count: u64,
    pub lost: u64,
    pub sum: Sum,
}

/// The MIDI files of a session, by their names.
pub type NotesSums = BTreeMap<String, NotesSum>;

/// What an existing summary says.
#[derive(Debug, PartialEq)]
pub struct Earlier {
    pub uid: String,
    pub audio: Audio,
    pub sums: Sums,
    pub notes: NotesSums,
}

/// The part of an existing summary that a new one keeps. The first
/// archive run deletes the gap log, so a later run, which changes only
/// the markers, reads these values from the summary itself.
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Existing {
    uid: String,
    started_at: Timestamp,
    ended_at: Option<Timestamp>,
    sample_rate: u32,
    frames: u64,
    tracks: Vec<ExistingTrack>,
    gaps: Vec<ExistingGap>,
    #[serde(default)]
    instruments: Vec<ExistingInstrument>,
}

/// Every field is absent when the archive has no MIDI file.
#[derive(Deserialize)]
struct ExistingInstrument {
    file: Option<String>,
    notes: Option<u64>,
    lost: Option<u64>,
    bytes: Option<u64>,
    sha256: Option<String>,
}

#[derive(Deserialize)]
struct ExistingTrack {
    file: String,
    bytes: Option<u64>,
    sha256: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ExistingGap {
    offset_frames: u64,
    length_frames: u64,
    cause: Cause,
    exact: bool,
}

/// Reads what an existing summary says about the audio and the files, and
/// the uid of the session that it describes.
pub fn parse(yaml: &[u8]) -> io::Result<Earlier> {
    let existing: Existing = serde_yaml_ng::from_slice(yaml)
        .map_err(|error| io::Error::new(io::ErrorKind::InvalidData, error.to_string()))?;
    let gaps = existing
        .gaps
        .into_iter()
        .map(|gap| Gap {
            offset: gap.offset_frames,
            frames: gap.length_frames,
            cause: gap.cause,
            exact: gap.exact,
        })
        .collect();
    let audio = Audio {
        started_at: existing.started_at,
        ended_at: existing.ended_at,
        sample_rate: existing.sample_rate,
        frames: existing.frames,
        gaps,
    };
    let sums = existing
        .tracks
        .into_iter()
        .filter_map(|track| {
            let sum = Sum {
                bytes: track.bytes?,
                sha256: track.sha256?,
            };
            Some((track.file, sum))
        })
        .collect();
    let notes = existing
        .instruments
        .into_iter()
        .filter_map(|instrument| {
            let sum = NotesSum {
                count: instrument.notes?,
                lost: instrument.lost?,
                sum: Sum {
                    bytes: instrument.bytes?,
                    sha256: instrument.sha256?,
                },
            };
            Some((instrument.file?, sum))
        })
        .collect();
    Ok(Earlier {
        uid: existing.uid,
        audio,
        sums,
        notes,
    })
}

/// How the files line up with those of the session that `alignTo` names.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum Alignment {
    /// The session file names none.
    None,
    Exact,
    /// An estimate is part of what places the audio, in these files or in the
    /// other ones.
    Approximate,
}

impl Alignment {
    /// The alignment of files with these gaps with files that have the gaps
    /// `others`, or `None` when nobody knows those.
    pub fn new(gaps: &[Gap], others: Option<&[Gap]>) -> Self {
        let exact = |gaps: &[Gap]| gaps.iter().all(|gap| gap.exact);
        if exact(gaps) && others.is_some_and(exact) {
            Self::Exact
        } else {
            Self::Approximate
        }
    }
}

#[derive(Serialize)]
struct ChordsEntry<'a> {
    file: &'a str,
    bytes: u64,
    sha256: &'a str,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Summary<'a> {
    recording: &'a str,
    uid: &'a str,
    studio: &'a str,
    started_at: Timestamp,
    #[serde(skip_serializing_if = "Option::is_none")]
    ended_at: Option<Timestamp>,
    length: String,
    frames: u64,
    sample_rate: u32,
    bit_depth: u32,
    tracks: Vec<TrackEntry<'a>>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    instruments: Vec<InstrumentEntry<'a>>,
    #[serde(skip_serializing_if = "Option::is_none")]
    chords: Option<ChordsEntry<'a>>,
    groups: &'a [Group],
    markers: Vec<MarkerEntry<'a>>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    tempo: Vec<TempoEntry<'a>>,
    #[serde(skip_serializing_if = "Option::is_none")]
    aligned_to: Option<AlignedEntry<'a>>,
    #[serde(skip_serializing_if = "Option::is_none")]
    model: Option<&'a str>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    without: Vec<WithoutEntry<'a>>,
    #[serde(skip_serializing_if = "Option::is_none")]
    song: Option<SongEntry<'a>>,
    gaps: Vec<GapEntry>,
    wiring: &'a Wiring,
}

#[derive(Serialize)]
struct TrackEntry<'a> {
    file: String,
    name: &'a str,
    channel: u32,
    /// Both are absent until the track is archived.
    #[serde(skip_serializing_if = "Option::is_none")]
    bytes: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    sha256: Option<&'a str>,
}

#[derive(Serialize)]
struct InstrumentEntry<'a> {
    /// This and the numbers are absent when the archive has no MIDI file.
    #[serde(skip_serializing_if = "Option::is_none")]
    file: Option<String>,
    name: &'a str,
    returns: &'a [String],
    ports: Vec<PortEntry<'a>>,
    #[serde(skip_serializing_if = "<[Part]>::is_empty")]
    parts: &'a [Part],
    #[serde(skip_serializing_if = "Option::is_none")]
    notes: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    lost: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    bytes: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    sha256: Option<&'a str>,
}

#[derive(Serialize)]
struct PortEntry<'a> {
    name: &'a str,
    role: Role,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct MarkerEntry<'a> {
    label: &'a str,
    time: Timestamp,
    /// Absent when the time is outside the audio.
    #[serde(skip_serializing_if = "Option::is_none")]
    offset: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    offset_frames: Option<u64>,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct TempoEntry<'a> {
    offset: String,
    offset_frames: u64,
    beats_per_minute: f64,
    beats: u32,
    unit: u32,
    bar: u32,
    beat: u32,
    start_at: &'a str,
    #[serde(skip_serializing_if = "Option::is_none")]
    end_offset: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    end_offset_frames: Option<u64>,
}

#[derive(Serialize)]
struct AlignedEntry<'a> {
    uid: &'a str,
    exact: bool,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct WithoutEntry<'a> {
    time: Timestamp,
    /// 0 for a time before the audio, because these parts were out from its
    /// start. Absent when the time is after the audio.
    #[serde(skip_serializing_if = "Option::is_none")]
    offset: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    offset_frames: Option<u64>,
    parts: &'a [String],
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct SongEntry<'a> {
    name: &'a str,
    #[serde(skip_serializing_if = "Option::is_none")]
    title: Option<&'a str>,
    sample_rate: u32,
    #[serde(skip_serializing_if = "Option::is_none")]
    beats_per_minute: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    beats: Option<u32>,
    #[serde(skip_serializing_if = "Option::is_none")]
    unit: Option<u32>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    sections: Vec<SectionEntry<'a>>,
    takes: Vec<TakeEntry<'a>>,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct SectionEntry<'a> {
    letter: &'a str,
    #[serde(skip_serializing_if = "Option::is_none")]
    name: Option<&'a str>,
    at: String,
    at_frames: i64,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct TakeEntry<'a> {
    id: &'a str,
    /// The name of the layer, for a person. Two layers can have one name.
    layer: &'a str,
    layer_id: &'a str,
    number: u32,
    plays: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    over: Option<&'a str>,
    files: Vec<String>,
    offset: String,
    offset_frames: u64,
    length: String,
    length_frames: u64,
    /// The place in the song.
    at: String,
    at_frames: i64,
}

impl<'a> SongEntry<'a> {
    fn new(song: &'a Song, audio: &Audio) -> Self {
        let time = |frames| hours_minutes_seconds(frames, audio.sample_rate);
        let place = |frames: i64| {
            let sign = if frames < 0 { "-" } else { "" };
            let from_the_start = hours_minutes_seconds(frames.unsigned_abs(), song.sample_rate);
            format!("{sign}{from_the_start}")
        };
        Self {
            name: &song.name,
            title: song.title.as_deref(),
            sample_rate: song.sample_rate,
            beats_per_minute: song.beats_per_minute,
            beats: song.beats,
            unit: song.unit,
            sections: song
                .sections
                .iter()
                .map(|section| SectionEntry {
                    letter: &section.letter,
                    name: section.name.as_deref(),
                    at: place(section.at),
                    at_frames: section.at,
                })
                .collect(),
            takes: song
                .takes
                .iter()
                .map(|take| {
                    let left = audio.frames.saturating_sub(take.from);
                    let frames = take.frames.unwrap_or(left).min(left);
                    TakeEntry {
                        id: &take.id,
                        layer: &take.name,
                        layer_id: &take.layer,
                        number: take.number,
                        plays: take.plays,
                        over: take.over.as_deref(),
                        files: take
                            .inputs
                            .iter()
                            .map(|name| format!("{name}.wav"))
                            .collect(),
                        offset: time(take.from),
                        offset_frames: take.from,
                        length: time(frames),
                        length_frames: frames,
                        at: place(take.at),
                        at_frames: take.at,
                    }
                })
                .collect(),
        }
    }
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct GapEntry {
    offset: String,
    offset_frames: u64,
    length: String,
    length_frames: u64,
    cause: Cause,
    exact: bool,
}

const EXPLANATION: &str = "\
# A multitrack recording. Every track has the same length, so a time in
# one file is the same moment in all of them. A gap is a stretch of
# silence on every track, where audio is missing.
";

/// What a summary with MIDI files says too.
const NOTES_EXPLANATION: &str = "\
# A MIDI file starts with the tracks, and each of its ticks is one frame.
";

/// What a summary of files that line up with another session's says too.
const ALIGNED_EXPLANATION: &str = "\
# These files have the same first frame as the files of the session in the
# directory above. When `exact` is false, some of the audio can be a few
# milliseconds away from its place.
";

/// What a summary of a session with chords says too.
const CHORDS_EXPLANATION: &str = "\
# The file of `chords` has the names of the chords that somebody played, with
# their places in the files.
";

/// What a summary with a tempo says too.
const TEMPO_EXPLANATION: &str = "\
# Somebody played to a clock. An entry of `tempo` is a beat from which on it had
# that tempo, and `offset` is its place in the files. `beatsPerMinute` counts the
# beats of the meter. `bar` counts from `startAt`, when somebody started the clock.
# The clock stopped at `endOffset`. Without it, the beats go on until the next entry.
";

/// What a summary with the takes of a song says too.
const SONG_EXPLANATION: &str = "\
# A take is a stretch of these files. `offset` is its start in them, and `at`
# its place in the song. The ones that play make the song. A take that is
# `over` another one replaces a stretch of it.
";

/// Writes the summary of a session. `chords` is the file that has their names,
/// when the archive has it.
pub fn write(
    session: &Session,
    audio: &Audio,
    sums: &Sums,
    notes: &NotesSums,
    chords: Option<&Sum>,
    alignment: Alignment,
) -> io::Result<Vec<u8>> {
    let timeline = Timeline::new(audio);
    let time = |frames| hours_minutes_seconds(frames, audio.sample_rate);
    let mut gaps = audio.gaps.clone();
    gaps.sort_by_key(|gap| gap.offset);
    let mut markers: Vec<MarkerEntry> = session
        .markers
        .iter()
        .map(|marker| {
            let frame = timeline.frame_at(marker.time);
            MarkerEntry {
                label: &marker.label,
                time: marker.time,
                offset: frame.map(time),
                offset_frames: frame,
            }
        })
        .collect();
    markers.sort_by_key(|marker| marker.time);
    let summary = Summary {
        recording: &session.name,
        uid: &session.uid,
        studio: &session.studio,
        started_at: audio.started_at,
        ended_at: audio.ended_at,
        length: time(audio.frames),
        frames: audio.frames,
        sample_rate: audio.sample_rate,
        bit_depth: 24,
        tracks: session
            .tracks
            .iter()
            .map(|track| {
                let file = track.file_name();
                let sum = sums.get(&file);
                TrackEntry {
                    name: &track.name,
                    channel: track.channel,
                    bytes: sum.map(|sum| sum.bytes),
                    sha256: sum.map(|sum| sum.sha256.as_str()),
                    file,
                }
            })
            .collect(),
        instruments: session
            .instruments
            .iter()
            .map(|instrument| {
                let file = instrument.file_name();
                let notes = notes.get(&file);
                let ports = instrument.ports.iter();
                InstrumentEntry {
                    file: notes.map(|_| file),
                    name: &instrument.name,
                    returns: &instrument.returns,
                    ports: ports
                        .map(|port| PortEntry {
                            name: &port.name,
                            role: port.role,
                        })
                        .collect(),
                    parts: &instrument.parts,
                    notes: notes.map(|notes| notes.count),
                    lost: notes.map(|notes| notes.lost),
                    bytes: notes.map(|notes| notes.sum.bytes),
                    sha256: notes.map(|notes| notes.sum.sha256.as_str()),
                }
            })
            .collect(),
        chords: chords.map(|sum| ChordsEntry {
            file: CHORDS_FILE_NAME,
            bytes: sum.bytes,
            sha256: &sum.sha256,
        }),
        groups: &session.groups,
        markers,
        tempo: session
            .tempo
            .iter()
            .filter(|change| change.frame < audio.frames)
            .map(|change| (change, change.end_frame.filter(|end| *end < audio.frames)))
            .map(|(change, end)| TempoEntry {
                offset: time(change.frame),
                offset_frames: change.frame,
                beats_per_minute: change.beats_per_minute,
                beats: change.beats,
                unit: change.unit,
                bar: change.bar,
                beat: change.beat,
                start_at: &change.start_at,
                end_offset: end.map(time),
                end_offset_frames: end,
            })
            .collect(),
        aligned_to: session
            .align_to
            .as_deref()
            .filter(|_| alignment != Alignment::None)
            .map(|uid| AlignedEntry {
                uid,
                exact: alignment == Alignment::Exact,
            }),
        model: session.model.as_deref(),
        without: session
            .without
            .iter()
            .map(|change| {
                let frame = timeline.frame_at(change.time.max(audio.started_at));
                WithoutEntry {
                    time: change.time,
                    offset: frame.map(time),
                    offset_frames: frame,
                    parts: &change.parts,
                }
            })
            .collect(),
        song: session
            .song
            .as_ref()
            .map(|song| SongEntry::new(song, audio)),
        gaps: gaps
            .iter()
            .map(|gap| GapEntry {
                offset: time(gap.offset),
                offset_frames: gap.offset,
                length: time(gap.frames),
                length_frames: gap.frames,
                cause: gap.cause,
                exact: gap.exact,
            })
            .collect(),
        wiring: &session.wiring,
    };
    let yaml = serde_yaml_ng::to_string(&summary).map_err(io::Error::other)?;
    let more = if session.instruments.is_empty() {
        ""
    } else {
        NOTES_EXPLANATION
    };
    let chords = chords.map_or("", |_| CHORDS_EXPLANATION);
    let aligned = match alignment {
        Alignment::None => "",
        _ => ALIGNED_EXPLANATION,
    };
    let tempo = if summary.tempo.is_empty() {
        ""
    } else {
        TEMPO_EXPLANATION
    };
    let song = session.song.as_ref().map_or("", |_| SONG_EXPLANATION);
    Ok(format!("{EXPLANATION}{more}{chords}{aligned}{tempo}{song}{yaml}").into_bytes())
}

/// The form in which an audio editor shows a time, such as `1:02:03.456`.
fn hours_minutes_seconds(frames: u64, sample_rate: u32) -> String {
    let rate = u64::from(sample_rate);
    let seconds = frames / rate;
    let milliseconds = frames % rate * 1000 / rate;
    format!(
        "{}:{:02}:{:02}.{milliseconds:03}",
        seconds / 3600,
        seconds / 60 % 60,
        seconds % 60
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::copy;
    use crate::gaps::Line;
    use crate::session::Marker;
    use crate::session::tests::{
        EXAMPLE, OF_A_BACKING_TRACK, WITH_A_CLOCK, WITH_INSTRUMENTS, WITH_LAYERS,
    };
    use crate::wav;

    /// The audio that testdata/gaps.jsonl describes, from a sound card that
    /// runs 100 ppm fast.
    fn audio() -> Audio {
        let mut audio = Audio {
            started_at: Timestamp::UNIX_EPOCH,
            ended_at: Some("2026-12-22T02:18:12.63Z".parse().unwrap()),
            sample_rate: 0,
            frames: 354_780_000,
            gaps: Vec::new(),
        };
        for line in include_str!("../testdata/gaps.jsonl").lines() {
            match serde_json::from_str(line).unwrap() {
                Line::Start(start) => {
                    (audio.started_at, audio.sample_rate) = (start.started_at, start.sample_rate);
                }
                Line::Gap(gap) => audio.gaps.push(gap),
            }
        }
        audio
    }

    /// Sums for the tracks of testdata/session.json. The hashes are those of
    /// the names, because there is no audio.
    fn sums() -> Sums {
        sums_of(&Session::parse(EXAMPLE).unwrap())
    }

    fn sums_of(session: &Session) -> Sums {
        session
            .tracks
            .iter()
            .map(|track| {
                let sum = Sum {
                    bytes: wav::file_bytes(audio().frames),
                    sha256: copy::to_hex(&copy::hash_bytes(track.name.as_bytes())),
                };
                (track.file_name(), sum)
            })
            .collect()
    }

    #[test]
    fn the_example_summary_is_what_the_other_examples_produce() {
        let session = Session::parse(EXAMPLE).unwrap();
        let written = String::from_utf8(
            write(
                &session,
                &audio(),
                &sums(),
                &NotesSums::new(),
                None,
                Alignment::None,
            )
            .unwrap(),
        )
        .unwrap();
        assert_eq!(written, include_str!("../testdata/session.yaml"));
    }

    #[test]
    fn a_summary_with_chords_lists_their_file_and_changes_nothing_else() {
        let session = Session::parse(EXAMPLE).unwrap();
        let file = include_bytes!("../testdata/chords.yaml");
        let chords = Sum {
            bytes: file.len() as u64,
            sha256: copy::to_hex(&copy::hash_bytes(file)),
        };
        let (audio, sums, notes) = (audio(), sums(), NotesSums::new());
        let write = |chords| write(&session, &audio, &sums, &notes, chords, Alignment::None);
        let written = write(Some(&chords)).unwrap();
        assert_eq!(
            String::from_utf8(written.clone()).unwrap(),
            include_str!("../testdata/session-chords.yaml")
        );
        assert_eq!(
            parse(&written).unwrap(),
            parse(&write(None).unwrap()).unwrap()
        );
    }

    #[test]
    fn a_summary_gives_back_the_audio_that_it_describes() {
        let session = Session::parse(EXAMPLE).unwrap();
        let written = write(
            &session,
            &audio(),
            &sums(),
            &NotesSums::new(),
            None,
            Alignment::None,
        )
        .unwrap();
        let want = Earlier {
            uid: session.uid,
            audio: audio(),
            sums: sums(),
            notes: NotesSums::new(),
        };
        assert_eq!(parse(&written).unwrap(), want);
    }

    #[test]
    fn a_summary_with_instruments_lists_their_files_and_gives_them_back() {
        let session = Session::parse(WITH_INSTRUMENTS).unwrap();
        let synth = NotesSum {
            count: 5210,
            lost: 1,
            sum: Sum {
                bytes: 48_211,
                sha256: copy::to_hex(&copy::hash_bytes(b"synth")),
            },
        };
        let notes = NotesSums::from([("synth.mid".to_owned(), synth)]);
        let written = write(&session, &audio(), &sums(), &notes, None, Alignment::None).unwrap();
        assert_eq!(
            String::from_utf8(written.clone()).unwrap(),
            include_str!("../testdata/session-instruments.yaml")
        );
        assert_eq!(parse(&written).unwrap().notes, notes);

        // Without a file, the instrument is still there.
        let written = write(
            &session,
            &audio(),
            &sums(),
            &NotesSums::new(),
            None,
            Alignment::None,
        )
        .unwrap();
        assert_eq!(parse(&written).unwrap().notes, NotesSums::new());
        let yaml: serde_yaml_ng::Value = serde_yaml_ng::from_slice(&written).unwrap();
        assert_eq!(yaml["instruments"][0]["name"], "synth");
        assert_eq!(yaml["instruments"][0].get("file"), None);
    }

    #[test]
    fn the_summary_of_a_song_says_what_was_out_and_how_it_lines_up() {
        let session = Session::parse(OF_A_BACKING_TRACK).unwrap();
        // The splitter started two seconds after the session.
        let backing = Audio {
            gaps: vec![Gap {
                offset: 0,
                frames: 96_000,
                cause: Cause::RecorderStopped,
                exact: true,
            }],
            ..audio()
        };
        let sums = sums_of(&session);
        let alignment = Alignment::new(&backing.gaps, Some(&audio().gaps[..1]));
        let written = write(
            &session,
            &backing,
            &sums,
            &NotesSums::new(),
            None,
            alignment,
        )
        .unwrap();
        assert_eq!(
            String::from_utf8(written).unwrap(),
            include_str!("../testdata/session-play-along.yaml")
        );
    }

    #[test]
    fn the_summary_of_a_session_with_a_song_says_where_each_take_belongs() {
        let session = Session::parse(WITH_LAYERS).unwrap();
        let sums = sums_of(&session);
        let written = write(
            &session,
            &audio(),
            &sums,
            &NotesSums::new(),
            None,
            Alignment::None,
        )
        .unwrap();
        assert_eq!(
            String::from_utf8(written.clone()).unwrap(),
            include_str!("../testdata/session-layers.yaml")
        );
        assert_eq!(parse(&written).unwrap().sums, sums);
    }

    #[test]
    fn the_summary_of_a_session_with_a_clock_says_where_its_bars_begin() {
        let mut session = Session::parse(WITH_A_CLOCK).unwrap();
        let written = |session: &Session| {
            let sums = sums_of(session);
            let notes = NotesSums::new();
            let yaml = write(session, &audio(), &sums, &notes, None, Alignment::None).unwrap();
            String::from_utf8(yaml).unwrap()
        };
        let example = include_str!("../testdata/session-tempo.yaml");
        assert_eq!(written(&session), example);

        // A beat after the last frame isn't in the files, and a stop isn't either.
        let mut late = session.tempo[0].clone();
        late.frame = audio().frames;
        session.tempo[1].end_frame = Some(audio().frames);
        session.tempo.push(late);
        let end = "  endOffset: 0:10:04.065\n  endOffsetFrames: 28995120\n";
        assert_eq!(written(&session), example.replace(end, ""));
    }

    #[test]
    fn an_estimate_on_either_side_makes_the_alignment_approximate() {
        let exact = &audio().gaps[..1];
        let estimated = &audio().gaps[1..2];
        for (ours, theirs, want) in [
            (exact, Some(exact), Alignment::Exact),
            (&[], Some(&[][..]), Alignment::Exact),
            (estimated, Some(exact), Alignment::Approximate),
            (exact, Some(estimated), Alignment::Approximate),
            (exact, None, Alignment::Approximate),
        ] {
            assert_eq!(Alignment::new(ours, theirs), want, "{ours:?} {theirs:?}");
        }
    }

    #[test]
    fn a_file_that_is_not_a_summary_is_an_error() {
        assert_eq!(
            parse(b"tracks: []").unwrap_err().kind(),
            io::ErrorKind::InvalidData
        );
    }

    #[test]
    fn a_marker_outside_the_audio_has_no_offset() {
        let mut session = Session::parse(EXAMPLE).unwrap();
        let audio = audio();
        let marker = |time: &str, label: &str| Marker {
            time: time.parse().unwrap(),
            label: label.into(),
        };
        session.markers = vec![
            marker("2026-12-23T00:00:00Z", "after"),
            marker("2026-12-22T00:15:02.119Z", "before"),
            marker("2026-12-22T00:15:02.12Z", "at the start"),
        ];
        let yaml: serde_yaml_ng::Value = serde_yaml_ng::from_slice(
            &write(
                &session,
                &audio,
                &sums(),
                &NotesSums::new(),
                None,
                Alignment::None,
            )
            .unwrap(),
        )
        .unwrap();
        let offsets: Vec<(Option<&str>, Option<u64>)> = yaml["markers"]
            .as_sequence()
            .unwrap()
            .iter()
            .map(|m| {
                (
                    m["label"].as_str(),
                    m.get("offsetFrames").and_then(|o| o.as_u64()),
                )
            })
            .collect();
        assert_eq!(
            offsets,
            [
                (Some("before"), None),
                (Some("at the start"), Some(0)),
                (Some("after"), None)
            ]
        );
    }

    #[test]
    fn a_time_is_shown_in_hours_minutes_seconds_and_milliseconds() {
        let times = [0, 47_999, 48_000 * 3723 + 24_000, 48_000 * 360_000]
            .map(|frames| hours_minutes_seconds(frames, 48_000));
        assert_eq!(
            times,
            ["0:00:00.000", "0:00:00.999", "1:02:03.500", "100:00:00.000"]
        );
    }
}
