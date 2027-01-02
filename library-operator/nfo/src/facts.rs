//! The facts that the `.nfo` file holds, and the elements that each one owns.

/// A site that scores titles.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, PartialOrd, Ord)]
pub enum Site {
    Tmdb,
    Imdb,
    RottenTomatoes,
    Metacritic,
}

impl Site {
    /// The name on a `rating` element, as Kodi and Jellyfin write it. Jellyfin
    /// takes a name with `tomato` in it, without `audience` and without `avg`,
    /// as the score of the critics.
    pub fn name(self) -> &'static str {
        match self {
            Site::Tmdb => "themoviedb",
            Site::Imdb => "imdb",
            Site::RottenTomatoes => "tomatometerallcritics",
            Site::Metacritic => "metacritic",
        }
    }

    /// The top of the site's scale.
    pub fn max(self) -> i64 {
        match self {
            Site::Tmdb | Site::Imdb => 10,
            Site::RottenTomatoes | Site::Metacritic => 100,
        }
    }
}

/// One thing that the catalog knows about a title and keeps in the `.nfo` file.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, PartialOrd, Ord)]
pub enum Fact {
    Overview,
    Tagline,
    Certification,
    Rating(Site),
    Credits,
}

impl Fact {
    /// Every fact, in the order in which they are filled. The overview writes
    /// the elements that every other reader looks for, so it is the first.
    pub const ALL: [Fact; 8] = [
        Fact::Overview,
        Fact::Tagline,
        Fact::Certification,
        Fact::Rating(Site::Tmdb),
        Fact::Rating(Site::Imdb),
        Fact::Rating(Site::RottenTomatoes),
        Fact::Rating(Site::Metacritic),
        Fact::Credits,
    ];

    /// The name of the fact in a ledger, in the catalog, and in a `Library`.
    pub fn name(self) -> &'static str {
        match self {
            Fact::Overview => "overview",
            Fact::Tagline => "tagline",
            Fact::Certification => "certification",
            Fact::Rating(Site::Tmdb) => "rating.tmdb",
            Fact::Rating(Site::Imdb) => "rating.imdb",
            Fact::Rating(Site::RottenTomatoes) => "rating.rottentomatoes",
            Fact::Rating(Site::Metacritic) => "rating.metacritic",
            Fact::Credits => "credits",
        }
    }

    pub fn named(name: &str) -> Option<Fact> {
        Fact::ALL.into_iter().find(|fact| fact.name() == name)
    }

    /// The elements that the fact writes. The ratings of the other sites are
    /// not in a rating's group, so they stay. Kodi reads a writer from a
    /// `credits` element too, and another program may have put it there, so the
    /// credits don't own it.
    pub fn group(self) -> Group {
        let owned: &[&'static str] = match self {
            Fact::Overview => &["plot", "genre", "studio", "creator", "premiered", "runtime"],
            Fact::Tagline => &["tagline"],
            Fact::Certification => &["mpaa"],
            Fact::Credits => &["actor", "director", "writer"],
            Fact::Rating(site) => {
                return Group {
                    parent: Some("ratings"),
                    owned: vec![Element::with("rating", "name", site.name())],
                };
            }
        };
        Group {
            parent: None,
            owned: owned.iter().copied().map(Element::named).collect(),
        }
    }
}

/// The group of the overview in a ledger from before the tagline was a fact of
/// its own.
pub fn overview_group_with_tagline() -> Group {
    let mut group = Fact::Overview.group();
    group.owned.extend(Fact::Tagline.group().owned);
    group
}

/// The facts as the catalog's `nfo_facts` column has them: each name has a
/// comma on both sides, so a search for a name never finds a part of another.
pub fn fact_list(facts: &[Fact]) -> String {
    if facts.is_empty() {
        return String::new();
    }
    let names: Vec<_> = facts.iter().map(|fact| fact.name()).collect();
    format!(",{},", names.join(","))
}

/// The elements with this name. With an attribute, only those where it has
/// this value.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Element {
    pub name: &'static str,
    pub attribute: Option<(&'static str, String)>,
}

impl Element {
    pub fn named(name: &'static str) -> Element {
        Element {
            name,
            attribute: None,
        }
    }

    pub fn with(name: &'static str, attribute: &'static str, value: &str) -> Element {
        Element {
            name,
            attribute: Some((attribute, value.to_owned())),
        }
    }
}

/// The elements that one fact owns. They are children of the root element, or
/// of the element `parent` below it.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Group {
    pub parent: Option<&'static str>,
    pub owned: Vec<Element>,
}
