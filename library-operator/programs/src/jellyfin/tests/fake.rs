//! A Jellyfin that answers from a value: its users, its items, and the progress of each user.

use std::collections::HashMap;
use std::io::{BufRead, BufReader, Cursor, Read, Write};
use std::net::{TcpListener, TcpStream};
use std::sync::{Arc, Condvar, Mutex, MutexGuard};
use std::thread;
use std::time::Duration;

use serde_json::{Value, json};

use super::KEY;
use crate::http::{Key, Method, Request, Response, Secret, Transport};

/// One request as the server got it.
#[derive(Clone, Debug, PartialEq)]
pub struct Asked {
    pub method: &'static str,
    pub uri: String,
    pub body: Value,
}

#[derive(Default)]
pub struct Jellyfin {
    held: Mutex<Held>,
    changed: Condvar,
}

#[derive(Default)]
struct Held {
    server: Value,
    asked: Vec<Asked>,
    /// The answers to a path with this text wait.
    gate: Option<&'static str>,
}

impl Jellyfin {
    pub fn new(server: Value) -> Self {
        let held = Held {
            server,
            ..Held::default()
        };
        Jellyfin {
            held: Mutex::new(held),
            changed: Condvar::default(),
        }
    }

    fn held(&self) -> MutexGuard<'_, Held> {
        self.held.lock().unwrap()
    }

    pub fn take(&self) -> Vec<Asked> {
        std::mem::take(&mut self.held().asked)
    }

    pub fn replace(&self, server: Value) {
        self.held().server = server;
    }

    pub fn set(&self, name: &str, value: Value) {
        self.held().server[name] = value;
    }

    /// Holds back every answer to a path that has the text, until `open`.
    pub fn hold(&self, path: &'static str) {
        self.held().gate = Some(path);
    }

    pub fn open(&self) {
        self.held().gate = None;
        self.changed.notify_all();
    }

    /// Waits until the server got a request with the text.
    pub fn until_asked(&self, path: &str) {
        let (_held, late) = self
            .changed
            .wait_timeout_while(self.held(), Duration::from_secs(5), |held| {
                !held.asked.iter().any(|asked| asked.uri.contains(path))
            })
            .unwrap();
        assert!(!late.timed_out(), "nobody asked for {path}");
    }
}

/// Serves a Jellyfin on a port of this machine, and returns its address.
pub fn served(jellyfin: &Arc<Jellyfin>) -> String {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let address = format!("http://{}", listener.local_addr().unwrap());
    let jellyfin = Arc::clone(jellyfin);
    thread::spawn(move || {
        for stream in listener.incoming() {
            let jellyfin = Arc::clone(&jellyfin);
            thread::spawn(move || serve(&jellyfin, stream.unwrap()));
        }
    });
    address
}

fn serve(jellyfin: &Jellyfin, mut stream: TcpStream) {
    let mut reader = BufReader::new(stream.try_clone().unwrap());
    let mut first = String::new();
    while reader.read_line(&mut first).is_ok_and(|read| read > 0) {
        let (mut length, mut key) = (0, String::new());
        for line in reader
            .by_ref()
            .lines()
            .map(Result::unwrap)
            .take_while(|line| !line.is_empty())
        {
            let (name, value) = line.split_once(": ").unwrap();
            match name.to_lowercase().as_str() {
                "content-length" => length = value.parse().unwrap(),
                "authorization" => key = value.to_string(),
                _ => {}
            }
        }
        let mut body = vec![0; length];
        reader.read_exact(&mut body).unwrap();
        let (method, rest) = first.split_once(' ').unwrap();
        let request = Request {
            method: if method == "POST" {
                Method::Post
            } else {
                Method::Get
            },
            address: format!("http://jellyfin.example{}", rest.split(' ').next().unwrap()),
            headers: Vec::new(),
            key: Some(Key::Header("authorization", "", Secret::new(key))),
            body,
            time: Duration::ZERO,
            long_body: false,
        };
        let answer = jellyfin.send(&request).unwrap();
        let mut text = Vec::new();
        answer.body.take(u64::MAX).read_to_end(&mut text).unwrap();
        let length = if answer.status == 204 {
            String::new()
        } else {
            format!("Content-Length: {}\r\n", text.len())
        };
        // The client can be gone.
        let _ = write!(stream, "HTTP/1.1 {} X\r\n{length}\r\n", answer.status);
        let _ = stream.write_all(&text);
        first.clear();
    }
}

impl Transport for Jellyfin {
    fn send(&self, request: &Request) -> Result<Response, String> {
        let Some(Key::Header("authorization", "", sent)) = &request.key else {
            panic!("no key in {request:?}")
        };
        let wanted = format!(
            "MediaBrowser Token=\"{KEY}\", Client=\"liken\", Device=\"library-operator\", \
             DeviceId=\"library-operator\", Version=\"1\""
        );
        assert_eq!(sent.expose(), wanted);
        let uri = request
            .address
            .strip_prefix("http://jellyfin.example")
            .expect("the address of the server");
        let method = if request.method == Method::Post {
            "POST"
        } else {
            "GET"
        };
        let body = serde_json::from_slice(&request.body).unwrap_or(Value::Null);
        let mut held = self.held();
        held.asked.push(Asked {
            method,
            uri: uri.to_string(),
            body: body.clone(),
        });
        self.changed.notify_all();
        let mut held = self
            .changed
            .wait_while(held, |held| {
                held.gate.is_some_and(|gate| uri.contains(gate))
            })
            .unwrap();
        let (status, text) = answer(&mut held.server, method, uri, &body);
        Ok(Response {
            status,
            headers: Vec::new(),
            body: Box::new(Cursor::new(text.into_bytes())),
        })
    }
}

fn answer(server: &mut Value, method: &str, uri: &str, body: &Value) -> (u16, String) {
    let refused = |status| (status, "the server refused\n".to_string());
    let (path, query) = uri.split_once('?').unwrap_or((uri, ""));
    let query: HashMap<String, String> = query
        .split('&')
        .filter_map(|pair| pair.split_once('='))
        .map(|(name, value)| (name.to_string(), decoded(value)))
        .collect();
    let of = |name: &str| query.get(name).map(String::as_str).unwrap_or_default();
    if let Some(status) = server["status"].as_u64() {
        return refused(status as u16);
    }
    if path == "/Users" {
        return (
            200,
            list(&server["users"])
                .into_iter()
                .collect::<Value>()
                .to_string(),
        );
    }
    if let Some(rest) = path.strip_prefix("/UserItems/") {
        let item = decoded(
            rest.strip_suffix("/UserData")
                .expect("the path of user data"),
        );
        let key = format!("{}/{item}", of("userId"));
        if method == "GET" {
            let held = &server["userData"][&key];
            return (
                200,
                if held.is_null() {
                    json!({})
                } else {
                    held.clone()
                }
                .to_string(),
            );
        }
        if server["refuseItem"].as_str() == Some(&item) {
            return refused(500);
        }
        for (name, value) in body.as_object().expect("an update") {
            server["userData"][&key][name] = value.clone();
        }
        return (204, String::new());
    }
    assert_eq!(path, "/Items");
    if query.contains_key("ids") {
        let (items, hidden) = (list(&server["items"]), list(&server["hidden"]));
        let found: Vec<_> = items
            .into_iter()
            .chain(hidden)
            .filter(|item| item["Id"] == of("ids"))
            .take(1)
            .collect();
        return (
            200,
            json!({ "TotalRecordCount": found.len(), "Items": found }).to_string(),
        );
    }
    let (user, types) = (of("userId"), of("includeItemTypes"));
    let matched: Vec<Value> = if user.is_empty() {
        if server["refuseTypes"] == types {
            return refused(500);
        }
        let is_of = |item: &Value| types.split(',').any(|kind| item["Type"] == kind);
        list(&server["items"]).into_iter().filter(is_of).collect()
    } else {
        if server["deletedUser"] == user {
            return refused(404);
        }
        let is_played = of("isPlayed") == "true";
        if server["refuseUser"] == user && (is_played || server["refusePlayed"] != true) {
            return refused(500);
        }
        list(&server["lists"][user][if is_played { "played" } else { "resumable" }])
    };
    let limit: usize = of("limit").parse().expect("a limit");
    let limit = server["capPage"]
        .as_u64()
        .map_or(limit, |most| limit.min(most as usize));
    let start: usize = of("startIndex").parse().expect("a start");
    let page: Vec<&Value> = matched.iter().skip(start).take(limit).collect();
    let mut answer = json!({ "Items": page, "StartIndex": start });
    if server["countless"] != true {
        answer["TotalRecordCount"] = matched.len().into();
    }
    (200, answer.to_string())
}

fn list(value: &Value) -> Vec<Value> {
    value.as_array().cloned().unwrap_or_default()
}

fn decoded(text: &str) -> String {
    let (mut bytes, mut rest) = (Vec::new(), text.as_bytes());
    while let [first, tail @ ..] = rest {
        rest = match (first, tail) {
            (b'%', [high, low, tail @ ..]) => {
                let digits = [*high, *low];
                bytes.push(u8::from_str_radix(std::str::from_utf8(&digits).unwrap(), 16).unwrap());
                tail
            }
            (b'+', tail) => {
                bytes.push(b' ');
                tail
            }
            (byte, tail) => {
                bytes.push(*byte);
                tail
            }
        };
    }
    String::from_utf8(bytes).unwrap()
}
