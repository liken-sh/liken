//! The calls to Jellyfin's API. The API key is that of an administrator, so one client reads and
//! writes the progress of every person.

use std::io::Read;
use std::sync::Arc;

use serde::de::DeserializeOwned;
use ureq::http::StatusCode;

use super::item::{Item, Update, User, UserData};
use super::limit::Limit;
use super::listing::{self, Page};
use crate::http::{Key, Method, Request, Response, Secret, Transport, escaped};

/// How many items the client asks for in one page.
const PAGE: usize = 500;

/// The most bytes of one answer. It is far below the memory limit of the pod, so a server that
/// answers with more than a page costs one reading and not the container.
const LARGEST_ANSWER: u64 = 8 << 20;

/// The most bytes of the text of a refusal.
const LARGEST_REFUSAL: u64 = 2048;

// The queries ask for no images, because the tags and the blurred previews of the images are most
// of an item's bytes. `collapseBoxSetItems=false` keeps the members of a box set in a list: without
// it, Jellyfin 12 gives the set in their place.
const SERIES: &str = "/Items?recursive=true&includeItemTypes=Series&collapseBoxSetItems=false&fields=ProviderIds&enableImages=false";
const WORKS: &str = "/Items?recursive=true&includeItemTypes=Movie,Episode&collapseBoxSetItems=false&fields=ProviderIds&enableImages=false";
const WORKS_OF_A_USER: &str = "&recursive=true&includeItemTypes=Movie,Episode&collapseBoxSetItems=false&fields=ProviderIds&enableImages=false";

/// A list of items.
#[derive(Clone, Copy, Debug)]
pub enum List<'a> {
    Series,
    Works,
    /// The works that a user can go on with.
    Resumable(&'a str),
    /// The works that a user finished.
    Played(&'a str),
}

impl List<'_> {
    fn path(self) -> String {
        match self {
            List::Series => SERIES.to_string(),
            List::Works => WORKS.to_string(),
            List::Resumable(user) => {
                format!(
                    "/Items?userId={}{WORKS_OF_A_USER}&filters=IsResumable",
                    escaped(user)
                )
            }
            List::Played(user) => format!(
                "/Items?userId={}{WORKS_OF_A_USER}&isPlayed=true",
                escaped(user)
            ),
        }
    }
}

/// Why there is no answer, without the API key.
#[derive(Debug)]
pub struct Failure {
    why: String,
    status: Option<StatusCode>,
}

impl Failure {
    /// Whether the server says that it doesn't have what the request names.
    pub fn is_not_found(&self) -> bool {
        self.status == Some(StatusCode::NOT_FOUND)
    }
}

impl From<String> for Failure {
    fn from(why: String) -> Self {
        Failure { why, status: None }
    }
}

impl From<Failure> for String {
    fn from(failure: Failure) -> Self {
        failure.why
    }
}

/// The client of one server. A clone is the same client.
#[derive(Clone)]
pub struct Api {
    base: String,
    key: Secret,
    authorization: Secret,
    transport: Arc<dyn Transport>,
}

impl Api {
    pub fn new(address: &str, key: &str, transport: Arc<dyn Transport>) -> Self {
        // Jellyfin shows the client and the device in its dashboard.
        let authorization = format!(
            "MediaBrowser Token={key:?}, Client=\"liken\", Device=\"library-operator\", \
             DeviceId=\"library-operator\", Version=\"1\""
        );
        Api {
            base: address.strip_suffix('/').unwrap_or(address).to_string(),
            key: Secret::new(key),
            authorization: Secret::new(authorization),
            transport,
        }
    }

    pub fn users(&self, limit: &Limit) -> Result<Vec<User>, String> {
        let users: Option<Vec<User>> = self.get("/Users", limit)?;
        Ok(users.unwrap_or_default())
    }

    /// Reads a whole list, page by page, and gives each item to `each`.
    pub fn items(
        &self,
        list: List,
        limit: &Limit,
        each: &mut dyn FnMut(Item),
    ) -> Result<(), Failure> {
        let list = list.path();
        let mut start = 0;
        loop {
            let path = format!("{list}&startIndex={start}&limit={PAGE}");
            let answer = self.send(Method::Get, &path, Vec::new(), limit)?;
            let Page { items, total } = listing::read(answer.body.take(LARGEST_ANSWER), each)
                .map_err(|error| self.failed(&path, &error))?;
            start += items;
            // An empty page ends the list whatever the count is, or a wrong count would never end
            // it. A page can be shorter than the client asked for, so its length ends the list only
            // where the server gives no count.
            let ended = if total > 0 {
                start as i64 >= total
            } else {
                items < PAGE
            };
            if items == 0 || ended {
                return Ok(());
            }
        }
    }

    /// Reads one item. `GET /Items/{id}` refuses a request without a user, so this is a list of
    /// one.
    pub fn item(&self, id: &str, limit: &Limit) -> Result<Item, String> {
        let path = format!(
            "/Items?fields=ProviderIds&enableImages=false&ids={}",
            escaped(id)
        );
        let answer = self.send(Method::Get, &path, Vec::new(), limit)?;
        let mut found = None;
        listing::read(answer.body.take(LARGEST_ANSWER), &mut |item| {
            found.get_or_insert(item);
        })
        .map_err(|error| self.failed(&path, &error))?;
        found.ok_or_else(|| format!("jellyfin has no item {id}"))
    }

    pub fn user_data(&self, item: &str, user: &str, limit: &Limit) -> Result<UserData, String> {
        let data: Option<UserData> = self.get(&user_data_path(item, user), limit)?;
        Ok(data.unwrap_or_default())
    }

    pub fn update(
        &self,
        item: &str,
        user: &str,
        update: &Update,
        limit: &Limit,
    ) -> Result<(), String> {
        let body = serde_json::to_vec(update).map_err(|error| error.to_string())?;
        self.send(Method::Post, &user_data_path(item, user), body, limit)?;
        Ok(())
    }

    /// Reads a small answer whole.
    fn get<T: DeserializeOwned>(&self, path: &str, limit: &Limit) -> Result<T, String> {
        let mut text = Vec::new();
        let answer = self.send(Method::Get, path, Vec::new(), limit)?;
        answer
            .body
            .take(LARGEST_ANSWER)
            .read_to_end(&mut text)
            .map_err(|error| self.failed(path, &error.to_string()))?;
        serde_json::from_slice(&text).map_err(|error| self.failed(path, &error.to_string()))
    }

    fn send(
        &self,
        method: Method,
        path: &str,
        body: Vec<u8>,
        limit: &Limit,
    ) -> Result<Response, Failure> {
        let time = limit.left().map_err(|error| self.failed(path, &error))?;
        let mut headers = vec![("accept", "application/json".to_string())];
        if method == Method::Post {
            headers.push(("content-type", "application/json".to_string()));
        }
        let request = Request {
            method,
            address: format!("{}{path}", self.base),
            headers,
            key: Some(Key::Header("authorization", "", self.authorization.clone())),
            body,
            time,
            long_body: false,
        };
        let answer = self
            .transport
            .send(&request)
            .map_err(|error| self.failed(path, &error))?;
        if answer.is_success() {
            return Ok(answer);
        }
        let mut text = Vec::new();
        // The status says enough without the text.
        let _ = answer.body.take(LARGEST_REFUSAL).read_to_end(&mut text);
        let status = StatusCode::from_u16(answer.status).ok();
        let name = status.and_then(|status| status.canonical_reason());
        let named = format!("{} {}", answer.status, name.unwrap_or_default());
        let text = String::from_utf8_lossy(&text);
        Err(Failure {
            why: self.failed(path, &format!("{}: {}", named.trim_end(), text.trim())),
            status,
        })
    }

    /// The error of a request, without the API key, which a server could repeat in its text.
    fn failed(&self, path: &str, why: &str) -> String {
        self.key.redacted_from(&format!("jellyfin {path}: {why}"))
    }
}

fn user_data_path(item: &str, user: &str) -> String {
    format!(
        "/UserItems/{}/UserData?userId={}",
        segment(item),
        escaped(user)
    )
}

/// Writes a text as one segment of a path.
fn segment(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for byte in text.bytes() {
        if byte.is_ascii_alphanumeric() || b"-_.~$&+:=@".contains(&byte) {
            out.push(byte.into());
        } else {
            out.push_str(&format!("%{byte:02X}"));
        }
    }
    out
}
