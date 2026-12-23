// What a title's page says about recommendations: the line that names who
// recommended it to the people at the screen, and the mark that recommends it
// to somebody else. A film's page and a series' page say the same, so both
// hold one of these. The picker the mark raises is a layer of the browser,
// because only the browser holds the bus.

use crate::catalog::recommend::Kind;
use crate::catalog::{Room, Source};
use crate::views::icon::Icon;
use crate::views::watch;

// The picker: who would like this title.
pub mod picker;

/// The mark's words while the room has recommended the title to nobody, and
/// the words before the faces of the people it has.
const RECOMMEND: &str = "Recommend";
const RECOMMENDED_TO: &str = "Recommended to";

/// The title of one page, as the picker and the store name it.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Subject {
    pub library: String,
    pub id: String,
    pub kind: Kind,
    /// The name the picker asks with.
    pub title: String,
}

/// The recommendations of one title, for the people at the screen.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Told {
    /// Who recommended the title to somebody at the screen, the first to
    /// recommend first.
    pub by: Vec<String>,
    /// The people the room recommended it to, whose faces the mark has.
    pub to: Vec<String>,
    /// Whether the page has the mark: somebody is at the screen, and
    /// somebody the browser knows is not.
    pub offered: bool,
}

impl Told {
    /// Read what one title's page says, for this room.
    pub fn read(source: &mut dyn Source, library: &str, id: &str, room: &Room) -> Self {
        if room.here.is_empty() {
            return Self::default();
        }
        let found = source.recommendations(library, id, room);
        Self {
            by: found.by,
            to: found.to.into_iter().map(|given| given.person).collect(),
            offered: !room.absent().is_empty(),
        }
    }

    /// The mark as a page draws it: the words that offer it, or the ones
    /// before the faces of the people the title was recommended to.
    pub fn mark(&self) -> watch::Mark<'_> {
        watch::Mark {
            icon: Icon::Tell,
            words: match self.to.is_empty() {
                true => RECOMMEND,
                false => RECOMMENDED_TO,
            },
            to: &self.to,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::sample::Catalog;

    fn names(people: &[&str]) -> Vec<String> {
        people.iter().map(|name| (*name).to_string()).collect()
    }

    // What the page of this film says to these people, in a household of
    // three.
    fn told(film: &str, here: &[&str]) -> Told {
        let room = Room {
            here: names(here),
            known: names(&["ada", "bo", "cy"]),
        };
        Told::read(&mut Catalog, "screening/features", film, &room)
    }

    // In the sample, the first film went to one person, and two people
    // recommended the ninth to the room.
    #[test]
    fn a_page_says_who_recommended_it_and_whether_the_room_recommended_it() {
        let cases: [(&str, &[&str], &str); 3] = [
            ("movie:sample:0001", &[], RECOMMENDED_TO),
            ("movie:sample:0003", &[], RECOMMEND),
            ("movie:sample:0009", &["cy", "bo"], RECOMMEND),
        ];
        for (film, by, words) in cases {
            let told = told(film, &["ada"]);
            assert_eq!(told.by, names(by), "{film}");
            assert_eq!(told.mark().words, words, "{film}");
        }
    }

    #[test]
    fn the_mark_needs_somebody_at_the_screen_and_somebody_away() {
        let cases: [(&[&str], bool); 3] = [
            (&[], false),
            (&["ada"], true),
            (&["ada", "bo", "cy"], false),
        ];
        for (here, offered) in cases {
            assert_eq!(told("movie:sample:0003", here).offered, offered, "{here:?}");
        }
    }
}
