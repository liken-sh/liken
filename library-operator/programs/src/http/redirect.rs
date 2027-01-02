//! Where a request goes on to when a server sends it to another address.

use std::io::Read;
use std::time::Instant;

use ureq::http::Uri;

use super::{Key, Method, Request, Response};

/// The most requests for one answer. A server that leads in a circle would never end.
const MOST: usize = 10;

/// The headers that say what a body is. A request that lost its body has none of them.
const ABOUT_THE_BODY: &str = "content-type";

/// The most bytes that are read of an answer that leads to another address. A connection whose answer
/// was read to its end takes the next request.
const LARGEST: u64 = 2048;

/// Sends a request, and goes on to where each answer leads, in the time of the request.
pub fn follow(
    request: &Request,
    send: impl Fn(&Request) -> Result<Response, String>,
) -> Result<Response, String> {
    let began = Instant::now();
    let mut answer = send(request)?;
    let mut requests = 1;
    let mut last = request.clone();
    while let Some(mut to) = next(&last, answer.status, answer.header("location")) {
        if requests == MOST {
            return Err(format!("the server sent the request on {requests} times"));
        }
        let _ = std::io::copy(&mut answer.body.take(LARGEST), &mut std::io::sink());
        if !to.long_body {
            to.time = request.time.saturating_sub(began.elapsed());
        }
        // A server can write the key into the address that it names.
        answer = send(&to).map_err(|error| request.redacted(&error))?;
        requests += 1;
        last = to;
    }
    Ok(answer)
}

/// Returns the next request, or none for an answer that leads nowhere.
///
/// A key in the query belongs to the first address, and the server writes what the next one needs.
/// A key in a header goes on to the same host, on any port, and never to another one.
fn next(request: &Request, status: u16, location: Option<&str>) -> Option<Request> {
    let location = location.filter(|location| !location.is_empty())?;
    let keeps_its_body = match status {
        301..=303 => false,
        307 | 308 => true,
        _ => return None,
    };
    let address = resolved(&request.address, location);
    let mut next = Request {
        key: match &request.key {
            Some(Key::Header(..)) if is_same_host(&request.address, &address) => {
                request.key.clone()
            }
            _ => None,
        },
        address,
        ..request.clone()
    };
    if !keeps_its_body && next.method != Method::Get {
        next.method = Method::Get;
        next.body.clear();
        next.file = None;
        next.headers.retain(|(name, _)| *name != ABOUT_THE_BODY);
    }
    Some(next)
}

fn is_same_host(one: &str, other: &str) -> bool {
    let host = |address: &str| {
        let address: Uri = address.parse().ok()?;
        address.host().map(str::to_ascii_lowercase)
    };
    host(one).is_some_and(|one| host(other) == Some(one))
}

/// Returns the address that a location names when it is read at another address, by RFC 3986.
fn resolved(at: &str, location: &str) -> String {
    let location = location.split('#').next().unwrap_or_default();
    let has_scheme = location
        .split_once(':')
        .is_some_and(|(scheme, _)| !scheme.contains(['/', '?']));
    if has_scheme {
        return location.to_string();
    }
    let (scheme, rest) = at.split_once("://").unwrap_or(("http", at));
    if location.starts_with("//") {
        return format!("{scheme}:{location}");
    }
    let (host, rest) = rest.split_at(rest.find(['/', '?']).unwrap_or(rest.len()));
    let path = rest.split('?').next().unwrap_or_default();
    if location.is_empty() || location.starts_with('?') {
        return format!("{scheme}://{host}{path}{location}");
    }
    let (to, query) = location.split_at(location.find('?').unwrap_or(location.len()));
    let directory = match path.rsplit_once('/') {
        Some((directory, _)) if !to.starts_with('/') => directory,
        _ => "",
    };
    let path = without_dots(&format!("{directory}/{}", to.trim_start_matches('/')));
    format!("{scheme}://{host}{path}{query}")
}

/// Takes the steps `.` and `..` out of a path.
fn without_dots(path: &str) -> String {
    let mut steps: Vec<&str> = Vec::new();
    for step in path.split('/').skip(1) {
        match step {
            "." => {}
            ".." => drop(steps.pop()),
            step => steps.push(step),
        }
    }
    // A path that ends with such a step names a directory.
    if path.ends_with("/.") || path.ends_with("/..") {
        steps.push("");
    }
    format!("/{}", steps.join("/"))
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::http::Secret;
    use std::time::Duration;

    const AT: &str = "http://films.example:8096/web/Items?ids=7";

    fn post() -> Request {
        Request {
            method: Method::Post,
            headers: vec![
                ("accept", "application/json".to_string()),
                ("content-type", "application/json".to_string()),
            ],
            key: Some(Key::Header("authorization", "", Secret::new("s3cret"))),
            body: b"{}".to_vec(),
            ..Request::get(AT, Duration::ZERO)
        }
    }

    #[test]
    fn a_location_is_read_at_the_address_that_gave_it() {
        for (location, address) in [
            ("https://Films.example/a?b=c", "https://Films.example/a?b=c"),
            ("//other.example/a", "http://other.example/a"),
            ("/a?b=c#d", "http://films.example:8096/a?b=c"),
            ("/a:b", "http://films.example:8096/a:b"),
            ("a/b", "http://films.example:8096/web/a/b"),
            ("?ids=8", "http://films.example:8096/web/Items?ids=8"),
            ("../a/./b", "http://films.example:8096/a/b"),
            ("../../..", "http://films.example:8096/"),
            (".", "http://films.example:8096/web/"),
        ] {
            assert_eq!(resolved(AT, location), address, "{location}");
        }
        assert_eq!(
            resolved("http://films.example", "a"),
            "http://films.example/a"
        );
        assert_eq!(
            resolved("http://films.example?b", "a"),
            "http://films.example/a"
        );
    }

    #[test]
    fn a_key_goes_on_to_the_same_host_only() {
        for (location, has_key) in [
            ("/a", true),
            ("https://FILMS.example/a", true),
            ("http://films.example:9000/a", true),
            ("http://other.example/a", false),
            ("http://films.example.org/a", false),
            ("http://new.films.example/a", false),
            ("http://films.example@other.example/a", false),
            ("http://other.example/?films.example", false),
            ("http://no host/", false),
        ] {
            let next = next(&post(), 307, Some(location)).unwrap();
            assert_eq!(next.key.is_some(), has_key, "{location}");
        }
    }

    #[test]
    fn a_key_that_was_left_out_does_not_come_back() {
        let away = next(&post(), 307, Some("http://other.example/")).unwrap();
        let back = next(&away, 307, Some(AT)).unwrap();
        assert!(back.key.is_none());
    }

    #[test]
    fn a_key_in_the_query_stays_with_the_first_address() {
        let mut request = post();
        request.key = Some(Key::Query("apikey", Secret::new("s3cret")));
        let next = next(&request, 307, Some("/a")).unwrap();
        assert!(next.key.is_none());
    }

    #[test]
    fn the_status_says_whether_the_body_goes_on() {
        for (status, method, body) in [
            (301, Method::Get, ""),
            (302, Method::Get, ""),
            (303, Method::Get, ""),
            (307, Method::Post, "{}"),
            (308, Method::Post, "{}"),
        ] {
            let next = next(&post(), status, Some("/a")).unwrap();
            assert_eq!((next.method, &next.body[..]), (method, body.as_bytes()));
            assert_eq!(
                next.headers.len(),
                1 + usize::from(!body.is_empty()),
                "{status}"
            );
        }
    }

    #[test]
    fn an_answer_that_leads_nowhere_is_the_answer() {
        for (status, location) in [
            (200, Some("/a")),
            (300, Some("/a")),
            (304, Some("/a")),
            (404, Some("/a")),
            (302, None),
            (307, Some("")),
        ] {
            assert!(next(&post(), status, location).is_none(), "{status}");
        }
    }
}
