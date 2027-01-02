//! The ids that a document has for its title on other sites.

use std::collections::BTreeMap;

use crate::case;
use crate::fields::{Fields, Wanted};
use crate::tokens::Tokens;

/// The id of a title by the name of its provider, such as `tmdb`, in lower case.
pub type Ids = BTreeMap<String, String>;

/// The ids of any document. One that can't be read has none.
pub fn ids(document: &[u8]) -> Ids {
    let wanted = Wanted {
        root: None,
        elements: &["uniqueid", "imdbid", "tmdbid", "tvdbid", "id"],
    };
    wanted
        .read(&mut Tokens::new(document))
        .map(|fields| collected(&fields))
        .unwrap_or_default()
}

/// Whether one of the ids is marked as the one that a player takes first. A
/// document that is not well-formed has no such mark.
pub fn has_default_id(document: &[u8]) -> bool {
    let wanted = Wanted {
        root: None,
        elements: &["uniqueid"],
    };
    wanted
        .read(&mut Tokens::strict(document))
        .is_ok_and(|fields| fields.unique_ids.iter().any(|id| id.default == "true"))
}

// A `uniqueid` element counts before the older elements of one provider. Of
// two for one provider, the last one counts.
pub(crate) fn collected(fields: &Fields) -> Ids {
    let mut ids = Ids::new();
    for unique in &fields.unique_ids {
        let provider = case::lower(unique.provider.trim());
        let id = unique.id.trim();
        if !provider.is_empty() && !id.is_empty() {
            ids.insert(provider, id.to_owned());
        }
    }
    // A bare `id` that looks like one of IMDb's is one of IMDb's.
    let bare = fields.id.trim();
    let bare = if bare.starts_with("tt") { bare } else { "" };
    for (provider, id) in [
        ("imdb", fields.imdb_id.trim()),
        ("tmdb", fields.tmdb_id.trim()),
        ("tvdb", fields.tvdb_id.trim()),
        ("imdb", bare),
    ] {
        if !id.is_empty() && !ids.contains_key(provider) {
            ids.insert(provider.to_owned(), id.to_owned());
        }
    }
    ids
}
