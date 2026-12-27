// The banner reads its titles off the strips and not off the catalog.
// It shows one title from each strip the day drew, the newest release and
// the newest arrival, and then one from each subgenre while it has room,
// so it is a view of the page under it and never a random pick. This
// module holds the titles, the focus, the read, the presses, and the
// backdrop the rest prefetches.

use super::Strip;
use crate::art::Shape;
use crate::catalog::Source;
use crate::focus;
use crate::screens::{Item, Step, movie, series, slots};
use crate::views::ratings;

/// The most titles the banner holds. A season's strip, four drawn strips,
/// and two recency strips fill it, and a longer row of indicators reads as
/// noise. The subgenres' strips take the places that those leave.
pub const MOST: usize = 7;

/// One title of the banner: the item a select opens, and the words and
/// art paths the frame draws.
#[derive(Debug, Clone, PartialEq)]
pub struct Title {
    /// The slot the title came from, which a select opens the page for.
    pub item: Item,
    /// The name a person reads. It is held apart from the item because an
    /// episode slot names its episode, and the banner shows its series.
    pub name: String,
    /// The logo path, empty where the title has none.
    pub logo: String,
    /// The backdrop path, never empty in the banner.
    pub backdrop: String,
    /// The facts line under the head: the date, the runtime, and the
    /// content rating of a movie, or the year, the season count, and the
    /// content rating of a series. The genres take the line under it.
    pub facts: String,
    /// The genres on one line, empty where the .nfo file named none.
    pub genres: String,
    /// The scores the ratings row draws, in the order it draws them.
    pub ratings: Vec<ratings::Score>,
    /// The tagline, empty where the .nfo file named none.
    pub tagline: String,
    /// The plot, which the frame draws where the title has no tagline.
    pub plot: String,
}

impl Title {
    // The title of one item, or nothing where its page draws over no art.
    // The details are read by the slot's kind, because an episode and a
    // folded series both open the series' page and show its backdrop.
    fn of(item: &Item, source: &mut dyn Source) -> Option<Self> {
        let series = match (item.kind.as_str(), &item.episode) {
            ("episodes", Some(place)) => Some(place.series.as_str()),
            ("series", _) => Some(item.id.as_str()),
            _ => None,
        };
        let title = match series {
            Some(id) => {
                let details = source.series(&item.library, id)?;
                let facts = series::facts_without_genres(&details);
                let genres = details.genres.join(", ");
                let ratings = ratings::scores(&details.ratings);
                Self {
                    item: item.clone(),
                    name: details.title,
                    logo: details.logo,
                    backdrop: details.backdrop,
                    facts,
                    genres,
                    ratings,
                    tagline: details.tagline,
                    plot: details.plot,
                }
            }
            None => {
                let details = source.movie(&item.library, &item.id)?;
                let facts = movie::facts_without_genres(&details);
                let genres = details.genres.join(", ");
                let ratings = ratings::scores(&details.ratings);
                Self {
                    item: item.clone(),
                    name: details.title,
                    logo: details.logo,
                    backdrop: details.backdrop,
                    facts,
                    genres,
                    ratings,
                    tagline: details.tagline,
                    plot: details.plot,
                }
            }
        };
        if title.backdrop.is_empty() {
            return None;
        }
        Some(title)
    }

    // The library and the id of the page a select opens. An episode and its
    // series open one page, and the banner shows a page once.
    fn page(&self) -> (&str, &str) {
        let id = match &self.item.episode {
            Some(place) => place.series.as_str(),
            None => self.item.id.as_str(),
        };
        (&self.item.library, id)
    }
}

/// The banner: its titles in the page's order, and the one that holds
/// focus.
#[derive(Debug, Default)]
pub struct Banner {
    pub titles: Vec<Title>,
    pub focus: usize,
}

impl Banner {
    /// The first title of each strip whose page draws over art and is not
    /// in the banner yet, at most `MOST`. Each strip gives one title and a
    /// page appears once, because the banner is a row of the strips under
    /// it, and the newest release is often the newest arrival.
    pub fn read<'a>(
        strips: impl Iterator<Item = &'a Strip>,
        source: &mut dyn Source,
    ) -> Vec<Title> {
        let mut titles: Vec<Title> = Vec::new();
        for strip in strips {
            let found = strip.items.iter().find_map(|item| {
                let title = Title::of(item, source)?;
                match titles.iter().any(|held| held.page() == title.page()) {
                    true => None,
                    false => Some(title),
                }
            });
            if let Some(title) = found {
                titles.push(title);
            }
            if titles.len() >= MOST {
                break;
            }
        }
        titles
    }

    /// Take the titles read again and keep focus on the page it was on, or
    /// in range. Focus follows the page and not the index, because a reread
    /// can move a title along the row.
    pub fn reread(&mut self, titles: Vec<Title>) {
        let held = self.titles.get(self.focus).map(|title| {
            let (library, id) = title.page();
            (library.to_string(), id.to_string())
        });
        self.titles = titles;
        self.focus = held
            .and_then(|(library, id)| {
                self.titles
                    .iter()
                    .position(|title| title.page() == (library.as_str(), id.as_str()))
            })
            .unwrap_or(self.focus.min(self.titles.len().saturating_sub(1)));
    }

    pub fn is_empty(&self) -> bool {
        self.titles.is_empty()
    }

    /// The title the frame shows, or nothing while the banner holds
    /// none.
    pub fn focused(&self) -> Option<&Title> {
        self.titles.get(self.focus)
    }

    /// Fold one press in. Left and right move across the titles and loop past
    /// either end, and select opens the current title's page. The frame shows
    /// one title at a time and changes it in place, so a press past the last
    /// title draws as the same change any other press makes.
    pub fn key(&mut self, key: &str, source: &mut dyn Source) -> Step {
        if key == "enter" {
            return match self.focused() {
                Some(title) => slots::opened(&title.item, source),
                None => Step::Stay,
            };
        }
        self.focus = focus::ring(self.focus, self.titles.len(), key);
        Step::Stay
    }

    /// The library and the backdrop of the current title's page. The
    /// backdrop was read with the title, so the rest costs no read.
    pub fn resting(&self) -> Option<slots::Backdrop> {
        let title = self.focused()?;
        let shape = match (title.item.kind.as_str(), &title.item.episode) {
            ("episodes", Some(_)) | ("series", _) => Shape::Series,
            _ => Shape::Film,
        };
        Some((title.item.library.clone(), title.backdrop.clone(), shape))
    }

    /// The titles one press to either side of the current one, which loop
    /// past the ends as the press does.
    pub fn beside(&self) -> impl Iterator<Item = &Title> {
        ["left", "right"]
            .into_iter()
            .map(|key| focus::ring(self.focus, self.titles.len(), key))
            .filter(|index| *index != self.focus)
            .filter_map(|index| self.titles.get(index))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::sample::Catalog;
    use crate::screens::home::Home;

    #[test]
    fn the_sample_home_page_opens_on_a_banner_of_titles_with_backdrops() {
        let mut catalog = Catalog;
        let home = Home::open(&mut catalog, &[], &[]);
        let banner = home.banner().expect("the home page holds a banner");
        assert!(!banner.is_empty());
        assert!(banner.titles.len() <= MOST);
        assert!(banner.titles.iter().all(|title| !title.backdrop.is_empty()));
        assert!(banner.titles.iter().all(|title| !title.facts.is_empty()));
        assert!(banner.titles.iter().all(|title| !title.name.is_empty()));
        let mut pages: Vec<(&str, &str)> = banner.titles.iter().map(Title::page).collect();
        pages.sort_unstable();
        pages.dedup();
        assert_eq!(pages.len(), banner.titles.len());
        assert_eq!(home.focus, 0);
    }

    #[test]
    fn a_press_past_either_end_of_a_banner_of_one_title_stays_on_it() {
        let mut catalog = Catalog;
        let home = Home::open(&mut catalog, &[], &[]);
        let titles = home.banner().expect("a banner").titles[..1].to_vec();
        let mut banner = Banner { titles, focus: 0 };

        for key in ["right", "left"] {
            banner.key(key, &mut catalog);
            assert_eq!(banner.focus, 0, "{key}");
        }
    }

    #[test]
    fn a_reread_keeps_focus_on_the_page_it_held_or_clamps() {
        let mut catalog = Catalog;
        let home = Home::open(&mut catalog, &[], &[]);
        let titles = home.banner().expect("a banner").titles.clone();
        let mut banner = Banner {
            titles: titles.clone(),
            focus: 1,
        };

        let mut moved = titles.clone();
        moved.rotate_left(1);
        banner.reread(moved);
        assert_eq!(banner.focus, 0);
        assert_eq!(banner.focused(), titles.get(1));

        banner.reread(titles[..1].to_vec());
        assert_eq!(banner.focus, 0);

        banner.reread(Vec::new());
        assert_eq!(banner.focus, 0);
        assert_eq!(banner.resting(), None);
    }
}
