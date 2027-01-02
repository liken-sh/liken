use super::*;
use crate::http::Secret;
use std::collections::VecDeque;
use std::time::SystemTime;

/// A provider with scripted answers: the requests that came, and the counts.
struct Fixture {
    requests: Requests,
    clock: Clock,
    end: Option<crate::ending::EndNow>,
    came: Arc<Mutex<Vec<Request>>>,
    counts: Arc<Mutex<Vec<&'static str>>>,
}

type Scripted = (u16, &'static [(&'static str, &'static str)], &'static str);

fn provider(answers: &[Scripted]) -> Fixture {
    let (ending, end) = Ending::by_hand().unwrap();
    let clock = Clock::by_hand(SystemTime::UNIX_EPOCH);
    let came: Arc<Mutex<Vec<Request>>> = Arc::default();
    let counts: Arc<Mutex<Vec<_>>> = Arc::default();
    let settings = Settings {
        provider: "tmdb",
        base: "https://api.example.org/3".to_string(),
        key: Some(Key::Query("api_key", Secret::new("s3cret"))),
        headers: vec![("user-agent", "a test".to_string())],
        pace: Duration::from_millis(50),
    };
    let left = Mutex::new(answers.iter().copied().collect::<VecDeque<_>>());
    let (seen, took) = (Arc::clone(&came), clock.clone());
    let transport = move |request: &Request| {
        seen.lock().unwrap().push(request.clone());
        took.pass(Duration::from_millis(20));
        let (status, headers, body) = left
            .lock()
            .unwrap()
            .pop_front()
            .ok_or("connection refused")?;
        let headers = headers
            .iter()
            .map(|(name, value)| (name.to_string(), value.to_string()))
            .collect();
        Ok(Response {
            status,
            headers,
            body: Box::new(body.as_bytes()),
        })
    };
    let counted = Arc::clone(&counts);
    let requests = Requests::new(settings, Arc::new(transport), clock.clone(), ending)
        .counting(move |one| counted.lock().unwrap().push(one.status));
    Fixture {
        requests,
        clock,
        end: Some(end),
        came,
        counts,
    }
}

fn seconds_waited(fixture: &Fixture) -> Vec<u64> {
    let waited = fixture.clock.waited();
    waited
        .iter()
        .map(Duration::as_secs)
        .filter(|seconds| *seconds > 0)
        .collect()
}

#[test]
fn an_answer_is_read_as_json() {
    let tmdb = provider(&[(200, &[], r#"{"id":1001}"#)]);
    let found: serde_json::Value = tmdb
        .requests
        .get("/find", &[("year", "1982"), ("query", "A B")])
        .unwrap();
    assert_eq!(found["id"], 1001);
    let came = tmdb.came.lock().unwrap();
    assert_eq!(
        came[0].address,
        "https://api.example.org/3/find?query=A+B&year=1982"
    );
    assert_eq!(
        came[0].headers[0],
        ("accept", "application/json".to_string())
    );
    assert_eq!(came[0].headers[1], ("user-agent", "a test".to_string()));
    assert!(came[0].key.is_some());
}

#[test]
fn requests_keep_the_pace() {
    let tmdb = provider(&[(200, &[], "1"), (200, &[], "2"), (200, &[], "3")]);
    for want in 1..=3 {
        assert_eq!(tmdb.requests.get::<i32>("/a", &[]), Ok(want));
    }
    assert_eq!(tmdb.clock.waited(), [Duration::from_millis(30); 2]);
}

#[test]
fn a_cooldown_is_what_the_provider_says() {
    let cases: [(&'static [(&str, &str)], u64); 6] = [
        (&[], 10),
        (&[("retry-after", "7")], 7),
        (&[("retry-after", "soon")], 10),
        (
            &[("x-ratelimit-remaining", "0"), ("x-ratelimit-reset", "4")],
            4,
        ),
        (
            &[("x-ratelimit-remaining", "3"), ("x-ratelimit-reset", "4")],
            10,
        ),
        (
            &[
                ("x-usagelimit-remaining", "0"),
                ("x-usagelimit-reset", "9"),
                ("x-ratelimit-remaining", "0"),
            ],
            9,
        ),
    ];
    for (headers, want) in cases {
        let tmdb = provider(&[(429, headers, ""), (200, &[], "1")]);
        assert_eq!(tmdb.requests.get::<i32>("/a", &[]), Ok(1));
        assert_eq!(seconds_waited(&tmdb), [want], "{headers:?}");
        assert_eq!(*tmdb.counts.lock().unwrap(), ["429", "2xx"]);
    }
}

#[test]
fn a_long_cooldown_and_a_third_refusal_are_failures() {
    let day = provider(&[(429, &[("retry-after", "61")], " spent \n")]);
    let failed = day.requests.get::<i32>("/a", &[]).unwrap_err();
    assert_eq!(failed.to_string(), "tmdb /a: 429: spent");
    assert!(seconds_waited(&day).is_empty());
    let busy = provider(&[(429, &[][..], ""); 3]);
    assert!(
        busy.requests
            .get::<i32>("/a", &[])
            .unwrap_err()
            .answered_with(429)
    );
    assert_eq!(seconds_waited(&busy), [10, 10]);
}

#[test]
fn each_failure_says_what_was_asked() {
    for (answers, want, count) in [
        (
            &[(404, &[][..], "no such title")][..],
            "tmdb /a: 404: no such title",
            "4xx",
        ),
        (&[(503, &[], "")], "tmdb /a: 503: ", "5xx"),
        (&[(304, &[], "")], "tmdb /a: 304: ", "error"),
        (&[], "tmdb /a: connection refused", "error"),
        (
            &[(200, &[], "<html>")],
            "tmdb /a: reading the answer: expected value at line 1 column 1",
            "2xx",
        ),
    ] {
        let tmdb = provider(answers);
        let failed = tmdb.requests.get::<i32>("/a", &[]).unwrap_err();
        assert_eq!(String::from(failed), want);
        assert_eq!(*tmdb.counts.lock().unwrap(), [count]);
    }
}

#[test]
fn a_file_is_asked_for_without_a_key() {
    let tmdb = provider(&[(200, &[], "pixels"), (200, &[], ""), (404, &[], "gone")]);
    let address = "https://images.example.org/a.jpg";
    assert_eq!(tmdb.requests.file(address), Ok(b"pixels".to_vec()));
    assert!(tmdb.came.lock().unwrap()[0].key.is_none());
    let empty = tmdb.requests.file(address).unwrap_err();
    assert_eq!(
        empty.to_string(),
        format!("tmdb {address}: 200: the answer was empty")
    );
    assert!(tmdb.requests.file(address).unwrap_err().answered_with(404));
}

#[test]
fn a_file_goes_where_it_is_wanted_up_to_its_limit() {
    let tmdb = provider(&[(429, &[], "no"), (200, &[], "film"), (200, &[], "films")]);
    let (mut into, time) = (Vec::new(), Duration::from_secs(600));
    assert_eq!(
        tmdb.requests
            .file_into("https://example.org/a", &mut into, time, 4),
        Ok(4)
    );
    assert_eq!(into, b"film");
    assert_eq!(tmdb.came.lock().unwrap()[1].time, time);
    let failed = tmdb
        .requests
        .file_into("https://example.org/a", &mut into, time, 4)
        .unwrap_err();
    assert_eq!(
        failed.to_string(),
        "tmdb https://example.org/a: the answer has more than 4 bytes"
    );
}

#[test]
fn the_end_cuts_a_cooldown_short() {
    let mut tmdb = provider(&[(429, &[], "")]);
    tmdb.end.take();
    assert_eq!(
        tmdb.requests.get::<i32>("/a", &[]),
        Err(Failed::Ended(Ended))
    );
    assert_eq!(Failed::from(Ended).to_string(), Ended.to_string());
}
