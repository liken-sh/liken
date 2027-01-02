//! What a log line says in place of a title. People copy log lines into the issues of a public
//! repository, and the titles of a library are private.

use std::borrow::Cow;

use sha2::{Digest, Sha256};

/// Where the containers mount a library and its art.
pub const LIBRARY_MOUNT: &str = "/library";
pub const ART_MOUNT: &str = "/art";

/// The schemes of an id that ends with the key of a folder or a name, which has the title. Those
/// of a provider end with a number.
const TITLED_SCHEMES: [&str; 2] = ["path", "name"];

/// Returns the first 12 hexadecimal digits of the SHA-256 of a value. They tell two titles of one
/// log apart, and nobody can read a title from them.
pub fn hashed(value: &str) -> String {
    hexadecimal(&Sha256::digest(value.as_bytes())[..6])
}

/// Writes bytes as hexadecimal digits.
pub fn hexadecimal(bytes: &[u8]) -> String {
    bytes.iter().map(|byte| format!("{byte:02x}")).collect()
}

/// Returns an id of the catalog as a log line may have it. The media browser hashes the same way.
pub fn opaque_id(id: &str) -> Cow<'_, str> {
    let mut parts = id.splitn(3, ':');
    match (parts.next(), parts.next(), parts.next()) {
        (Some(kind), Some(scheme), Some(tail)) if TITLED_SCHEMES.contains(&scheme) => {
            format!("{kind}:{scheme}:{}", hashed(tail)).into()
        }
        _ => id.into(),
    }
}

/// Returns the hash of a path by its place under the root. A path that is relative to the root
/// already has the same hash.
pub fn opaque_path(root: &str, path: &str) -> String {
    let under = path
        .strip_prefix(root)
        .and_then(|rest| rest.strip_prefix('/'));
    format!("path:{}", hashed(under.unwrap_or(path)))
}

/// Replaces each path under one of the roots, or under the mounts of a library and its art, with
/// its `opaque_path`, and each web address with its host and the hash of the rest. A path ends
/// at the quote that it opened with, or else at `: `, `; `, or the end of the line, which are the
/// marks that an error puts after one.
pub fn opaque_text(text: &str, roots: &[&str]) -> String {
    let mut roots: Vec<&str> = roots
        .iter()
        .chain(&[LIBRARY_MOUNT, ART_MOUNT])
        .map(|root| root.trim_end_matches('/'))
        .filter(|root| !root.is_empty())
        .collect();
    // The longest root comes first, so a path is relative to the library and not to its mount.
    roots.sort_by_key(|root| std::cmp::Reverse(root.len()));
    let mut out = String::with_capacity(text.len());
    let (mut rest, mut before) = (text, None);
    while let Some(next) = rest.chars().next() {
        let quote = before.filter(|before| matches!(before, '"' | '\''));
        let found = opaque_address_at(rest).or_else(|| opaque_path_at(rest, quote, &roots));
        let length = match found {
            Some((length, opaque)) => {
                out.push_str(&opaque);
                length
            }
            None => {
                out.push(next);
                next.len_utf8()
            }
        };
        before = rest[..length].chars().next_back();
        rest = &rest[length..];
    }
    out
}

/// The path at the start of the text, as its length and its opaque form. A root alone names no
/// title, so it stays as it is.
fn opaque_path_at(text: &str, quote: Option<char>, roots: &[&str]) -> Option<(usize, String)> {
    if !text.starts_with('/') {
        return None;
    }
    let end = match quote.and_then(|quote| text.find(quote)) {
        Some(end) => end,
        None => [": ", "; ", "\n"]
            .iter()
            .filter_map(|mark| text.find(mark))
            .min()
            .unwrap_or(text.len()),
    };
    let path = &text[..end];
    if roots.contains(&path) {
        return Some((end, path.to_string()));
    }
    let root = roots.iter().find(|root| {
        path.strip_prefix(**root)
            .is_some_and(|rest| rest.starts_with('/'))
    })?;
    Some((end, opaque_path(root, path)))
}

/// The web address at the start of the text, as its length and its opaque form. The host names a
/// provider and stays. The path and the query can name a title, and a query can have a key.
fn opaque_address_at(text: &str) -> Option<(usize, String)> {
    let scheme = ["https://", "http://"]
        .into_iter()
        .find(|scheme| text.starts_with(scheme))?;
    let end = text
        .find([' ', '\t', '\n', '"', '\'', '<', '>'])
        .unwrap_or(text.len());
    let address = text[..end].trim_end_matches([':', ';', ',', '.', ')']);
    let rest = &address[scheme.len()..];
    let (host, tail) = match rest.find(['/', '?']) {
        Some(at) => (&rest[..at], rest[at..].trim_start_matches('/')),
        None => (rest, ""),
    };
    // A name and a password can stand before the host.
    let host = host.rsplit('@').next().unwrap_or(host);
    let opaque = match tail {
        "" => format!("{scheme}{host}"),
        _ => format!("{scheme}{host}/{}", hashed(tail)),
    };
    Some((address.len(), opaque))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_id_with_a_title_is_hashed() {
        assert_eq!(opaque_id("movie:tmdb:1001"), "movie:tmdb:1001");
        assert_eq!(
            opaque_id("movie:path:the-long-survey"),
            format!("movie:path:{}", hashed("the-long-survey"))
        );
        assert_eq!(
            opaque_id("episode:path:the-long-survey:s01e02"),
            format!("episode:path:{}", hashed("the-long-survey:s01e02"))
        );
        assert_eq!(opaque_id("set:name"), "set:name");
        assert_eq!(opaque_id("plain"), "plain");
    }

    #[test]
    fn a_hash_has_twelve_digits() {
        assert_eq!(hashed("abc"), "ba7816bf8f01");
    }

    #[test]
    fn a_path_has_one_hash_in_both_forms() {
        let relative = opaque_path("/library/films", "A (1999)/A.mkv");
        assert_eq!(
            opaque_path("/library/films", "/library/films/A (1999)/A.mkv"),
            relative
        );
    }

    #[test]
    fn a_text_loses_its_paths_and_addresses() {
        let root = "/library/films";
        let film = opaque_path(root, "It's: 1999/a.mkv");
        for (text, want) in [
            (
                "open /library/films/A/b.nfo: denied".to_string(),
                format!("open {}: denied", opaque_path(root, "A/b.nfo")),
            ),
            (
                "read \"/library/films/It's: 1999/a.mkv\" again".to_string(),
                format!("read \"{film}\" again"),
            ),
            (
                "/art/A; /library/B\nend".to_string(),
                format!(
                    "{}; {}\nend",
                    opaque_path("/art", "A"),
                    opaque_path("/library", "B")
                ),
            ),
            (
                "walking /library/films".to_string(),
                "walking /library/films".to_string(),
            ),
            ("/libraryfilms/A".to_string(), "/libraryfilms/A".to_string()),
            (
                "Get https://api.example.org/3/find?q=a: EOF".to_string(),
                format!("Get https://api.example.org/{}: EOF", hashed("3/find?q=a")),
            ),
            (
                "https://u:p@api.example.org?key=1".to_string(),
                format!("https://api.example.org/{}", hashed("?key=1")),
            ),
            (
                "see http://example.org/.".to_string(),
                "see http://example.org.".to_string(),
            ),
        ] {
            assert_eq!(opaque_text(&text, &[root]), want);
        }
    }
}
