//! The show that one season of a series is on each provider.
//!
//! The providers don't agree on what a series is. TheTVDB and IMDb keep an
//! anthology as one series of several seasons, and TMDb and TVmaze give each
//! of them a show of its own. A person writes a `showid` element into the
//! `season.nfo` of the season's folder to name that show and its season there:
//!
//! ```xml
//! <season>
//!   <showid type="tmdb" season="1">2001</showid>
//! </season>
//! ```
//!
//! Jellyfin reads `season.nfo` too, and passes over an element that it doesn't
//! know.

use std::collections::BTreeMap;

use crate::case;
use crate::fields::{ShowIdFields, Wanted};
use crate::numbers;
use crate::tokens::Tokens;

/// The providers whose id is sent with a season and an episode.
const PROVIDERS: [&str; 4] = ["imdb", "tmdb", "tvdb", "tvmaze"];

/// A show on one provider, and the season of it.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Show {
    pub id: String,
    pub season: i64,
}

/// The show on each provider that a `season.nfo` names, and a line for each
/// element that was passed over, which says why. `folder_season` is the season
/// of an element that names none. The first element for a provider counts. A
/// person writes this file by hand, so one that is not well-formed names
/// nothing, and its line says where it is broken.
pub fn read_season_shows(
    document: &[u8],
    folder_season: i64,
) -> (BTreeMap<String, Show>, Vec<String>) {
    let wanted = Wanted {
        root: None,
        elements: &["showid"],
    };
    let mut shows = BTreeMap::new();
    let mut skipped = Vec::new();
    match wanted.read(&mut Tokens::strict(document)) {
        Err(error) => skipped.push(format!("could not read the showid elements: {error}")),
        Ok(fields) => {
            for element in &fields.show_ids {
                match show(element, folder_season) {
                    Err(reason) => skipped.push(reason),
                    Ok((provider, show)) => {
                        shows.entry(provider).or_insert(show);
                    }
                }
            }
        }
    }
    (shows, skipped)
}

fn show(element: &ShowIdFields, folder_season: i64) -> Result<(String, Show), String> {
    let provider = case::lower(element.provider.trim());
    let season = match element.season.trim() {
        "" => folder_season,
        text => numbers::whole(text)
            .filter(|season| *season >= 0)
            .ok_or(format!(
                "skipped the {provider} showid: season {text:?} is no season number"
            ))?,
    };
    if !PROVIDERS.contains(&provider.as_str()) {
        let named = &element.provider;
        return Err(format!(
            "skipped the showid of type {named:?}: no fact asks {named:?} by season"
        ));
    }
    let id = element.id.trim();
    if id.is_empty() {
        return Err(format!("skipped the {provider} showid: it names no id"));
    }
    let id = id.to_owned();
    Ok((provider, Show { id, season }))
}
