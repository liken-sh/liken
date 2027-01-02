//! Every fact: one gap in the catalog, one name in the facts of a container, and one ledger file
//! in `.liken/`.

/// A fact. [`Fact::name`] is its name everywhere outside this program.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, PartialOrd, Ord)]
pub enum Fact {
    Probe,
    Arrival,
    Trickplay,
    Identity,
    Overview,
    Tagline,
    Certification,
    RatingTmdb,
    RatingImdb,
    RatingRottenTomatoes,
    RatingMetacritic,
    Credits,
    AlternateTitles,
    Keywords,
    Poster,
    Backdrop,
    Logo,
    Clearart,
    Banner,
    Landscape,
    Discart,
    SeasonPoster,
    SeasonBanner,
    EpisodeThumb,
    Trailer,
    /// The trailer as a file beside the title, where [`Fact::Trailer`] is the links.
    TrailerFile,
    Marks,
    Appearances,
    Titles,
    Color,
    Dialogue,
    /// Who of the people of a library died lately.
    ContributorDeaths,
    ContributorIds,
    ContributorBiography,
    ContributorHeadshot,
    /// Two gaps that join the entries of one person. They run with the fact that [`Fact::run_by`]
    /// names, because that one is the only writer of their files.
    ContributorMerge,
    CreditsMove,
}

/// Every fact, with its name.
pub const FACTS: [(Fact, &str); 37] = [
    (Fact::Probe, "probe"),
    (Fact::Arrival, "arrival"),
    (Fact::Trickplay, "trickplay"),
    (Fact::Identity, "identity"),
    (Fact::Overview, "overview"),
    (Fact::Tagline, "tagline"),
    (Fact::Certification, "certification"),
    (Fact::RatingTmdb, "rating.tmdb"),
    (Fact::RatingImdb, "rating.imdb"),
    (Fact::RatingRottenTomatoes, "rating.rottentomatoes"),
    (Fact::RatingMetacritic, "rating.metacritic"),
    (Fact::Credits, "credits"),
    (Fact::AlternateTitles, "alternate-titles"),
    (Fact::Keywords, "keywords"),
    (Fact::Poster, "poster"),
    (Fact::Backdrop, "backdrop"),
    (Fact::Logo, "logo"),
    (Fact::Clearart, "clearart"),
    (Fact::Banner, "banner"),
    (Fact::Landscape, "landscape"),
    (Fact::Discart, "discart"),
    (Fact::SeasonPoster, "season-poster"),
    (Fact::SeasonBanner, "season-banner"),
    (Fact::EpisodeThumb, "episode-thumb"),
    (Fact::Trailer, "trailer"),
    (Fact::TrailerFile, "trailerfile"),
    (Fact::Marks, "marks"),
    (Fact::Appearances, "appearances"),
    (Fact::Titles, "titles"),
    (Fact::Color, "color"),
    (Fact::Dialogue, "dialogue"),
    (Fact::ContributorDeaths, "contributor.deaths"),
    (Fact::ContributorIds, "contributor.ids"),
    (Fact::ContributorBiography, "contributor.biography"),
    (Fact::ContributorHeadshot, "contributor.headshot"),
    (Fact::ContributorMerge, "contributor.merge"),
    (Fact::CreditsMove, "credits.move"),
];

/// The name of a picture beside its title, and the kinds of title that can have one.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Art {
    /// The name of the file. A season's has a prefix before it, and an episode's is that of its
    /// video, so this is empty.
    pub file: &'static str,
    pub movies: bool,
    pub series: bool,
}

impl Fact {
    pub fn name(self) -> &'static str {
        FACTS[self as usize].1
    }

    pub fn named(name: &str) -> Option<Self> {
        FACTS
            .iter()
            .find(|(_, held)| *held == name)
            .map(|(fact, _)| *fact)
    }

    /// The fact in whose container a gap runs.
    pub fn run_by(self) -> Self {
        match self {
            Self::ContributorMerge => Self::ContributorIds,
            Self::CreditsMove => Self::Credits,
            other => other,
        }
    }

    /// Whether it writes elements of the `.nfo` file.
    pub fn is_nfo(self) -> bool {
        nfo::Fact::named(self.name()).is_some()
    }

    /// The picture that the fact finds.
    pub fn art(self) -> Option<Art> {
        let (file, movies, series) = match self {
            Self::Poster => ("poster.jpg", true, true),
            Self::Backdrop => ("fanart.jpg", true, true),
            Self::Logo => ("clearlogo.png", true, true),
            Self::Clearart => ("clearart.png", true, true),
            Self::Banner => ("banner.jpg", true, true),
            Self::Landscape => ("landscape.jpg", true, true),
            Self::Discart => ("disc.png", true, false),
            Self::SeasonPoster => ("poster.jpg", false, true),
            Self::SeasonBanner => ("banner.jpg", false, true),
            Self::EpisodeThumb => ("", false, true),
            _ => return None,
        };
        Some(Art {
            file,
            movies,
            series,
        })
    }
}

/// How an attempt ended.
///
/// The facts that take the union of several providers say `partial` where one of them failed or
/// was over its allowance of the day: what the others answered is written, and the one is asked
/// again the next day. `fight` is an element of the `.nfo` file that another program changed.
/// `held` and `conflict` are of the merge of two people: a person edited one of the entries, or the
/// two have different ids at one provider.
pub mod result {
    pub const FOUND: &str = "found";
    pub const CANDIDATES: &str = "candidates";
    pub const NOTHING: &str = "nothing";
    pub const ERROR: &str = "error";
    pub const FIGHT: &str = "fight";
    pub const PARTIAL: &str = "partial";
    pub const HELD: &str = "held";
    pub const CONFLICT: &str = "conflict";
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_fact_and_its_name_are_one() {
        for (index, (fact, name)) in FACTS.iter().enumerate() {
            assert_eq!(
                (*fact as usize, fact.name(), Fact::named(name)),
                (index, *name, Some(*fact))
            );
        }
        assert_eq!(Fact::named("colour"), None);
    }

    #[test]
    fn two_gaps_run_with_another_fact() {
        let others: Vec<_> = FACTS
            .iter()
            .filter(|(fact, _)| fact.run_by() != *fact)
            .map(|(_, name)| *name)
            .collect();
        assert_eq!(others, ["contributor.merge", "credits.move"]);
    }

    #[test]
    fn eight_facts_write_the_nfo_file() {
        assert_eq!(
            FACTS.iter().filter(|(fact, _)| fact.is_nfo()).count(),
            nfo::Fact::ALL.len()
        );
    }
}
