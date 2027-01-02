use std::collections::BTreeMap;
use std::path::Path;
use std::sync::Mutex;
use std::time::{Duration, UNIX_EPOCH};

use super::super::tests::{Recorded, THEN, answer, opened, without_reasons};
use super::*;
use crate::clock::Clock;
use crate::ending::Ending;
use crate::environment::Environment;
use crate::http::query::sendable;
use crate::http::{Key, Method, Request, Response, redirect};

/// The requests to each host, each as its first line and its headers.
#[derive(Default)]
pub(in crate::close) struct Asked(Mutex<BTreeMap<String, Vec<String>>>);

impl Asked {
    pub fn requests(&self) -> BTreeMap<String, Vec<String>> {
        self.0.lock().unwrap().clone()
    }

    /// Notes a request, and returns its host and how many came before it.
    fn take(&self, request: &Request) -> (String, usize) {
        let address = sendable(&request.address);
        let (_, rest) = address.split_once("://").unwrap();
        let (host, path) = rest.split_at(rest.find('/').unwrap());
        let host = host.rsplit('@').next().unwrap();
        let (method, body) = match request.method {
            Method::Post => ("POST", request.file.is_some()),
            _ => ("GET", request.file.is_some()),
        };
        let mut headers: Vec<String> = request
            .headers
            .iter()
            .map(|(name, value)| format!("{name}: {value}"))
            .collect();
        if let Some(Key::Header(name, before, key)) = &request.key {
            headers.push(format!("{name}: {before}{}", key.expose()));
        }
        headers.sort();
        let text = format!("{method} {path} {body} {headers:?}");
        let mut asked = self.0.lock().unwrap();
        let of_the_host = asked.entry(host.to_owned()).or_default();
        of_the_host.push(text);
        (host.to_owned(), of_the_host.len() - 1)
    }
}

/// The recorded requests in the same form. The client of the network adds the other headers.
pub(in crate::close) fn plain(
    requests: &BTreeMap<String, Vec<String>>,
) -> BTreeMap<String, Vec<String>> {
    let plain = |request: &String| {
        let (first, headers) = request.split_once("\r\n").unwrap();
        let (line, _) = first.rsplit_once(' ').unwrap();
        let mut headers: Vec<String> = headers
            .lines()
            .map(|line| line.split_once(": ").unwrap())
            .map(|(name, value)| format!("{}: {value}", name.to_lowercase()))
            .collect();
        let body = headers
            .iter()
            .any(|header| header.starts_with("content-length"));
        // No receiver needs to know where a redirect came from.
        let of_the_client = [
            "host: ",
            "content-length: ",
            "accept-encoding: ",
            "connection: ",
            "referer: ",
        ];
        headers.retain(|header| !of_the_client.iter().any(|name| header.starts_with(name)));
        headers.sort();
        format!("{line} {body} {headers:?}")
    };
    let all = requests
        .iter()
        .map(|(host, requests)| (host.clone(), requests.iter().map(plain).collect()));
    all.collect()
}

/// Receivers that give the recorded answers in turn. The last one repeats, and a host without an
/// answer is not there.
pub(in crate::close) fn receiver_of<'a>(
    asked: &'a Asked,
    answers: &'a BTreeMap<String, Vec<String>>,
) -> impl Fn(&Request) -> Result<Response, String> + Send + Sync + 'a {
    |request| redirect::follow(request, |request| answer_of(asked, answers, request))
}

fn answer_of(
    asked: &Asked,
    answers: &BTreeMap<String, Vec<String>>,
    request: &Request,
) -> Result<Response, String> {
    let host = request.address.split("://").nth(1).unwrap_or_default();
    let host = host.split('/').next().unwrap().rsplit('@').next().unwrap();
    let Some(answers) = answers.get(host) else {
        return Err("connection refused".to_owned());
    };
    let (_, before) = asked.take(request);
    let given = &answers[before.min(answers.len() - 1)];
    let (status, location) = match given.split_once(' ') {
        Some((status, location)) => (status, Some(location)),
        None => (given.as_str(), None),
    };
    Ok(answer(status.parse().unwrap(), location))
}

#[test]
fn each_receiver_gets_the_recorded_requests() {
    let recorded: Recorded =
        serde_json::from_str(include_str!("../../../testdata/close/answers.json")).unwrap();
    let environment: Environment = recorded.environment.into_iter().collect();
    let (asked, answers) = (Asked::default(), recorded.receivers.unwrap());
    let (ending, _end) = Ending::by_hand().unwrap();
    let mut refusals = Vec::new();
    for receiver in post::receivers(&environment) {
        // Each has the time for itself.
        let clock = Clock::by_hand(UNIX_EPOCH + Duration::from_secs(THEN));
        let transport = receiver_of(&asked, &answers);
        let posted = receiver.post(&transport, Path::new("document"), &clock, &ending);
        if let Err(why) = posted {
            refusals.push(receiver.refusal(&why));
        }
    }
    assert_eq!(asked.requests(), plain(&recorded.requests));
    let run = recorded.after["runs"]
        .iter()
        .find(|run| run.contains("'webhooks'"))
        .unwrap();
    let told = run
        .split("0,0,'',")
        .nth(1)
        .unwrap()
        .trim_start_matches('\'');
    let told = told.strip_suffix("','',0").unwrap_or(told);
    assert_eq!(without_reasons(&refusals.join("; ")), without_reasons(told));
}

#[test]
fn a_receiver_that_never_answers_has_two_minutes() {
    let environment = Environment::from([("LIBRARY_WEBHOOKS", r#"["http://one.test/"]"#)]);
    let receiver = post::receivers(&environment).pop().unwrap();
    let (ending, end) = Ending::by_hand().unwrap();
    let clock = Clock::by_hand(UNIX_EPOCH);
    let times = Mutex::new(Vec::new());
    let silent = |request: &Request| {
        times.lock().unwrap().push(request.time.as_secs());
        clock.pass(request.time);
        Err("no answer".to_owned())
    };
    let why = receiver
        .post(&silent, Path::new("document"), &clock, &ending)
        .unwrap_err();
    assert_eq!(why, "sending the request: no answer");
    assert_eq!(*times.lock().unwrap(), [30, 30, 30, 23]);

    drop(end);
    times.lock().unwrap().clear();
    receiver
        .post(&silent, Path::new("document"), &clock, &ending)
        .unwrap_err();
    assert_eq!(times.lock().unwrap().len(), 1);
}

#[test]
fn a_note_that_can_not_be_read_posts_nothing() {
    let hook = ("LIBRARY_WEBHOOKS", r#"["http://one.test/"]"#);
    for (phases, notes, why) in [
        (false, &[][..], "the scan noted no videos before the walk"),
        (true, &[], "the scan noted no videos before the walk"),
        (
            true,
            &[("videos-before.json", "{")],
            "reading the note videos-before.json",
        ),
        (
            true,
            &[("videos-before.json", "{}"), ("rows-before.json", "[")],
            "reading the note rows-before.json",
        ),
    ] {
        let none = ("LIBRARY_PHASES", "");
        let environment = if phases { vec![hook] } else { vec![hook, none] };
        let opened = opened(&environment, "");
        for (name, note) in notes {
            std::fs::write(opened.phases.path().join(name), note).unwrap();
        }
        super::super::run(&opened.program, &|_: &Request| panic!("nothing to post")).unwrap();
        let lines = opened.lines.take().join("\n");
        assert!(
            lines.contains(&format!("posts no webhook: {why}")),
            "{lines}"
        );
    }
}
