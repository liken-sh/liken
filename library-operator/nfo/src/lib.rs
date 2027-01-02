//! The `.nfo` files of a media library: what they say about a title, and the
//! edit of the elements that one fact owns.
//!
//! Every function takes the bytes of a file as they are on the disk. The files
//! belong to people and to other programs. An edit keeps every byte outside of
//! its elements, and an error means that the file has to stay as it is.

pub mod case;
mod edit;
mod elements;
mod error;
mod facts;
mod fields;
mod genres;
mod ids;
mod names;
mod numbers;
mod people;
mod places;
mod ratings;
mod seasonshows;
mod streams;
mod tags;
mod title;
mod tokens;

pub use edit::{edit_element, edit_group, group_hash, has_root_element};
pub use elements::{
    Overview, ROOT_EPISODE, ROOT_MOVIE, ROOT_SERIES, credits_elements, minimal, overview_elements,
    rating_element, text_element, unique_id_element,
};
pub use error::Error;
pub use facts::{Element, Fact, Group, Site, fact_list, overview_group_with_tagline};
pub use genres::canonical_genres;
pub use ids::{Ids, has_default_id, ids};
pub use people::{Actor, CastMember, Crew, cast, crew};
pub use ratings::{Ratings, rating_changed, wall_rating};
pub use seasonshows::{Show, read_season_shows};
pub use streams::{
    AudioStream, FileInfo, Stream, SubtitleStream, VideoStream, file_info_element, read_stream,
};
pub use tags::{edit_tags, tags};
pub use title::{Episode, Movie, Series, leading_year, read_episodes, read_movie, read_series};

/// The first tagline with text in it, or an empty text where the document has
/// none or can't be read. Radarr writes an empty element beside a full one.
pub fn tagline(document: &[u8]) -> String {
    let wanted = fields::Wanted {
        root: None,
        elements: &["tagline"],
    };
    wanted
        .read(&mut tokens::Tokens::new(document))
        .ok()
        .and_then(|fields| fields::trimmed(&fields.taglines).into_iter().next())
        .unwrap_or_default()
}

/// Whether the document holds no element of any fact. Another program wrote
/// the file again then, and every answer in it is lost. A document that can't
/// be read might hold some, so it doesn't count.
pub fn holds_no_fact(document: &[u8]) -> bool {
    Fact::ALL
        .iter()
        .all(|fact| group_hash(document, &fact.group()) == Ok(None))
}
