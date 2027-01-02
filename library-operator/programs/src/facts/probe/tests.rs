use std::time::Duration;

use serde_json::json;
use volume::Kind;

use super::*;
use crate::facts::testing::Rig;

/// A film library with an ffprobe that says this about every file.
struct Films {
    rig: Rig,
    tools: Tools,
}

const FILM: &str = "A Film (1999)/A Film (1999).mkv";

const SAMPLE: &str = "echo 'frame:0 pts:0
lavfi.cropdetect.x1=0
lavfi.cropdetect.x2=1919
lavfi.cropdetect.y1=140
lavfi.cropdetect.y2=939'";

fn header() -> String {
    let answer = json!({
        "streams": [
            {"codec_type": "video", "codec_name": "hevc", "width": 1920, "height": 1080, "color_transfer": "smpte2084"},
            {"codec_type": "audio", "codec_name": "flac", "channels": 2, "tags": {"LANGUAGE": "eng"}},
        ],
        "format": {"duration": "5400.4"},
    });
    format!("echo '{answer}'")
}

impl Films {
    fn new(paths: &[&str], ffprobe: &str, ffmpeg: &str) -> Self {
        let rig = Rig::new(Kind::Movies);
        let tools = Tools::scripts(&rig.beside("tools"), ffprobe, ffmpeg);
        for path in paths {
            rig.write(path, "a film");
        }
        let films = Self { rig, tools };
        films.in_the_gap(paths);
        films
    }

    fn in_the_gap(&self, paths: &[&str]) {
        for path in paths {
            let kind = if path.ends_with(".srt") {
                "subtitle"
            } else {
                "video"
            };
            let row = format!(
                "INSERT INTO files (library, path, type, role, present, modified) VALUES ('house/films', '{path}', '{kind}', 'primary', 1, 1)"
            );
            self.rig
                .work()
                .catalog
                .apply(&[crate::catalog::table::Statement::new(row, Vec::new())])
                .unwrap();
        }
    }

    fn run(&self) -> Result<(), String> {
        run_with(&self.rig.work(), &self.tools)
    }

    fn ledger(&self, folder: &str) -> Ledger {
        read_ledger(&self.rig.root().join(folder), NAME).unwrap()
    }
}

#[test]
fn a_film_gets_its_record_and_its_stream_details() {
    let films = Films::new(&[FILM], &header(), SAMPLE);

    films.run().unwrap();

    let ledger = films.ledger("A Film (1999)");
    let [probe] = ledger.probes.as_slice() else {
        panic!("{ledger:?}")
    };
    assert_eq!(
        (probe.path.as_str(), probe.size, probe.container.as_str()),
        ("A Film (1999).mkv", 6, "mkv")
    );
    assert_eq!(
        probe.streams[0]
            .active_area
            .as_ref()
            .map(|area| (area.top, area.height)),
        Some((140, 800))
    );
    assert!(probe.measured && !probe.lacks_active_area());
    assert_eq!(ledger.attempts[0].result, "found");
    let document = films.rig.read("A Film (1999)/movie.nfo");
    assert!(document.contains("<title>A Film</title>"), "{document}");
    assert!(
        document.contains("<durationinseconds>5400</durationinseconds>"),
        "{document}"
    );
    assert!(document.contains("<hdrtype>hdr10</hdrtype>"), "{document}");
}

#[test]
fn only_a_main_video_gets_an_nfo_file() {
    let others = [
        "A Film (1999)/A Film (1999)-trailer.mkv",
        "A Film (1999)/Extras/Interview.mkv",
        "A Film (1999)/song.flac",
    ];
    let films = Films::new(&others, &header(), SAMPLE);

    films.run().unwrap();

    assert_eq!(films.ledger("A Film (1999)").probes.len(), 3);
    assert!(!films.rig.has("A Film (1999)/movie.nfo"));
    assert!(!films.rig.has("A Film (1999)/A Film (1999)-trailer.nfo"));
    assert!(!films.rig.has("A Film (1999)/Extras/Interview.nfo"));
}

#[test]
fn a_subtitle_file_is_read_for_its_cues() {
    let films = Films::new(&["A Film (1999)/A Film (1999).en.srt"], "exit 1", "exit 1");
    films.rig.write(
        "A Film (1999)/A Film (1999).en.srt",
        "1\n00:00:01,000 --> 00:00:02,000\nHello.\n\n2\n00:01:00,000 --> 00:01:01,000\nHello?\n",
    );

    films.run().unwrap();

    let probe = &films.ledger("A Film (1999)").probes[0];
    assert_eq!((probe.events, probe.counted), (Some(2), true));
    let speech = probe.dialogue.clone().unwrap();
    assert_eq!(
        (speech.first, speech.last, speech.gaps),
        (
            1000,
            61_000,
            vec![Span {
                start: 2000,
                end: 60_000
            }]
        )
    );
}

#[test]
fn a_file_that_does_not_open_is_an_error_and_the_next_one_is_read() {
    let films = Films::new(
        &["A (1999)/A (1999).mkv", "B (1999)/B (1999).mkv"],
        &format!(
            "case \"$*\" in *'A (1999).mkv'*) echo damaged >&2; exit 1;; esac\n{}",
            header()
        ),
        SAMPLE,
    );

    films.run().unwrap();

    assert_eq!(films.ledger("A (1999)").attempts[0].result, "error");
    assert!(films.ledger("A (1999)").probes.is_empty());
    assert_eq!(films.ledger("B (1999)").attempts[0].result, "found");
}

#[test]
fn a_sample_that_fails_is_an_error_and_leaves_the_rest_of_the_record() {
    let films = Films::new(&[FILM], &header(), "echo broken >&2; exit 1");

    films.run().unwrap();

    let ledger = films.ledger("A Film (1999)");
    assert_eq!(ledger.attempts[0].result, "error");
    assert_eq!(ledger.probes[0].streams.len(), 2);
    assert!(ledger.probes[0].lacks_active_area());
}

#[test]
fn a_measurement_in_its_current_version_is_kept() {
    let mut films = Films::new(&[FILM], &header(), SAMPLE);
    films.run().unwrap();
    films.tools = Tools::scripts(&films.rig.beside("tools"), &header(), "exit 1");

    films
        .rig
        .work()
        .volume
        .update_ledger(&films.rig.root().join("A Film (1999)"), NAME, |ledger| {
            ledger.probes[0].counted = false
        })
        .unwrap();
    films.in_the_gap(&[]);
    record(
        &films.rig.work(),
        &films.tools,
        &films.rig.root().join(FILM),
    )
    .unwrap();

    let probe = &films.ledger("A Film (1999)").probes[0];
    assert!(probe.counted && !probe.lacks_active_area());
    assert!(probe.streams[0].active_area.is_some());
}

#[test]
fn a_new_file_comes_before_one_that_is_read_again() {
    let films = Films::new(&[FILM], &header(), SAMPLE);
    films.run().unwrap();
    films.rig.write("B (1999)/B (1999).mkv", "a new film");

    let paths = vec![
        FILM.to_owned(),
        "B (1999)/B (1999).mkv".to_owned(),
        "C (1999)/C (1999).mkv".to_owned(),
    ];

    assert_eq!(
        new_files_first(&films.rig.work(), paths),
        ["B (1999)/B (1999).mkv", "C (1999)/C (1999).mkv", FILM]
    );
}

#[test]
fn a_probe_that_the_end_of_the_container_stops_notes_no_attempt() {
    let mut films = Films::new(&[FILM], "exec sleep 60", SAMPLE);
    let end = films.rig.end.take();
    let stop = std::thread::spawn(move || {
        std::thread::sleep(Duration::from_millis(200));
        drop(end);
    });

    assert!(films.run().is_err());

    stop.join().unwrap();
    assert!(!films.rig.has("A Film (1999)/.liken"));
}

#[test]
fn a_video_has_the_nfo_file_that_the_scan_reads() {
    let rig = Rig::new(Kind::Movies);
    for path in [
        "A (1999)/A (1999).mkv",
        "A (1999)/B.mkv",
        "A (1999)/Extras/C.mkv",
    ] {
        rig.write(path, "");
    }
    let nfo = |kind, path: &str| {
        let (file, root, title) = nfo_of(kind, &rig.root().join(path));
        (
            file.strip_prefix(rig.root()).unwrap().display().to_string(),
            root,
            title,
        )
    };

    assert_eq!(
        nfo(Kind::Movies, "A (1999)/A (1999).mkv"),
        ("A (1999)/movie.nfo".to_owned(), "movie", "A".to_owned())
    );
    assert_eq!(
        nfo(Kind::Movies, "A (1999)/B.mkv"),
        ("A (1999)/B.nfo".to_owned(), "movie", "B".to_owned())
    );
    assert_eq!(
        nfo(Kind::Movies, "A (1999)/Extras/C.mkv"),
        ("A (1999)/Extras/C.nfo".to_owned(), "movie", "C".to_owned())
    );
    assert_eq!(
        nfo(Kind::Series, "A (1999)/A (1999).mkv"),
        (
            "A (1999)/A (1999).nfo".to_owned(),
            "episodedetails",
            "A".to_owned()
        )
    );
}
