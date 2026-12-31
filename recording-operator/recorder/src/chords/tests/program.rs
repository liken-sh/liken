//! The readers of the finder, its sound, and what it follows.

use std::io::{self, BufRead, BufReader, Read, Write};
use std::net::{TcpListener, TcpStream};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use hearing::capture::{Link, Status, Wait};
use hearing::clock::{Arrival, Cause, Reading};
use hearing::listener::Listener;
use hearing::ring::{Producer, Unmetered, ring};

use crate::chords::finder::Input;
use crate::chords::program::{Chords, Reader};
use crate::chords::state::{ChordsOfInput, Line};
use crate::http::Server;
use crate::time::monotonic;

const RATE: u32 = 16_000;

/// The end of each stream that the finder opened.
type Streams = Arc<Mutex<Vec<(Producer, Status)>>>;

/// A finder with one input. The test is PipeWire.
struct Rig {
    chords: Chords,
    streams: Streams,
    position: u64,
}

impl Rig {
    fn new() -> Self {
        let streams = Arc::new(Mutex::new(Vec::new()));
        let opened = Arc::clone(&streams);
        let open = move || Self::open(&opened);
        let guitar = Input {
            name: "guitar".into(),
            numbers: vec![9],
            splits: false,
        };
        let phone = Input {
            name: "phone".into(),
            numbers: vec![9],
            splits: true,
        };
        Self {
            chords: Chords::new(vec![guitar, phone], None, None, Arc::new(open)),
            streams,
            position: 0,
        }
    }

    fn open(streams: &Streams) -> io::Result<Listener> {
        let (producer, consumer) = ring(400_000, Unmetered(1))?;
        let status = Status::new("chords", consumer.waker());
        status.set(Link::Linked);
        streams.lock().unwrap().push((producer, status.clone()));
        Ok(Listener::of_ring(consumer, status, 1, 20))
    }

    fn count(&self) -> usize {
        self.streams.lock().unwrap().len()
    }

    fn wait_for_streams(&self, count: usize) {
        let until = Instant::now() + Duration::from_secs(10);
        while self.count() < count {
            assert!(Instant::now() < until, "the finder opened no stream");
            thread::sleep(Duration::from_millis(1));
        }
    }

    /// Three seconds of an A minor chord arrive, up to now.
    fn play(&mut self) {
        let mut streams = self.streams.lock().unwrap();
        let (producer, _) = streams.last_mut().unwrap();
        let began = monotonic() - 3_000_000_000;
        for block in 1..=120 {
            let frames = RATE / 40;
            let sample = |frame: u32| {
                let seconds = (self.position + u64::from(frame)) as f64 / f64::from(RATE);
                let tone = |hertz: f64| (std::f64::consts::TAU * hertz * seconds).sin();
                [220.0, 261.63, 329.63].map(tone).iter().sum::<f64>() as f32 * 0.05
            };
            let sound: Vec<f32> = (0..frames).map(sample).collect();
            let arrival = Arrival {
                connection: 1,
                stream: 1,
                cookie: 9,
                reopened: Cause::SignalLost,
                reading: Reading {
                    clock_id: 1,
                    discontinuity: false,
                    position: self.position,
                    duration: u64::from(frames),
                    rate: RATE,
                    nanoseconds: began + block * 25_000_000,
                    overrun: 0,
                },
                frames,
                dropped: 0,
            };
            producer.push(arrival, RATE, |_| &sound);
            self.position += u64::from(frames);
        }
    }

    fn lose(&self) {
        let status = self.streams.lock().unwrap().last().unwrap().1.clone();
        status.set(Link::Waiting(Wait::SignalLost, "no node".into()));
    }
}

/// Reads until a line has what the test waits for.
fn read(reader: &mut Reader, wanted: impl Fn(&Line) -> bool) -> Line {
    let until = Instant::now() + Duration::from_secs(20);
    loop {
        let line = reader.next().unwrap();
        if wanted(&line) {
            return line;
        }
        assert!(Instant::now() < until, "the last line is {line:?}");
    }
}

fn names(input: &ChordsOfInput) -> Option<&str> {
    let sure = input.now.as_ref().filter(|now| now.sure);
    sure.map(|now| &now.name[..])
}

#[test]
fn a_reader_gets_the_chord_that_sounds() {
    let mut rig = Rig::new();
    let mut reader = rig.chords.join(None);
    let line = reader.next().unwrap();
    assert_eq!(line.inputs.len(), 2);
    assert_eq!(names(&line.inputs[0]), None);
    rig.wait_for_streams(1);
    rig.play();
    let line = read(&mut reader, |line| names(&line.inputs[0]) == Some("Am"));
    // People hear the phone through the splitter, and nobody said when.
    assert_eq!(line.inputs[1].now, None);
    let wall = std::time::UNIX_EPOCH.elapsed().unwrap().as_nanos() as i64;
    assert!((wall - line.time).abs() < 5_000_000_000, "{line:?}");
    rig.lose();
    read(&mut reader, |line| line.inputs[0].now.is_none());
}

/// More sound waits than the finder can hear in the time of this test.
#[test]
fn a_finder_that_is_late_still_answers() {
    let mut rig = Rig::new();
    let mut reader = rig.chords.join(None);
    rig.wait_for_streams(1);
    for _ in 0..8 {
        rig.play();
    }
    for _ in 0..20 {
        let began = Instant::now();
        assert!(rig.chords.is_healthy());
        assert!(reader.next().is_some());
        let took = began.elapsed();
        assert!(took < Duration::from_secs(2), "it took {took:?}");
    }
}

/// `control` stays connected, so no new reader comes.
#[test]
fn a_client_that_cannot_start_is_tried_again() {
    let (rig, tries) = (Rig::new(), AtomicUsize::new(0));
    let streams = Arc::clone(&rig.streams);
    let open = move || match tries.fetch_add(1, Ordering::Relaxed) {
        0 => Err(io::Error::other("too many open files")),
        _ => Rig::open(&streams),
    };
    let guitar = Input {
        name: "guitar".into(),
        numbers: vec![9],
        splits: false,
    };
    let chords = Chords::new(vec![guitar], None, None, Arc::new(open));
    let _reader = chords.join(None);
    rig.wait_for_streams(1);
}

/// `control` connects again when the splitter has another pod, and when it restarts itself.
#[test]
fn a_reader_that_comes_back_finds_the_song() {
    let mut rig = Rig::new();
    assert_eq!(rig.count(), 0);
    let mut first = rig.chords.join(None);
    rig.wait_for_streams(1);
    rig.play();
    read(&mut first, |line| names(&line.inputs[0]) == Some("Am"));
    drop(first);
    let mut again = rig.chords.join(None);
    assert!(again.next().unwrap().inputs[0].now.is_some());
    assert_eq!(rig.count(), 1);
}

#[test]
fn a_finder_without_a_reader_rests() {
    let rig = Rig::new();
    let reader = rig.chords.join(None);
    rig.wait_for_streams(1);
    drop(reader);
    assert!(rig.chords.hears());
    rig.chords.rest_soon();
    let until = Instant::now() + Duration::from_secs(10);
    while rig.chords.hears() {
        assert!(Instant::now() < until, "the finder listens on");
        thread::sleep(Duration::from_millis(1));
    }
    let _again = rig.chords.join(None);
    rig.wait_for_streams(2);
}

#[test]
fn the_end_of_the_finder_ends_the_streams_of_its_readers() {
    let rig = Rig::new();
    let (mut reader, mut model) = (rig.chords.join(None), rig.chords.model());
    assert!(reader.next().is_some() && model.next().is_some());
    rig.chords.close();
    assert_eq!((reader.next(), model.next()), (None, None));
    assert_eq!(rig.chords.join(None).next(), None);
    assert!(!rig.chords.hears());
}

/// A finder hears from the splitter that people hear the phone itself, also after a restart.
#[test]
fn a_finder_follows_the_splitter() {
    let splitter = TcpListener::bind("127.0.0.1:0").unwrap();
    let address = splitter.local_addr().unwrap();
    let mut rig = Rig::new();
    let mut reader = rig.chords.join(Some(address));
    // The same address again is no other connection.
    let _second = rig.chords.join(Some(address));
    let (first, _) = splitter.accept().unwrap();
    drop(first);
    let (mut client, _) = splitter.accept().unwrap();
    client
        .write_all(b"HTTP/1.1 200 OK\r\n\r\n{\"state\":\"direct\"}\n")
        .unwrap();
    rig.wait_for_streams(1);
    // What the phone sent before the splitter said it is nothing that somebody heard.
    thread::sleep(Duration::from_millis(500));
    rig.play();
    read(&mut reader, |line| names(&line.inputs[1]) == Some("Am"));
    // Another reader knows a newer address.
    let other = TcpListener::bind("127.0.0.1:0").unwrap();
    let _third = rig.chords.join(Some(other.local_addr().unwrap()));
    other.accept().unwrap();
    let mut rest = Vec::new();
    client.read_to_end(&mut rest).unwrap();
    assert!(rest.starts_with(b"GET /state HTTP/1.1"));
}

/// Asks the server of a finder, and returns the answer up to its first line of JSON.
fn ask(request: &str) -> String {
    let rig = Rig::new();
    let server = Server::of_chords(&rig.chords);
    let socket = TcpListener::bind("127.0.0.1:0").unwrap();
    let address = socket.local_addr().unwrap();
    thread::spawn(move || server.serve(&socket));
    let mut client = TcpStream::connect(address).unwrap();
    write!(client, "{request} HTTP/1.1\r\n\r\n").unwrap();
    let mut reader = BufReader::new(client);
    let mut answer = String::new();
    while reader.read_line(&mut answer).unwrap() > 0 && !answer.ends_with("}\n") {}
    rig.chords.close();
    reader.read_to_string(&mut answer).unwrap();
    answer
}

#[test]
fn what_the_server_answers() {
    for (request, status, says) in [
        (
            "GET /state",
            "200",
            r#""inputs":[{"name":"guitar","beat":0},{"name":"phone","beat":0}]}"#,
        ),
        (
            "GET /state?splitter=192.0.2.10%3A8080",
            "200",
            r#""inputs""#,
        ),
        ("GET /state?splitter=", "200", r#""inputs""#),
        ("GET /model", "200", r#"{"name":""#),
        ("GET /healthz", "200", "Content-Length: 0"),
        (
            "GET /state?splitter=127.0.0.1:8080",
            "400",
            "want the IP address of its pod with the port 8080\n",
        ),
        ("GET /chords?rate=9", "400", "recording is \"\""),
        (
            "GET /chords?recording=a&track=b&rate=8000&from=0&frames=9",
            "404",
            "has no outbox",
        ),
        ("GET /other", "404", ""),
        ("POST /state", "405", "Allow: GET"),
    ] {
        let answer = ask(request);
        assert!(
            answer.starts_with(&format!("HTTP/1.1 {status} ")),
            "{request}: {answer}"
        );
        assert!(answer.contains(says), "{request}: {answer}");
    }
}

/// The operator's test sends these.
#[test]
fn the_questions_of_the_operator() {
    for question in include_str!("../../../testdata/chords-questions.txt").lines() {
        let answer = ask(&format!("GET {question}"));
        assert!(answer.starts_with("HTTP/1.1 200 "), "{question}: {answer}");
    }
}

/// The operator's tests read the same examples.
#[test]
fn the_examples_of_what_the_finder_says_about_its_model() {
    for example in include_str!("../../../testdata/chords-model.jsonl").lines() {
        let line: crate::chords::model::Line = serde_json::from_str(example).unwrap();
        assert_eq!(serde_json::to_string(&line).unwrap(), example);
    }
}
