//! The paths of the chord finder.

use std::io::{self, Write};
use std::net::TcpStream;

use rustix::net::{RecvFlags, recv};

use super::program::Chords;
use super::splitter;
use super::take::{NoAnswer, Question};
use crate::http::{Timed, stream_lines};

#[derive(Clone, Copy, Debug)]
pub enum Path {
    /// The chords now, a stream of lines.
    State,
    /// What became of the model, a stream too.
    Model,
    /// The chords of a take.
    Take,
    /// The kubelet asks for it.
    Health,
}

/// The paths of the program, with the state as the first one.
pub const PATHS: [(&str, Path); 4] = [
    ("/state", Path::State),
    ("/model", Path::Model),
    ("/chords", Path::Take),
    ("/healthz", Path::Health),
];

pub fn respond(connection: &TcpStream, chords: &Chords, path: Path, query: &str) -> io::Result<()> {
    let connect = || Timed::new(connection);
    let bad = |message| NoAnswer {
        status: "400 Bad Request",
        message,
    };
    let query = values(query);
    match path {
        Path::State => {
            let mut splitters = query.iter().filter(|(name, _)| name == "splitter");
            let named = splitters.next().filter(|(_, address)| !address.is_empty());
            match named.map(|(_, text)| splitter::address(text)).transpose() {
                Ok(address) => stream_lines(connect, chords.join(address)),
                Err(message) => refuse(connect(), &bad(message)),
            }
        }
        Path::Model => stream_lines(connect, chords.model()),
        Path::Take => {
            let question = Question::read(&query).map_err(bad);
            let answer =
                question.and_then(|question| chords.of_take(&question, || !has_left(connection)));
            match answer {
                Ok(answer) => {
                    let mut body = serde_json::to_vec(&answer)?;
                    body.push(b'\n');
                    send(connect(), "200 OK", "application/json", &body)
                }
                Err(why) => refuse(connect(), &why),
            }
        }
        Path::Health => {
            let status = if chords.is_healthy() {
                "200 OK"
            } else {
                "503 Service Unavailable"
            };
            send(connect(), status, "text/plain", b"")
        }
    }
}

/// Whether a client closed its connection.
fn has_left(connection: &TcpStream) -> bool {
    let flags = RecvFlags::PEEK | RecvFlags::DONTWAIT;
    let mut byte = [0; 1];
    match recv(connection, &mut byte[..], flags) {
        Ok((_, count)) => count == 0,
        Err(error) => error != rustix::io::Errno::WOULDBLOCK,
    }
}

fn refuse(connection: impl Write, why: &NoAnswer) -> io::Result<()> {
    let body = format!("{}\n", why.message);
    let kind = "text/plain; charset=utf-8";
    send(connection, why.status, kind, body.as_bytes())
}

fn send(mut connection: impl Write, status: &str, kind: &str, body: &[u8]) -> io::Result<()> {
    let length = body.len();
    let head = format!(
        "HTTP/1.1 {status}\r\nContent-Type: {kind}\r\nContent-Length: {length}\r\nConnection: close\r\n\r\n"
    );
    connection.write_all(&[head.as_bytes(), body].concat())
}

/// Reads the names and values of a query. One that isn't text is left out.
pub fn values(query: &str) -> Vec<(String, String)> {
    let pair = |pair: &str| {
        let (name, value) = pair.split_once('=').unwrap_or((pair, ""));
        Some((decoded(name)?, decoded(value)?))
    };
    let pairs = query.split('&').filter(|pair| !pair.is_empty());
    pairs.filter_map(pair).collect()
}

fn decoded(text: &str) -> Option<String> {
    let mut bytes = Vec::with_capacity(text.len());
    let mut rest = text.bytes();
    while let Some(byte) = rest.next() {
        bytes.push(match byte {
            b'+' => b' ',
            b'%' => {
                let mut digit = || char::from(rest.next()?).to_digit(16);
                (digit()? * 16 + digit()?) as u8
            }
            _ => byte,
        });
    }
    String::from_utf8(bytes).ok()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_values_of_a_query() {
        let pair = |name: &str, value: &str| (name.to_owned(), value.to_owned());
        assert_eq!(
            values("splitter=192.0.2.1%3A8080&&track=a+b&track=%zz&beat&x=%C3%A4&y=%ff"),
            [
                pair("splitter", "192.0.2.1:8080"),
                pair("track", "a b"),
                pair("beat", ""),
                pair("x", "ä")
            ]
        );
    }
}
