//! Posts the document to one receiver, until it takes it or says that it never will.

use std::io::Read;
use std::path::Path;
use std::time::Duration;

use crate::clock::Clock;
use crate::ending::Ending;
use crate::environment::Environment;
use crate::http::{Key, Method, Request, Secret, Transport};

/// The addresses as a JSON list, and the prefix of a variable with the token for the address of one
/// place in the list.
const WEBHOOKS_VARIABLE: &str = "LIBRARY_WEBHOOKS";
const TOKEN_VARIABLE: &str = "LIBRARY_WEBHOOK_TOKEN_";

/// How long the program tries one receiver. The next Job of the library waits for this one.
const WITHIN: Duration = Duration::from_secs(2 * 60);
const FIRST_PAUSE: Duration = Duration::from_secs(1);
const LONGEST_PAUSE: Duration = Duration::from_secs(30);
const REQUEST: Duration = Duration::from_secs(30);

/// The most that is read of an answer, whose text nobody needs.
const LONGEST_ANSWER: u64 = 64 * 1024;

pub(super) struct Receiver {
    /// The place in `spec.webhooks`, from 1 on.
    position: usize,
    address: String,
    token: Option<Secret>,
}

pub(super) fn receivers(environment: &Environment) -> Vec<Receiver> {
    let addresses = environment.json_names(WEBHOOKS_VARIABLE).into_iter();
    addresses
        .enumerate()
        .map(|(at, address)| {
            let token = environment.text(&format!("{TOKEN_VARIABLE}{at}"));
            Receiver {
                position: at + 1,
                address,
                token: (!token.is_empty()).then(|| Secret::new(token)),
            }
        })
        .collect()
}

/// Why a post failed, and whether another one can do better.
struct Failure {
    why: String,
    is_final: bool,
}

impl Receiver {
    /// A failure with the place and the host of the address. The rest of it can have a key.
    pub fn refusal(&self, why: &str) -> String {
        format!("webhook {} ({}): {why}", self.position, host(&self.address))
    }

    pub fn post(
        &self,
        transport: &dyn Transport,
        document: &Path,
        clock: &Clock,
        ending: &Ending,
    ) -> Result<(), String> {
        let until = clock.running() + WITHIN;
        let mut pause = FIRST_PAUSE;
        loop {
            let left = until.saturating_sub(clock.running());
            let failure = match self.post_once(transport, document, left.min(REQUEST)) {
                Ok(()) => return Ok(()),
                Err(failure) => failure,
            };
            let left = until.saturating_sub(clock.running());
            if failure.is_final
                || clock.wait(ending, pause.min(left)).is_err()
                || until <= clock.running()
            {
                return Err(failure.why);
            }
            pause = (pause * 2).min(LONGEST_PAUSE);
        }
    }

    fn post_once(
        &self,
        transport: &dyn Transport,
        document: &Path,
        time: Duration,
    ) -> Result<(), Failure> {
        let token = self.token.clone();
        let request = Request {
            method: Method::Post,
            file: Some(document.to_owned()),
            headers: vec![
                ("content-type", "application/json".to_owned()),
                ("user-agent", "library-operator".to_owned()),
            ],
            key: token.map(|token| Key::Header("authorization", "Bearer ", token)),
            ..Request::get(&self.address, time)
        };
        let answer = transport.send(&request).map_err(|why| Failure {
            why: format!("sending the request: {why}"),
            is_final: false,
        })?;
        let status = answer.status;
        // A connection whose answer was read to its end takes the next request.
        let _ = std::io::copy(&mut answer.body.take(LONGEST_ANSWER), &mut std::io::sink());
        judge(status)
    }
}

/// The host of an address with its port, and without the name and the password before it.
fn host(address: &str) -> &str {
    let (_, rest) = address.split_once("://").unwrap_or_default();
    let place = rest.split(['/', '?', '#']).next().unwrap_or_default();
    let host = place.rsplit('@').next().unwrap_or_default();
    if host.is_empty() { "no host" } else { host }
}

fn judge(status: u16) -> Result<(), Failure> {
    if (200..300).contains(&status) {
        return Ok(());
    }
    let code = ureq::http::StatusCode::from_u16(status).ok();
    let reason = code.and_then(|code| code.canonical_reason());
    Err(Failure {
        why: format!(
            "the receiver answered {status} {}",
            reason.unwrap_or_default()
        )
        .trim_end()
        .to_owned(),
        // 408 and 429 ask for another try later.
        is_final: (400..500).contains(&status) && ![408, 429].contains(&status),
    })
}
