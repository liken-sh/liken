//! Which folders of a volume are titles.

use std::io::ErrorKind;
use std::path::Path;

use volume::names::{extras_folder_name, is_video, skip_name};
use volume::{Kind, MOVIE_GROUPING_DEPTH};

use super::listing::{self, Entry, Listing};
use super::pool::{Folder, Found};
use super::reading::Reading;
use super::{Folders, Rows};

impl Folders {
    /// Reads one folder of the walk: the rows of a title, or the folders in one that groups others.
    ///
    /// A folder that can't be read is in the rows, because the titles below it are missing then, and
    /// their rows have to stay in the catalog. A folder of films that is no longer there is a title
    /// that somebody deleted during the walk. One of series can as well have another name now, and
    /// the next walk finds out.
    pub(super) fn read_tree(&self, folder: &Folder) -> Found {
        let Folder { path, depth } = folder;
        let listing = match listing::list(path) {
            Ok(listing) => listing,
            Err(error)
                if *depth > 0
                    && self.kind == Kind::Movies
                    && error.kind() == ErrorKind::NotFound =>
            {
                return (None, Vec::new());
            }
            Err(error) => return (Some(Rows::unread(path, error.to_string())), Vec::new()),
        };
        if *depth > 0 && self.is_title(path, &listing) {
            return (Some(self.title(path, Some(listing))), Vec::new());
        }
        if *depth > MOVIE_GROUPING_DEPTH {
            let why = format!("deeper than the cap of {MOVIE_GROUPING_DEPTH} grouping folders");
            return (Some(Rows::unread(path, why)), Vec::new());
        }
        let below = listing
            .entries
            .iter()
            .filter(|entry| {
                entry.is_folder() && !self.skips(&entry.name) && !is_of_extras(path, entry)
            })
            .map(|entry| folder.below(&entry.name))
            .collect();
        (
            Some(Rows {
                not_text: listing.not_text,
                ..Rows::default()
            }),
            below,
        )
    }

    // Every folder at the root of a library of series is one.
    fn is_title(&self, folder: &Path, listing: &Listing) -> bool {
        self.kind != Kind::Movies
            || has_a_video(listing)
            || listing::is_file(&folder.join("movie.nfo")).unwrap_or(false)
    }

    /// Reads the folder of one title. The root is none, and neither is anything in a library of
    /// franchises. A folder that is not there has no rows, so its old rows leave the catalog.
    pub fn read(&self, folder: &Path) -> Option<Rows> {
        if self.kind == Kind::Franchises || self.relative(folder) == "." {
            return None;
        }
        Some(match listing::stat(folder) {
            Ok(Some(held)) if held.is_dir() => self.title(folder, None),
            Ok(_) => Rows::default(),
            Err(error) => Rows::unread(folder, error.to_string()),
        })
    }

    fn title(&self, folder: &Path, listing: Option<Listing>) -> Rows {
        let mut reading = Reading::of(self);
        if let Some(listing) = listing {
            reading = reading.with_listing(folder, listing);
        }
        match self.kind {
            Kind::Movies => reading.movie(folder),
            Kind::Series => reading.series(folder),
            Kind::Franchises => {}
        }
        reading.done()
    }
}

fn has_a_video(listing: &Listing) -> bool {
    listing
        .entries
        .iter()
        .any(|entry| !entry.is_folder() && !skip_name(&entry.name) && is_video(&entry.name))
}

// A folder named `Trailers` with videos belongs to the title beside it. Without one it can group
// titles, as a folder named `Shorts` does.
fn is_of_extras(parent: &Path, entry: &Entry) -> bool {
    extras_folder_name(&entry.name).is_some()
        && listing::list(&parent.join(&entry.name)).is_ok_and(|listing| has_a_video(&listing))
}
