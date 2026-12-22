//! The connection to `control`: a thread that holds `GET /screen` open and
//! passes on each line.

use std::io::{BufRead, BufReader, Read};
use std::sync::mpsc::Sender;
use std::time::{Duration, Instant};

use crate::harness::Waker;

/// Where `control` serves the stream, on the loopback address of the pod.
pub const ADDRESS: &str = "http://127.0.0.1:8081/screen";

/// The longest that one step of a request may take. `control` sends a line
/// at least every second, so a read that takes longer than this is on a
/// connection that no longer works. It is the same length as
/// [`crate::studio::SILENCE`], after which the screen shows Unknown anyway.
const TIMEOUT: Duration = Duration::from_secs(5);

/// The wait before the next connection. Nothing tells a client that a
/// server has come back, so it has to try. It is short, because the screen
/// shows Unknown until it succeeds, and the loopback address is free.
const PAUSE: Duration = Duration::from_millis(500);

/// The longest line that the program reads, in bytes. A line of 32 tracks
/// has a few thousand. Without a limit, a stream that never ends its line
/// would fill the memory of the pod.
const LONGEST: usize = 1024 * 1024;

/// What the stream did.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Heard {
    Line(String),
    /// The stream ended, or a connection didn't open.
    End,
    /// The server had nothing to say for [`TIMEOUT`], so this side ended the
    /// stream.
    Silence,
}

/// What the stream did, and when. This thread sets the time, because the
/// loop that draws can be late. An old line that waited for the loop must
/// not count as a new one.
#[derive(Debug, Clone)]
pub struct Event {
    pub at: Instant,
    pub heard: Heard,
}

/// Follows the stream at `url` on a thread of its own, for as long as
/// somebody receives.
pub fn follow(url: String, heard: Sender<Event>, wake: Waker) {
    std::thread::spawn(move || {
        let agent: ureq::Agent = ureq::Agent::config_builder()
            // The address is in this pod. A proxy that the environment names
            // for other traffic can't reach it.
            .proxy(None)
            .timeout_connect(Some(TIMEOUT))
            .timeout_recv_response(Some(TIMEOUT))
            .timeout_per_read(Some(TIMEOUT))
            .build()
            .into();
        let pass = |event| {
            let at = Instant::now();
            let received = heard.send(Event { at, heard: event }).is_ok();
            wake();
            received
        };

        let mut told = String::new();
        loop {
            let (event, ended) = read(&agent, &url, |line| {
                told.clear();
                pass(Heard::Line(line))
            });
            // `control` can be away for minutes, so the log has each reason
            // once and not twice a second.
            if ended != told {
                eprintln!("studio-screen: {url}: {ended}, connecting again every {PAUSE:?}");
                told = ended;
            }
            if !pass(event) {
                return;
            }
            std::thread::sleep(PAUSE);
        }
    });
}

/// Opens the stream once and passes on each line until the stream ends or
/// nobody receives. Returns how it ended, and the reason for the log.
fn read(agent: &ureq::Agent, url: &str, mut pass: impl FnMut(String) -> bool) -> (Heard, String) {
    let response = match agent.get(url).call() {
        Ok(response) => response,
        Err(error) => return (ending(&error), error.to_string()),
    };
    let mut stream = BufReader::new(response.into_body().into_reader());
    loop {
        match line(&mut stream) {
            Ok(Some(line)) if line.trim().is_empty() => {}
            Ok(Some(line)) => {
                if !pass(line) {
                    return (Heard::End, "nobody receives".into());
                }
            }
            Ok(None) => return (Heard::End, "the stream ended".into()),
            Err(error) => {
                let cause = error.get_ref().and_then(|cause| cause.downcast_ref());
                return (cause.map_or(Heard::End, ending), error.to_string());
            }
        }
    }
}

/// Reads one line, or `None` at the end of the stream.
fn line(stream: &mut impl BufRead) -> std::io::Result<Option<String>> {
    let mut line = Vec::new();
    let limit = LONGEST as u64 + 1;
    stream.take(limit).read_until(b'\n', &mut line)?;
    if line.len() > LONGEST {
        return Err(std::io::Error::other(format!(
            "a line is longer than {LONGEST} bytes"
        )));
    }
    if line.is_empty() {
        return Ok(None);
    }
    let text = String::from_utf8(line).map_err(std::io::Error::other)?;
    Ok(Some(text.trim_end().into()))
}

/// Tells a server that said nothing from one that isn't there.
fn ending(error: &ureq::Error) -> Heard {
    match error {
        ureq::Error::Timeout(_) => Heard::Silence,
        _ => Heard::End,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Write;
    use std::net::TcpListener;
    use std::sync::mpsc::{Receiver, channel};

    /// The limit on a wait for the thread under test, so a broken one fails
    /// the test and doesn't hang it.
    const LIMIT: Duration = Duration::from_secs(20);

    /// A server that answers each connection with the next response and
    /// closes it, and what the stream hears from it.
    fn serve(responses: &[&str]) -> Receiver<Event> {
        let listener = TcpListener::bind("127.0.0.1:0").expect("binding a port");
        let url = format!("http://{}/screen", listener.local_addr().unwrap());
        let responses: Vec<String> = responses.iter().map(|text| text.to_string()).collect();
        std::thread::spawn(move || {
            for response in responses {
                let (mut client, _) = listener.accept().expect("accepting the client");
                let _ = client.read(&mut [0; 1024]).expect("reading the request");
                client.write_all(response.as_bytes()).expect("answering");
            }
        });
        let (sender, receiver) = channel();
        follow(url, sender, Box::new(|| {}));
        receiver
    }

    fn body(lines: &str) -> String {
        format!("HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n{lines}")
    }

    fn hear(receiver: &Receiver<Event>, count: usize) -> Vec<Heard> {
        (0..count)
            .map(|_| {
                let event = receiver.recv_timeout(LIMIT);
                event.expect("the stream went quiet").heard
            })
            .collect()
    }

    fn line(text: &str) -> Heard {
        Heard::Line(text.into())
    }

    #[test]
    fn each_line_is_passed_on_and_then_the_end() {
        let receiver = serve(&[&body("one\n\ntwo\n")]);
        assert_eq!(hear(&receiver, 3), [line("one"), line("two"), Heard::End]);
    }

    #[test]
    fn a_stream_that_ended_is_opened_again() {
        let receiver = serve(&[&body("one\n"), &body("two\n")]);
        assert_eq!(
            hear(&receiver, 4),
            [line("one"), Heard::End, line("two"), Heard::End]
        );
    }

    #[test]
    fn an_error_from_the_server_is_an_end_and_no_line() {
        let refused = "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 6\r\n\r\nready\n";
        let receiver = serve(&[refused, &body("one\n")]);
        assert_eq!(hear(&receiver, 2), [Heard::End, line("one")]);
    }

    #[test]
    fn a_line_that_never_ends_ends_the_stream() {
        let receiver = serve(&[&body(&"x".repeat(LONGEST + 1)), &body("one\n")]);
        assert_eq!(hear(&receiver, 2), [Heard::End, line("one")]);
    }

    #[test]
    fn the_longest_line_is_passed_on() {
        let longest = "x".repeat(LONGEST - 1);
        let receiver = serve(&[&body(&format!("{longest}\n"))]);
        assert_eq!(hear(&receiver, 1), [line(&longest)]);
    }

    /// A process that hangs still has its connections, and the kernel
    /// accepts new ones for it.
    #[test]
    fn a_server_that_hangs_is_silent_before_and_after_its_first_line() {
        let listener = TcpListener::bind("127.0.0.1:0").expect("binding a port");
        let url = format!("http://{}/screen", listener.local_addr().unwrap());
        let (sender, receiver) = channel();
        follow(url, sender, Box::new(|| {}));
        let (mut client, _) = listener.accept().expect("accepting the client");
        client.write_all(body("one\n").as_bytes()).unwrap();

        assert_eq!(
            hear(&receiver, 3),
            [line("one"), Heard::Silence, Heard::Silence]
        );
    }

    #[test]
    fn each_event_wakes_the_loop() {
        let (sender, _receiver) = channel();
        let (woken, wakes) = channel();
        // Nothing listens on port 1 of the loopback address.
        follow(
            "http://127.0.0.1:1/screen".into(),
            sender,
            Box::new(move || {
                let _ = woken.send(());
            }),
        );
        wakes.recv_timeout(LIMIT).expect("the end woke nobody");
    }
}
