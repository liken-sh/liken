//! Reads the waves of the layers from `GET /waves`, beside the stream.

use std::collections::VecDeque;
use std::io::{BufRead, BufReader};
use std::sync::{Arc, Condvar, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};

use super::waves::COUNT;
use super::{Piece, Request};

/// How many waves are read at the same time. The player has room for 16 readers,
/// and a wave whose file is slow holds up only one of these.
const READERS: usize = 4;

/// The longest wait for the player's next word. It reads a file of the archive
/// before it answers.
const TIMEOUT: Duration = Duration::from_secs(10);

/// The wait before the next try. Nothing tells the screen that a file is there
/// again.
const AGAIN: Duration = Duration::from_secs(2);

/// Takes each piece of a wave as it arrives, and says whether somebody still
/// wants more.
type Pass = Box<dyn Fn(Piece) -> bool + Send + Sync>;

/// What the page needs, and what isn't read yet.
#[derive(Default)]
struct Work {
    wanted: Vec<Request>,
    waiting: VecDeque<(Instant, Request)>,
}

struct Desk {
    work: Mutex<Work>,
    changed: Condvar,
    /// Where `control` serves the waves.
    url: String,
    pass: Pass,
}

/// Reads the waves that a page needs.
pub struct Fetch(Arc<Desk>);

/// How an answer ended.
#[derive(Debug, PartialEq)]
enum End {
    Whole,
    /// `control` doesn't know this wave any more, or the page doesn't.
    Gone,
    Early,
}

/// One line of an answer.
#[derive(serde::Deserialize)]
struct Line {
    from: i64,
    #[serde(default)]
    peaks: Vec<Option<f32>>,
}

impl Fetch {
    pub fn new(url: String, pass: Pass) -> Self {
        let desk = Arc::new(Desk {
            work: Mutex::default(),
            changed: Condvar::new(),
            url,
            pass,
        });
        for _ in 0..READERS {
            let desk = desk.clone();
            std::thread::spawn(move || desk.read_all());
        }
        Self(desk)
    }

    /// Reads these waves, and stops to read every other one.
    pub fn want(&self, wanted: Vec<Request>) {
        let mut work = self.0.work();
        if work.wanted == wanted {
            return;
        }
        work.waiting.retain(|(_, one)| wanted.contains(one));
        let now = Instant::now();
        for one in &wanted {
            if !work.wanted.contains(one) {
                work.waiting.push_back((now, one.clone()));
            }
        }
        work.wanted = wanted;
        self.0.changed.notify_all();
    }
}

impl Desk {
    fn work(&self) -> MutexGuard<'_, Work> {
        self.work.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn read_all(&self) {
        let agent: ureq::Agent = ureq::Agent::config_builder()
            // The address is in this pod, so no proxy can reach it.
            .proxy(None)
            .timeout_connect(Some(TIMEOUT))
            .timeout_recv_response(Some(TIMEOUT))
            .timeout_per_read(Some(TIMEOUT))
            .build()
            .into();
        loop {
            let request = self.next();
            if self.read(&agent, &request) == End::Early {
                let mut work = self.work();
                if work.wanted.contains(&request) {
                    work.waiting.push_back((Instant::now() + AGAIN, request));
                    self.changed.notify_all();
                }
            }
        }
    }

    /// Waits for the next request.
    fn next(&self) -> Request {
        let mut work = self.work();
        loop {
            let now = Instant::now();
            let due = work.waiting.iter().position(|(at, _)| *at <= now);
            if let Some((_, request)) = due.and_then(|i| work.waiting.remove(i)) {
                return request;
            }
            let first = work.waiting.iter().map(|(at, _)| *at - now).min();
            work = match first {
                Some(time) => {
                    let woken = self.changed.wait_timeout(work, time);
                    woken.unwrap_or_else(PoisonError::into_inner).0
                }
                None => {
                    let woken = self.changed.wait(work);
                    woken.unwrap_or_else(PoisonError::into_inner)
                }
            };
        }
    }

    fn read(&self, agent: &ureq::Agent, request: &Request) -> End {
        let Request {
            wave, from, step, ..
        } = request;
        let ask = agent
            .get(&self.url)
            .query("wave", wave)
            .query("from", from.to_string())
            .query("step", step.to_string())
            .query("count", COUNT.to_string());
        let answer = match ask.call() {
            Ok(answer) => answer,
            Err(ureq::Error::StatusCode(404 | 400)) => return End::Gone,
            Err(_) => return End::Early,
        };
        let mut known = [false; COUNT];
        for line in BufReader::new(answer.into_body().into_reader()).lines() {
            let Ok(line) = line else { return End::Early };
            let Ok(line) = serde_json::from_str::<Line>(&line) else {
                continue;
            };
            if !self.work().wanted.contains(request) {
                return End::Gone;
            }
            let first = (line.from - from) / step;
            let places = (first..).take(line.peaks.len());
            for place in places.filter_map(|place| usize::try_from(place).ok()) {
                if let Some(known) = known.get_mut(place) {
                    *known = true;
                }
            }
            let piece = Piece {
                request: request.clone(),
                from: line.from,
                peaks: line.peaks,
                whole: false,
            };
            if !(self.pass)(piece) {
                return End::Gone;
            }
        }
        if !known.iter().all(|known| *known) {
            return End::Early;
        }
        (self.pass)(Piece {
            request: request.clone(),
            from: *from,
            peaks: Vec::new(),
            whole: true,
        });
        End::Whole
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{Read, Write};
    use std::net::TcpListener;
    use std::sync::mpsc::{Receiver, channel};

    /// The limit on a wait for the threads under test.
    const LIMIT: Duration = Duration::from_secs(20);

    fn request(wave: &str) -> Request {
        Request {
            wave: wave.into(),
            from: 0,
            step: 7200,
            rate: 48000,
        }
    }

    /// A line with this many values from this place on.
    fn line(from: usize, count: usize) -> String {
        let peaks = vec!["-20.5"; count].join(",");
        format!(
            "{{\"layer\":\"l1\",\"from\":{},\"step\":7200,\"peaks\":[{peaks}]}}\n",
            from * 7200
        )
    }

    fn answer(status: &str, lines: &str) -> String {
        format!("HTTP/1.1 {status}\r\nConnection: close\r\n\r\n{lines}")
    }

    /// Gives these answers one after the other, and what the screen receives and
    /// asks for.
    fn serve(answers: Vec<String>) -> (Fetch, Receiver<Piece>, Receiver<String>) {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let url = format!("http://{}/waves", listener.local_addr().unwrap());
        let (asked, asks) = channel();
        std::thread::spawn(move || {
            for answer in answers {
                let (mut client, _) = listener.accept().unwrap();
                let mut bytes = [0; 1024];
                let n = client.read(&mut bytes).unwrap();
                let text = String::from_utf8_lossy(&bytes[..n]);
                let _ = asked.send(text.lines().next().unwrap_or_default().to_owned());
                client.write_all(answer.as_bytes()).unwrap();
            }
        });
        let (sender, pieces) = channel();
        let pass = move |piece| sender.send(piece).is_ok();
        (Fetch::new(url, Box::new(pass)), pieces, asks)
    }

    fn next(pieces: &Receiver<Piece>) -> (i64, usize, bool) {
        let piece = pieces.recv_timeout(LIMIT).expect("no piece came");
        (piece.from / 7200, piece.peaks.len(), piece.whole)
    }

    #[test]
    fn a_wave_arrives_in_pieces_and_then_it_is_whole() {
        let lines = line(0, 100) + &line(100, 300) + "not JSON\n";
        let (fetch, pieces, asks) = serve(vec![answer("200 OK", &lines)]);
        fetch.want(vec![request("l1-4")]);
        assert_eq!(next(&pieces), (0, 100, false));
        assert_eq!(next(&pieces), (100, 300, false));
        assert_eq!(next(&pieces), (0, 0, true));
        let ask = asks.recv_timeout(LIMIT).unwrap();
        assert_eq!(
            ask,
            "GET /waves?wave=l1-4&from=0&step=7200&count=400 HTTP/1.1"
        );
    }

    #[test]
    fn an_answer_that_ended_early_is_asked_for_again() {
        let (fetch, pieces, _asks) = serve(vec![
            answer("503 Service Unavailable", ""),
            answer("200 OK", &line(0, 100)),
            answer("200 OK", &line(0, 400)),
        ]);
        fetch.want(vec![request("l1-4")]);
        assert_eq!(next(&pieces), (0, 100, false));
        assert_eq!(next(&pieces), (0, 400, false));
        assert_eq!(next(&pieces), (0, 0, true));
    }

    /// The next line of the stream has another name for it.
    #[test]
    fn a_wave_that_control_does_not_know_waits_for_its_next_name() {
        let (fetch, pieces, asks) = serve(vec![
            answer("404 Not Found", ""),
            answer("200 OK", &line(0, 400)),
        ]);
        fetch.want(vec![request("l1-4")]);
        assert!(asks.recv_timeout(LIMIT).unwrap().contains("l1-4"));
        fetch.want(vec![request("l1-5")]);
        assert!(asks.recv_timeout(LIMIT).unwrap().contains("l1-5"));
        assert_eq!(next(&pieces), (0, 400, false));
        assert_eq!(next(&pieces), (0, 0, true));
    }
}
