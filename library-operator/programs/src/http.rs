//! The requests of a program over HTTP.
//!
//! The key of a provider is in the query or in a header. So no error of this module has an
//! address, and a key that a library below puts into its text is taken out of it here.

mod agent;
pub(crate) mod query;
pub(crate) mod redirect;
mod secret;

use std::io::Read;
use std::path::PathBuf;
use std::time::Duration;

pub use agent::{Agent, user_agent};
pub use query::{escaped, query};
pub use secret::Secret;

/// One request.
#[derive(Clone, Debug)]
pub struct Request {
    pub method: Method,
    /// The address without the key of a provider.
    pub address: String,
    pub headers: Vec<(&'static str, String)>,
    /// The secret that the server wants.
    pub key: Option<Key>,
    /// The body of a POST or a PUT.
    pub body: Vec<u8>,
    /// A file that is the body of a POST in place of `body`, for one that does not belong in
    /// memory.
    pub file: Option<PathBuf>,
    /// How long the whole request may take, with the reading of the answer.
    pub time: Duration,
    /// Whether `time` ends with the headers of the answer. A download of many hundred megabytes
    /// takes as long as its server and its network need.
    pub long_body: bool,
}

impl Request {
    pub fn get(address: impl Into<String>, time: Duration) -> Self {
        Request {
            method: Method::Get,
            address: address.into(),
            headers: Vec::new(),
            key: None,
            body: Vec::new(),
            file: None,
            time,
            long_body: false,
        }
    }

    /// Returns the address as it goes out, with a key that belongs in the query.
    fn full_address(&self) -> String {
        match &self.key {
            Some(Key::Query(name, key)) => query::with(&self.address, name, key.expose()),
            _ => self.address.clone(),
        }
    }

    /// Returns the headers as they go out, with a key that belongs there.
    fn full_headers(&self) -> Vec<(&'static str, String)> {
        let mut headers = self.headers.clone();
        if let Some(Key::Header(name, before, key)) = &self.key {
            headers.push((name, format!("{before}{}", key.expose())));
        }
        headers
    }

    /// Takes the key out of a text that came from a library.
    fn redacted(&self, text: &str) -> String {
        match &self.key {
            Some(Key::Query(_, key) | Key::Header(_, _, key)) => key.redacted_from(text),
            None => text.to_string(),
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Method {
    Get,
    Post,
    Put,
    Delete,
}

/// How a server takes its key.
#[derive(Clone, Debug)]
pub enum Key {
    /// A parameter of the query, by its name.
    Query(&'static str, Secret),
    /// A header, by its name, and the text before the key, such as `Bearer `.
    Header(&'static str, &'static str, Secret),
}

/// The answer to a request, whatever its status is.
pub struct Response {
    pub status: u16,
    /// The names are in lower case.
    pub headers: Vec<(String, String)>,
    pub body: Box<dyn Read + Send>,
}

impl Response {
    /// Returns the value of a header, by its name in lower case.
    pub fn header(&self, name: &str) -> Option<&str> {
        self.headers
            .iter()
            .find(|(held, _)| held == name)
            .map(|(_, value)| value.as_str())
    }

    /// Whether the status is between 200 and 299.
    pub fn is_success(&self) -> bool {
        (200..300).contains(&self.status)
    }
}

/// What sends a request: an `Agent` in a program, and a function in a test. The error says why
/// there is no answer, without an address and without a key.
pub trait Transport: Send + Sync {
    fn send(&self, request: &Request) -> Result<Response, String>;
}

impl<F: Fn(&Request) -> Result<Response, String> + Send + Sync> Transport for F {
    fn send(&self, request: &Request) -> Result<Response, String> {
        self(request)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_key_goes_where_the_server_wants_it() {
        let mut request = Request::get("https://example.org/?i=tt9001001", Duration::ZERO);
        request
            .headers
            .push(("accept", "application/json".to_string()));
        assert_eq!(request.full_address(), "https://example.org/?i=tt9001001");
        request.key = Some(Key::Query("apikey", Secret::new("s3&cret")));
        assert_eq!(
            request.full_address(),
            "https://example.org/?apikey=s3%26cret&i=tt9001001"
        );
        assert_eq!(request.full_headers().len(), 1);
        request.key = Some(Key::Header(
            "authorization",
            "Bearer ",
            Secret::new("s3cret"),
        ));
        assert_eq!(request.full_address(), request.address);
        assert_eq!(
            request.full_headers()[1],
            ("authorization", "Bearer s3cret".to_string())
        );
        assert!(!format!("{request:?}").contains("s3cret"));
    }
}
