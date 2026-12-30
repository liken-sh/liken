use super::*;
use crate::http::Readers;
use crate::player::files::tests::{Disk, disk};
use crate::player::sounds;
use std::os::unix::net::UnixStream;

const RATE: usize = 48_000;
const MILLISECOND: usize = RATE / 1000;
/// Half a second, which is an eighth note at 60 beats per minute.
const BEAT: usize = RATE / 2;

/// Numbers that are the same in every run, spread around 0 like those of a person,
/// with a standard deviation of 1.
struct Spread(u32);

impl Iterator for Spread {
    type Item = f32;

    fn next(&mut self) -> Option<f32> {
        let mut uniform = || {
            self.0 = self.0.wrapping_mul(1_664_525).wrapping_add(1_013_904_223);
            (self.0 >> 8) as f32 / (1 << 24) as f32
        };
        Some((0..12).map(|_| uniform()).sum::<f32>() - 6.0)
    }
}

/// The notes of drums that play from the second beat on.
fn beats(count: usize) -> Vec<u64> {
    (1..=count).map(|beat| (beat * BEAT) as u64).collect()
}

/// Adds a sound that begins at once and fades to each place in a track.
fn strike(track: &mut [f32], places: impl Iterator<Item = usize>, level: f32, hertz: f32) {
    for place in places {
        for (index, sample) in track[place..].iter_mut().take(BEAT).enumerate() {
            let time = index as f32 / RATE as f32;
            let turn = std::f32::consts::TAU * hertz * time;
            *sample += level * turn.cos() * (-12.0 * time).exp();
        }
    }
}

/// The sound of a Sequencer some milliseconds after its notes.
fn drums(track: &mut [f32], notes: &[u64], milliseconds: usize, level: f32) {
    let places = notes
        .iter()
        .map(|note| *note as usize + milliseconds * MILLISECOND);
    strike(track, places, level, 180.0);
}

/// Somebody who plays on every beat, as well as a person can.
fn person(track: &mut [f32], notes: &[u64], level: f32) {
    let places = notes.iter().zip(Spread(7)).map(|(note, away)| {
        (*note as f32 + (10.0 + 12.0 * away) * MILLISECOND as f32).max(0.0) as usize
    });
    strike(track, places, level, 220.0);
}

fn silence() -> Vec<f32> {
    vec![0.0; 62 * BEAT]
}

/// The log of a recorder that heard some notes of each Sequencer.
fn log(sequencers: &[(&str, &[u64])]) -> String {
    let mut lines = vec![
        r#"{"run":{"frame":0}}"#.to_owned(),
        r#"{"anchor":{"at":1000000000,"frame":0}}"#.to_owned(),
    ];
    for (name, notes) in sequencers {
        for note in *notes {
            let at = 1_000_000_000 + note * 1_000_000_000 / RATE as u64;
            lines.push(format!(
                r#"{{"message":{{"at":{at},"port":"{name}/notes","bytes":"992464"}}}}"#
            ));
        }
    }
    lines.join("\n") + "\n"
}

fn midi_file(notes: &[u64]) -> Vec<u8> {
    let mut track = smf::Track::new("drums");
    for note in notes {
        track.message(*note, &[0x99, 36, 100]);
        track.message(*note + 100, &[0x89, 36, 64]);
    }
    track.end(notes.last().unwrap() + 100);
    let length = track.bytes.len() as u64;
    let header = smf::header("drums", RATE as u32, 0, &[length]).unwrap();
    [&header, &smf::track_header(length)[..], &track.bytes].concat()
}

/// Whoever asks about a session whose sound is in the archive.
fn request() -> Request {
    let query =
        "recording=session&directory=room/monday&pods=session-pods&podsDirectory=room/monday/pods";
    Request::parse(query).unwrap()
}

fn write(directory: &std::path::Path, name: &str, contents: impl AsRef<[u8]>) {
    fs::create_dir_all(directory).unwrap();
    fs::write(directory.join(name), contents).unwrap();
}

fn notes_in_the_outbox(disk: &Disk, contents: impl AsRef<[u8]>) {
    let directory = disk.files.outbox.join("session-pods");
    write(&directory, notes::FILE_NAME, contents);
}

/// The delay in milliseconds.
fn found(disk: &Disk) -> Option<f64> {
    let sounds = sounds::find(&disk.files, &request()).unwrap();
    let best = Mutex::new(None);
    assert!(find(&disk.files, &request(), &sounds, &|| false, &best));
    let delay = best.into_inner().unwrap()?;
    Some(delay as f64 / MILLISECOND as f64)
}

fn close(found: Option<f64>, want: Option<f64>) -> bool {
    match (found, want) {
        (Some(found), Some(want)) => (found - want).abs() <= 1.0,
        (found, want) => found == want,
    }
}

#[test]
fn a_sequencer_is_told_from_a_person() {
    const LOUD: f32 = 0.2;
    /// 22 dB below that.
    const QUIET: f32 = 0.0159;
    type Sound = fn(&mut [f32], &[u64]);
    let cases: [(&str, usize, &[Sound], Option<f64>); 13] = [
        (
            "a synthesizer",
            60,
            &[|t, n| drums(t, n, 19, LOUD)],
            Some(19.0),
        ),
        (
            "a quiet one",
            60,
            &[|t, n| drums(t, n, 19, QUIET)],
            Some(19.0),
        ),
        ("no delay", 60, &[|t, n| drums(t, n, 0, LOUD)], Some(0.0)),
        (
            "a guitar in the same track, 16 dB below it",
            60,
            &[|t, n| {
                drums(t, n, 19, LOUD);
                person(t, n, LOUD / 6.0);
            }],
            Some(19.0),
        ),
        (
            "a guitar that covers it",
            60,
            &[|t, n| {
                drums(t, n, 19, QUIET);
                person(t, n, LOUD);
            }],
            None,
        ),
        ("a person alone", 60, &[|t, n| person(t, n, LOUD)], None),
        (
            "a person in another track",
            60,
            &[|t, n| person(t, n, LOUD), |t, n| drums(t, n, 19, LOUD)],
            Some(19.0),
        ),
        (
            "a loudspeaker in a microphone",
            60,
            &[|t, n| drums(t, n, 25, QUIET)],
            Some(25.0),
        ),
        (
            "a loudspeaker and the synthesizer",
            60,
            &[|t, n| drums(t, n, 25, QUIET), |t, n| drums(t, n, 19, LOUD)],
            Some(19.0),
        ),
        ("few notes", 11, &[|t, n| drums(t, n, 19, LOUD)], None),
        (
            "just enough",
            12,
            &[|t, n| drums(t, n, 19, LOUD)],
            Some(19.0),
        ),
        ("a long delay", 60, &[|t, n| drums(t, n, 60, LOUD)], None),
        (
            "a sound without an attack",
            60,
            &[|t, _| {
                for (index, sample) in t.iter_mut().enumerate() {
                    *sample = LOUD * (index as f32 * 0.03).sin();
                }
            }],
            None,
        ),
    ];
    for (case, count, tracks, want) in cases {
        let disk = disk();
        let notes = beats(count);
        for (index, sound) in tracks.iter().enumerate() {
            let mut track = silence();
            sound(&mut track, &notes);
            let name = format!("track-{index}");
            disk.track(Store::Archive, "room/monday", &name, RATE as u32, &track);
        }
        notes_in_the_outbox(&disk, log(&[("drums", &notes)]));
        let got = found(&disk);
        assert!(close(got, want), "{case}: {got:?} ms, want {want:?}");
    }
}

/// Drums at 19 ms, in the archive.
fn jam() -> (Disk, Vec<u64>) {
    let disk = disk();
    let notes = beats(60);
    let mut track = silence();
    drums(&mut track, &notes, 19, 0.2);
    disk.track(Store::Archive, "room/monday", "synth", RATE as u32, &track);
    (disk, notes)
}

#[test]
fn the_sequencer_with_the_most_matches_decides() {
    let disk = disk();
    let notes = beats(60);
    // The bass plays between the drums, on a synthesizer of its own.
    let bass: Vec<u64> = notes
        .iter()
        .step_by(3)
        .map(|n| n + BEAT as u64 / 2)
        .collect();
    for (name, notes, delay) in [("one", &notes, 19), ("two", &bass, 8)] {
        let mut track = silence();
        drums(&mut track, notes, delay, 0.2);
        disk.track(Store::Archive, "room/monday", name, RATE as u32, &track);
    }
    notes_in_the_outbox(&disk, log(&[("bass", &bass), ("drums", &notes)]));
    assert!(close(found(&disk), Some(19.0)), "{:?}", found(&disk));
}

#[test]
fn the_notes_come_from_the_outbox_or_from_the_archive_and_a_wrong_file_is_no_answer() {
    let (_, notes) = jam();
    let whole = midi_file(&notes);
    let mut other_ticks = whole.clone();
    other_ticks[12..14].copy_from_slice(&480u16.to_be_bytes());
    let text = log(&[("drums", &notes)]);
    let torn = format!("{{\"mess\n\0\0\0\n{text}{{\"message\":{{\"at\":12");
    let no_run = text.lines().skip(1).collect::<Vec<_>>().join("\n");
    type Contents<'a> = Option<&'a [u8]>;
    let cases: [(&str, Contents, Contents, Option<f64>); 9] = [
        ("the outbox", Some(text.as_bytes()), None, Some(19.0)),
        ("the archive", None, Some(&whole), Some(19.0)),
        ("neither", None, None, None),
        (
            "a log with broken lines",
            Some(torn.as_bytes()),
            None,
            Some(19.0),
        ),
        ("a log without a start", Some(no_run.as_bytes()), None, None),
        (
            "a broken log and the archive",
            Some(b"\0\0"),
            Some(&whole),
            Some(19.0),
        ),
        (
            "half a MIDI file",
            None,
            Some(&whole[..whole.len() / 2]),
            None,
        ),
        (
            "a MIDI file of another program",
            None,
            Some(&other_ticks),
            None,
        ),
        ("an empty MIDI file", None, Some(b""), None),
    ];
    for (case, outbox, archive, want) in cases {
        let (disk, _) = jam();
        if let Some(contents) = outbox {
            notes_in_the_outbox(&disk, contents);
        }
        if let Some(contents) = archive {
            let directory = disk.files.archive.join("room/monday/pods");
            write(&directory, "drums.mid", contents);
        }
        let got = found(&disk);
        assert!(close(got, want), "{case}: {got:?} ms, want {want:?}");
    }
}

#[test]
fn a_search_without_time_ends_with_the_best_so_far() {
    let (disk, notes) = jam();
    notes_in_the_outbox(&disk, log(&[("drums", &notes)]));
    let sounds = sounds::find(&disk.files, &request()).unwrap();
    let best = Mutex::new(None);
    let is_finished = find(&disk.files, &request(), &sounds, &|| true, &best);
    assert_eq!((is_finished, best.into_inner().unwrap()), (false, None));

    let answer = |delay, unfinished| Answer { delay, unfinished };
    let short = Duration::from_millis(50);
    let long = Duration::from_secs(60);
    for (case, limit, found, ends, want) in [
        (
            "a whole search",
            long,
            Some(912),
            Some(true),
            answer(Some(912), false),
        ),
        ("no delay", long, None, Some(true), answer(None, false)),
        ("no time", long, None, Some(false), answer(None, true)),
        (
            "no time, with a delay",
            long,
            Some(912),
            Some(false),
            answer(Some(912), true),
        ),
        ("a share that hangs", short, None, None, answer(None, true)),
        (
            "one that hangs later",
            short,
            Some(912),
            None,
            answer(Some(912), true),
        ),
    ] {
        let running = Readers::default();
        let (share, hangs) = mpsc::channel::<()>();
        let search = move |_: Over, best: &Mutex<Option<u64>>| {
            *best.lock().unwrap() = found;
            ends.unwrap_or_else(|| hangs.recv().is_ok())
        };
        let (client, _there) = UnixStream::pair().unwrap();
        let got = within(limit, client, running.enter().unwrap(), || false, search);
        assert_eq!(got, want, "{case}");
        // The thread that hangs still counts.
        assert!(ends.is_some() || running.count() == 1, "{case}");
        drop(share);
        running.wait(long);
        assert_eq!(running.count(), 0, "{case}");
    }
}

#[test]
fn a_search_ends_when_the_client_leaves_and_when_something_plays() {
    let long = Duration::from_secs(60);
    for case in ["the client leaves", "something plays"] {
        let running = Readers::default();
        let (client, there) = UnixStream::pair().unwrap();
        let plays = Arc::new(AtomicBool::new(false));
        let is_playing = {
            let plays = Arc::clone(&plays);
            // Only one reader sees it.
            move || plays.swap(false, Ordering::Relaxed)
        };
        let begun = Instant::now();
        let search = move |is_over: Over, best: &Mutex<Option<u64>>| {
            *best.lock().unwrap() = Some(912);
            if case == "something plays" {
                plays.store(true, Ordering::Relaxed);
            } else {
                drop(there);
            }
            while !is_over() {
                thread::yield_now();
            }
            assert!(is_over());
            false
        };
        let got = within(long, client, running.enter().unwrap(), is_playing, search);
        let want = Answer {
            delay: Some(912),
            unfinished: true,
        };
        assert_eq!(got, want, "{case}");
        running.wait(long);
        assert!(begun.elapsed() < long, "{case}");
    }
}

#[test]
fn some_jobs_run_at_one_time_and_keep_their_order() {
    // Each job waits for the others, so fewer readers would hang.
    let together = std::sync::Barrier::new(READERS);
    let jobs: Vec<usize> = (0..READERS * 3).collect();
    let done = side_by_side(&jobs, &|| false, |job| {
        together.wait();
        job * 2
    });
    assert_eq!(done, Some(jobs.iter().map(|job| job * 2).collect()));
    assert_eq!(side_by_side(&jobs, &|| true, |job| *job), None);
    assert_eq!(side_by_side(&[], &|| false, |job: &u8| *job), Some(vec![]));
}

/// A search that runs out of time then has the best track already.
#[test]
fn the_track_with_the_sequencer_comes_first() {
    let disk = disk();
    let notes = beats(60);
    for (name, milliseconds, every) in [("a-half", 25, 2), ("b-whole", 19, 1)] {
        let mut track = silence();
        let heard: Vec<u64> = notes.iter().step_by(every).copied().collect();
        drums(&mut track, &heard, milliseconds, 0.2);
        disk.track(Store::Archive, "room/monday", name, RATE as u32, &track);
    }
    let mut track = silence();
    person(&mut track, &notes, 0.2);
    disk.track(
        Store::Archive,
        "room/monday",
        "c-person",
        RATE as u32,
        &track,
    );
    let sounds = sounds::find(&disk.files, &request()).unwrap();
    let names = sounds.sounds.keys();
    let tracks: Vec<Track> = names
        .filter_map(|name| open(&disk.files, &request(), name, RATE as u32))
        .collect();
    let first = &chosen(&notes)[..PARTS];
    let found = promising(&tracks, first, RATE as u32, &|| false).unwrap();
    let delays: Vec<i64> = found.iter().map(|(_, attacks)| attacks[0]).collect();
    assert_eq!(found.len(), 2);
    assert!((delays[0] - 912).abs() <= 48, "{delays:?}");
}

#[test]
fn the_first_moments_are_from_the_whole_session() {
    let moments: Vec<u64> = (0..1000).collect();
    let all = chosen(&moments);
    assert_eq!(all.len(), PARTS * IN_A_PART);
    let first = &all[..PARTS];
    assert!(first.is_sorted() && first[PARTS - 1] > 900, "{first:?}");
    for count in [0, 1, 5, 23, 24, 25, 119, 120, 1000] {
        let mut sorted = chosen(&moments[..count]);
        sorted.sort_unstable();
        sorted.dedup();
        let least = count.min(PARTS * IN_A_PART);
        assert_eq!(sorted.len(), least, "of {count}");
    }
}
