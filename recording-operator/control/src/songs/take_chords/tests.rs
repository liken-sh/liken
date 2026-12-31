use std::convert::Infallible;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use http_body_util::Full;
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper::{Request, Response, StatusCode};
use hyper_util::rt::TokioIo;
use recording::Song;
use serde_json::{Value, json};
use tokio::io::duplex;

use super::{ChordAsker, takes_to_hear};
use crate::fake_api::{FakeApi, Reply};
use crate::feeds::http::{Client, Stream};
use crate::requests::desk::{Desk, nobody, wait};
use crate::time::Span;

const ADDRESS: &str = "music.practice-chords:8080";
const CHORD: &str = r#"{"chords":[{"name":"Am","from":960000,"frames":48000}]}"#;
/// Is longer than every wait of a finder that answers.
const LONG: i64 = 200;

/// Has a guitar with two takes, a bass, and a vocal in a session that is still running.
fn taken() -> Value {
    let take = |id: &str, layer: &str, from: i64, inputs: &[&str]| {
        json!({
            "id": id, "number": 1, "layer": layer, "inputs": inputs, "from": from, "frames": 480_000,
            "at": 0, "recording": {"name": "a", "uid": "5b0e"},
        })
    };
    let layer = |id: &str, name: &str, take: &str| json!({"id": id, "name": name, "take": take, "muted": false, "soloed": false});
    json!({
        "metadata": {"name": "a-song", "namespace": "music"},
        "spec": {
            "recorder": "practice", "sampleRate": 48000, "grid": {"beatsPerMinute": 96},
            "click": {"beatsPerMinute": 96, "beats": 4, "unit": 4, "muted": false, "countInBars": 1},
            "layers": [layer("l1", "guitar", "t2"), layer("l2", "bass", "t3"), layer("l3", "vocal", "t4")],
            "takes": [
                take("t1", "l1", 96_000, &["guitar"]), take("t2", "l1", 960_000, &["guitar", "talkback"]),
                take("t3", "l2", 1_920_000, &["bass"]), take("t4", "l3", 2_880_000, &["vocal"]),
            ],
        },
        "status": {"recordings": [{"name": "a", "uid": "5b0e", "sampleRate": 48000}]},
    })
}

fn is_chord_track(name: &str) -> bool {
    matches!(name, "guitar" | "bass")
}

fn song_with(changes: &[(&str, Value)]) -> Song {
    let mut song = taken();
    for (field, value) in changes {
        let (parent, name) = field.rsplit_once('/').unwrap();
        song.pointer_mut(parent).unwrap()[name] = value.clone();
    }
    serde_json::from_value(song).unwrap()
}

#[test]
fn the_takes_whose_chords_nobody_knows() {
    let found = json!([{"take": "t2", "inputs": ["guitar"]}, {"take": "t3", "inputs": ["bass"]}]);
    let archive = json!({"claimName": "a", "directory": "b"});
    let cases: [(&[(&str, Value)], &str); 9] = [
        (&[], "t2 t1 t3"),
        (&[("/status/chords", found.clone())], "t1"),
        // Somebody gave the take another input since then.
        (
            &[
                ("/status/chords", found),
                ("/spec/takes/1/inputs", json!(["bass"])),
            ],
            "t2 t1",
        ),
        (&[("/spec/layers/1/muted", json!(true))], "t2 t1 t3"),
        (&[("/spec/layers/0/deleted", json!(true))], "t3"),
        (&[("/spec/takes/0/thrownAway", json!(true))], "t2 t3"),
        // Nobody knows the end of the last take.
        (
            &[
                ("/spec/takes/2/frames", json!(null)),
                ("/spec/takes/2/from", json!(9_600_000)),
            ],
            "t2 t1",
        ),
        (&[("/status/recordings/0/archive", archive)], ""),
        (&[("/status/recordings/0/sampleRate", json!(0))], ""),
    ];
    for (changes, want) in cases {
        let takes = takes_to_hear([&song_with(changes)], is_chord_track);
        let takes: Vec<_> = takes.iter().map(|each| &*each.take).collect();
        assert_eq!(takes.join(" "), want, "{changes:?}");
    }
}

/// The finder gets the inputs that it is there for, and the beats in frames of the files.
#[test]
fn what_the_finder_hears_about_a_take() {
    const TAKE: &str = "frames=480000&from=960000&rate=48000&recording=5b0e&track=guitar";
    let cases = [
        (
            "/spec/title",
            json!(""),
            "beat=960000&beatFrames=30000&beats=4&",
        ),
        (
            "/spec/takes/1/at",
            json!(60_000),
            "beat=900000&beatFrames=30000&beats=4&",
        ),
        (
            "/spec/click/beatsPerMinute",
            json!(120),
            "beat=960000&beatFrames=30000&beats=4&",
        ),
        ("/spec/grid", json!(null), ""),
        ("/spec/click", json!(null), ""),
        (
            "/spec/takes/1/breaks",
            json!([{"from": 970_000, "at": 70_000}]),
            "",
        ),
    ];
    for (field, value, beats) in cases {
        let takes = takes_to_hear([&song_with(&[(field, value)])], is_chord_track);
        assert_eq!(
            takes[0].question.query(),
            format!("{beats}{TAKE}"),
            "{field}"
        );
    }
}

/// Is a chord finder that says what the test wants, and the last of its answers from there on.
#[derive(Clone)]
struct Finder {
    answers: Arc<Vec<&'static str>>,
    asked: Arc<Mutex<Vec<String>>>,
}

impl Finder {
    async fn answer(self, path: String) -> Response<Full<bytes::Bytes>> {
        let number = {
            let mut asked = self.asked.lock().unwrap();
            asked.push(path);
            asked.len() - 1
        };
        let answer = self.answers[number.min(self.answers.len() - 1)];
        let (status, body) = match answer {
            "missing" => (StatusCode::NOT_FOUND, "no such file"),
            "busy" => (
                StatusCode::SERVICE_UNAVAILABLE,
                "it doesn't have all of the audio",
            ),
            "slow" => {
                tokio::time::sleep(Duration::from_secs(1200)).await;
                (StatusCode::OK, CHORD)
            }
            body => (StatusCode::OK, body),
        };
        let mut response = Response::new(Full::from(body));
        *response.status_mut() = status;
        response
    }

    fn client(&self) -> Client {
        let finder = self.clone();
        Client::new(Arc::new(move |_| {
            let finder = finder.clone();
            Box::pin(async move {
                let (near, far) = duplex(1 << 16);
                let service = service_fn(move |request: Request<_>| {
                    let _: &hyper::body::Incoming = request.body();
                    let answer = finder.clone().answer(request.uri().to_string());
                    async move { Ok::<_, Infallible>(answer.await) }
                });
                tokio::spawn(http1::Builder::new().serve_connection(TokioIo::new(far), service));
                Ok(Box::new(near) as Box<dyn Stream>)
            })
        }))
    }
}

struct Studio {
    desk: Desk,
    finder: Finder,
    asker: ChordAsker,
}

fn studio(answers: &[&'static str]) -> Studio {
    let desk = Desk::new();
    desk.api.define::<Song>();
    desk.api.put::<Song>(taken());
    let finder = Finder {
        answers: Arc::new(answers.to_vec()),
        asked: Arc::default(),
    };
    let asker = ChordAsker::new(
        &finder.client(),
        desk.cluster(),
        "music",
        nobody(),
        desk.log(),
    );
    Studio {
        desk,
        finder,
        asker,
    }
}

impl Studio {
    fn song(&self) -> Song {
        let song = self.desk.api.get::<Song>("music", "a-song").unwrap();
        serde_json::from_value(song).unwrap()
    }

    fn change(&self, field: &str, value: Value) {
        let (parent, name) = field.rsplit_once('/').unwrap();
        self.desk.api.edit::<Song>("music", "a-song", |song| {
            song.pointer_mut(parent).unwrap()[name] = value;
        });
    }

    /// Acts as the loop of `control` for some seconds.
    async fn go_on(&mut self, address: &str, seconds: i64) {
        for _ in 0..seconds {
            let unheard = takes_to_hear([&self.song()], is_chord_track);
            self.asker.ask(address, unheard);
            wait(Span::seconds(1)).await;
        }
    }

    /// Returns the chords in the Song, such as "t1:Am t2:".
    fn chords(&self) -> String {
        let mut all: Vec<_> = self
            .song()
            .status
            .chords
            .iter()
            .map(|held| {
                let names: Vec<_> = held.chords.iter().map(|chord| &*chord.name).collect();
                format!("{}:{}", held.take, names.join("+"))
            })
            .collect();
        all.sort();
        all.join(" ")
    }

    fn asked(&self) -> usize {
        self.finder.asked.lock().unwrap().len()
    }
}

const ALL: &str = "t1:Am t2:Am t3:Am";

#[tokio::test(start_paused = true)]
async fn the_chords_of_a_take_go_into_its_song() {
    let never = [&["busy"; 8][..], &[CHORD]].concat();
    let cases: [(&[&'static str], i64, &str, usize); 9] = [
        (&[CHORD], LONG, ALL, 3),
        // Go writes an empty list as `null`.
        (&[r#"{"chords":null}"#, CHORD], LONG, "t1:Am t2: t3:Am", 3),
        (&[r#"{"chords":[]}"#, CHORD], LONG, "t1:Am t2: t3:Am", 3),
        (&["{}", CHORD], LONG, "t1:Am t2: t3:Am", 3),
        (&["missing", CHORD], LONG, "t1:Am t3:Am", 3),
        // The file isn't whole yet, and then it never is.
        (&["busy", CHORD], 10, ALL, 4),
        (&never, LONG, "t1:Am t3:Am", 10),
        (&[&CHORD[..30], CHORD], 10, ALL, 4),
        (&["it works", CHORD], 10, ALL, 4),
    ];
    for (answers, seconds, want, asked) in cases {
        let mut studio = studio(answers);
        let before = studio.song();
        studio.go_on(ADDRESS, seconds).await;
        assert_eq!(
            (&*studio.chords(), studio.asked()),
            (want, asked),
            "{answers:?}"
        );
        let after = studio.song();
        assert_eq!(after.metadata.generation, before.metadata.generation);
        assert_eq!(after.status.recordings, before.status.recordings);
        assert!(studio.asker.hearing("a-song").is_empty());
    }
    let mut studio = studio(&[CHORD]);
    studio.go_on("", LONG).await;
    assert_eq!((&*studio.chords(), studio.asked()), ("", 0));
}

/// One that starts again at another address hears what is missing.
#[tokio::test(start_paused = true)]
async fn a_chord_finder_that_comes_later() {
    let mut studio = studio(&["missing", "missing", "missing", CHORD]);
    studio.go_on("", 60).await;
    studio.go_on(ADDRESS, 60).await;
    assert_eq!((&*studio.chords(), studio.asked()), ("", 3));
    studio.go_on("music.practice-chords-2:8080", 60).await;
    assert_eq!(studio.chords(), ALL);
}

#[tokio::test(start_paused = true)]
async fn an_api_server_that_is_away_for_a_while() {
    for reply in [
        Reply::Broken,
        Reply::Lost,
        Reply::refused(500),
        Reply::refused(429),
    ] {
        let mut studio = studio(&[CHORD]);
        let given = reply.clone();
        studio.desk.api.answer(move |_| given.clone());
        studio.go_on(ADDRESS, 20).await;
        studio.desk.api.recover();
        studio.go_on(ADDRESS, 120).await;
        assert_eq!((&*studio.chords(), studio.asked()), (ALL, 3), "{reply:?}");
    }
}

/// A finder that is fast has the chords before the take is in its Song.
#[tokio::test(start_paused = true)]
async fn the_chords_wait_for_their_take() {
    let mut studio = studio(&[CHORD]);
    let whole = studio.song();
    studio.change("/spec/takes", json!([]));
    studio
        .asker
        .ask(ADDRESS, takes_to_hear([&whole], is_chord_track));
    wait(Span::seconds(3)).await;
    assert_eq!(studio.chords(), "");
    studio.change("/spec/takes", json!(whole.spec.takes));
    wait(Span::seconds(10)).await;
    assert_eq!(studio.chords(), "t2:Am");
}

/// Somebody presses esc right after the last take, and the archive has the session while the
/// finder still hears it.
#[tokio::test(start_paused = true)]
async fn the_archive_is_faster_than_the_chords() {
    let mut studio = studio(&["busy", CHORD]);
    studio.go_on(ADDRESS, 1).await;
    let archive = json!({"claimName": "a", "directory": "b"});
    studio.change("/status/recordings/0/archive", archive);
    let unheard = takes_to_hear([&studio.song()], is_chord_track);
    studio.asker.ask(ADDRESS, unheard);
    assert_eq!(studio.asker.hearing("a-song"), ["t2".to_owned()].into());
    assert!(studio.asker.hearing("another").is_empty());
    studio.go_on(ADDRESS, 60).await;
    assert_eq!(studio.chords(), "t2:Am");
    assert_eq!(studio.song().status.chords[0].inputs, ["guitar"]);
}

/// The other takes get their chords all the same.
#[tokio::test(start_paused = true)]
async fn a_take_that_the_finder_never_finishes() {
    let mut studio = studio(&["slow", "slow", CHORD]);
    for _ in 0..180 {
        studio.go_on(ADDRESS, 1).await;
        wait(Span::seconds(9)).await;
    }
    assert_eq!((&*studio.chords(), studio.asked()), ("t1:Am t3:Am", 4));
    assert!(studio.asker.hearing("a-song").is_empty());
}

/// Somebody gives the take another input while the finder still hears the one before.
#[tokio::test(start_paused = true)]
async fn a_take_gets_another_input_in_the_middle() {
    let mut studio = studio(&["busy", CHORD]);
    studio.go_on(ADDRESS, 1).await;
    studio.change("/spec/takes/1/inputs", json!(["bass"]));
    studio.go_on(ADDRESS, 60).await;
    let chords = studio.song().status.chords;
    let held: Vec<_> = chords.iter().filter(|held| held.take == "t2").collect();
    assert_eq!(
        (held.len(), &*held[0].inputs),
        (1, &["bass".to_owned()][..])
    );
}

/// A take that the API server refuses keeps no other one from its chords.
#[tokio::test(start_paused = true)]
async fn an_api_server_that_never_takes_the_chords() {
    let mut studio = studio(&[CHORD]);
    studio.desk.api.answer(|asked| {
        if asked.is_write() {
            Reply::refused(422)
        } else {
            Reply::Usual
        }
    });
    studio.go_on(ADDRESS, 5).await;
    assert_eq!(studio.asked(), 3);
    let why = "the Song a-song has no chords for the take t2: the API server answered 422 Unprocessable Entity";
    assert_eq!(studio.desk.logs()[0], why);
}

/// The operator writes the other half of the status at the same moment, and the chords of a take
/// that somebody removed go.
#[tokio::test(start_paused = true)]
async fn the_operator_writes_the_status_too() {
    let mut studio = studio(&[CHORD]);
    studio.change(
        "/status/chords",
        json!([{"take": "t9", "inputs": ["guitar"]}]),
    );
    let api: FakeApi = studio.desk.api.clone();
    let mut is_first = true;
    studio.desk.api.answer(move |asked| {
        if asked.is_write() && std::mem::take(&mut is_first) {
            let api = api.clone();
            tokio::spawn(async move {
                api.edit::<Song>("music", "a-song", |song| {
                    song["status"]["recordings"][0]["frames"] = json!(9_600_000);
                });
            });
            return Reply::Late(Duration::from_millis(10));
        }
        Reply::Usual
    });
    studio.go_on(ADDRESS, 60).await;
    assert_eq!(studio.chords(), ALL);
    assert_eq!(studio.song().status.recordings[0].frames, 9_600_000);
    assert_eq!(studio.asked(), 3);
}
