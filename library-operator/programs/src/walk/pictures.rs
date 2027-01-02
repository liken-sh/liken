//! The pictures beside a title.

use std::collections::BTreeMap;
use std::io;
use std::path::Path;

use nfo::case::lower;

use super::classes::{category_of, picture_of, role, without_extension};
use super::listing::{Listing, is_file};
use crate::catalog::files::IMAGE;

/// The pictures that an item has, in the order of its column `arts`.
const OF_AN_ITEM: [&str; 3] = [role::POSTER, role::BACKDROP, role::LOGO];

/// The poster of a title, and all its pictures with the poster first, each by its name.
///
/// Of two pictures of one role, one that is named for the role alone wins over one that has a title
/// before it. Then the name that says more wins, such as `poster` over `folder`, and then the first
/// in the order of the names.
pub fn beside_a_title(listing: &Listing) -> (Option<&str>, Vec<&str>) {
    let mut chosen = BTreeMap::new();
    for entry in &listing.entries {
        let name = entry.name.as_str();
        if entry.is_folder() || volume::names::skip_name(name) || category_of(name) != IMAGE {
            continue;
        }
        let Some(picture) = picture_of(&lower(without_extension(name))) else {
            continue;
        };
        let rank = (!picture.bare, picture.rank);
        let held = chosen.entry(picture.role).or_insert((rank, name));
        if rank < held.0 {
            *held = (rank, name);
        }
    }
    let of = |role: &&str| chosen.get(role).map(|(_, name)| *name);
    (
        of(&OF_AN_ITEM[0]),
        OF_AN_ITEM.iter().filter_map(of).collect(),
    )
}

/// The picture of an episode, which Jellyfin writes beside its video.
pub fn beside_an_episode(folder: &Path, video: &str) -> io::Result<Option<String>> {
    let base = without_extension(video);
    for ending in ["-thumb.jpg", "-thumb.png", ".jpg", ".png"] {
        let name = format!("{base}{ending}");
        if is_file(&folder.join(&name))? {
            return Ok(Some(name));
        }
    }
    Ok(None)
}
