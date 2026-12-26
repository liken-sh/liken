// The seam between the catalog and the views. The views draw rows, and a
// `Source` yields them, so one set of views draws the catalog's file, a
// test fixture, and the sample data the same way.

use std::collections::HashMap;

use crate::harness::Waker;
use crate::log::opaque;

// The copy module: how much of a store this screen's copy has beside the
// main copy.
pub mod copy;

// The local module implements this seam over this machine's copy of the
// catalog: a read-only open of its file, and a follower of its changes.
pub mod local;

// The query module: the closed set of queries a wall is fed by, and the
// slots a source answers one with.
pub mod query;

// The franchise module: what the two franchise reads answer with.
pub mod franchise;

// The recency module: the fold the Released and Added queries share,
// and the constants that bound them.
pub mod recency;

// The pool module: the candidate strips the home page draws from, each
// with its weight.
pub mod pool;

// The anniversary module: the anniversaries of a release near a day.
pub mod anniversary;

// The birthday module: the birthday of a person, and the words for it.
pub mod birthday;

// The memoriam module: the people who died lately, and the strips that show
// their work.
pub mod memoriam;

// The reception module: what viewers and critics each made of a film, and
// where they disagreed.
pub mod reception;

/// The seasons of the year a home page has a strip for, and the one a day
/// falls in.
pub mod season;

/// The themes a title carries, such as a season or a subgenre, and the orders
/// their titles are read in.
pub mod theme;

/// The strips of the subgenres on a day, and the rotation they take turns in.
pub mod rotation;

// The draw module: the date seed and the weighted draw of the day's
// strips from the pool.
pub mod draw;

// The art module: which file an item's art is, out of the list of every
// art file beside it.
pub mod art;

// The search module: the in-memory index the `Search` query is answered
// from, with its fold and its ranking.
pub mod search;

// The dialogue module: finding a title by a line that is said in it.
pub mod dialogue;

// The progress module: where a play reached, and what a screen draws for
// it.
pub mod progress;

// The identity module: the ids the providers know a work by, which a play
// request carries so the progress store keys on the work.
pub mod identity;

// The mark module: one span of a file, such as its intro or its credits,
// which a play request carries to the display.
pub mod mark;

// The subtitle module: one subtitle track of a file and its event count,
// which a play request carries to the display.
pub mod subtitle;

// The audio module: one audio stream of a file and its format, which a play
// request carries to the display.
pub mod audio;

// The video module: one video stream of a file and its active area, which a
// play request carries to the display.
pub mod video;

// The streams of one video file and the subtitle files beside it, which
// a movie's page shows and chooses a play's tracks from.
pub mod stream;

// The films that share people with another, for a movie page's More like
// this strip.
pub mod alike;

// The titles of each studio a title names, for the More from strip of a
// title's page.
pub mod studio;

// The rating a wall in a rating order sorts by and shows.
pub mod score;

// The recommend module: what people recommended to each other, and the
// presses that the store does not have yet.
pub mod recommend;

pub use alike::Alike;
pub use audio::Audio;
pub use franchise::{Calendar, Entry, Era, Franchise, Held, Membership};
pub use identity::Identity;
pub use mark::Mark;
pub use progress::{
    Place, Played, Progress, Reach, Resume, Seen, SeriesReach, SeriesReaches, Touched, Work,
};
pub use query::{Answer, Counts, Fold, GenreSort, InSeries, Order, Query, SeasonSort, Slot, Sort};
pub use recommend::{Given, Got, Pair, Recommendations, Room};
pub use score::Score;
pub use studio::Studio;
pub use subtitle::{Subtitle, SubtitleImage, Track};
pub use video::{ActiveArea, Video};

/// How many posters the tile of a library or a genre draws, as a 2x2.
pub const TILES: usize = 4;

/// How many posters a genre or a subgenre offers [`unrepeated`], so one whose
/// newest posters an earlier tile took has more to fall back on.
pub const TILE_CANDIDATES: usize = 3 * TILES;

/// One library as the home page's libraries strip draws it: the name,
/// the kind, the count of items it holds, and the art of its newest-added
/// titles.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct LibraryEntry {
    /// The catalog's `library` column: the `Library`'s namespace and name,
    /// joined as `namespace/name`.
    pub library: String,
    /// The library's kind, `movies` or `series`. The libraries strip draws
    /// it under the name. The wall it opens reads by the library alone, and
    /// every slot names its own kind.
    pub kind: String,
    /// How many items the library holds.
    pub items: u64,
    /// The posters of the library's newest-added titles that have one, up
    /// to [`TILES`] of them, which the libraries strip draws as a mosaic.
    /// Every path resolves against the library itself.
    pub art: Vec<String>,
}

/// One genre as the home page's genres strip draws it: the name, how
/// many titles carry it, and the art it draws as, with the library that
/// art resolves against.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct GenreEntry {
    /// The genre, as the catalog's genres table spells it.
    pub name: String,
    /// How many movies and series carry the genre at any rank, across
    /// every library.
    pub titles: u64,
    /// The posters the genre's tile draws, each with the library it
    /// resolves against, because a genre spans libraries. A read answers up
    /// to [`TILE_CANDIDATES`] of them, the titles that lead with the genre
    /// first and the newest release next, and [`unrepeated`] cuts each
    /// entry to the [`TILES`] no earlier genre took.
    pub art: Vec<(String, String)>,
}

/// The posters each tile of the genres strip or of the subgenres strip draws,
/// in the strip's order: the first [`TILES`] candidates of the tile that no
/// earlier tile took, so one poster does not stand on two tiles of the row. A
/// tile whose candidates run out draws fewer. Where earlier tiles took all of
/// them, the tile draws its first one again, because a tile with no poster
/// looks as if its titles have none.
pub fn unrepeated<'a>(tiles: impl Iterator<Item = &'a mut Vec<(String, String)>>) {
    let mut taken: Vec<(String, String)> = Vec::new();
    for tile in tiles {
        let mut drawn: Vec<(String, String)> = Vec::with_capacity(TILES);
        let first = tile.first().cloned();
        for poster in std::mem::take(tile) {
            if drawn.len() == TILES {
                break;
            }
            if taken.contains(&poster) {
                continue;
            }
            taken.push(poster.clone());
            drawn.push(poster);
        }
        if drawn.is_empty() {
            drawn.extend(first);
        }
        *tile = drawn;
    }
}

/// One subgenre as the home page's subgenres strip draws it, the way
/// [`GenreEntry`] is a genre. The wall behind it opens newest first, so its
/// posters are those of its newest titles.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct SubgenreEntry {
    pub theme: theme::Theme,
    /// How many movies and series the subgenre has, across every library.
    pub titles: u64,
    /// The posters its tile draws, each with the library it resolves
    /// against.
    pub art: Vec<(String, String)>,
}

/// One franchise as the home page's franchises strip draws it. `library` and
/// `id` name the `Library` of kind franchises and the row in it, which is what
/// a press opens. `title` is the name a person reads, and the strip draws it
/// on the slot where the row carries no art. `art` is the file beside the
/// franchise.yaml, or where the directory holds none, the poster of the first
/// held member in story order. `art_library` is the library that art
/// resolves against, which is the member's own library in the second case.
/// `slug` is the catalog's own name for the row.
/// `movies` and `series` count every entry of the order by kind, held or
/// not: the scope the tile draws under the title, and the count a strip
/// heading carries.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct FranchiseEntry {
    pub library: String,
    pub id: String,
    pub title: String,
    pub art: String,
    pub art_library: String,
    pub slug: String,
    pub movies: i64,
    pub series: i64,
}

/// One title in a kind's top list: a movie, or a series.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Title {
    /// The item's provider-scoped id, unique inside its library.
    pub id: String,
    /// The name a person reads.
    pub title: String,
    /// The year or the date of release, as the catalog stores it.
    pub released: String,
    /// The path of the primary art, relative to the library root, or empty
    /// where the item has none.
    pub art: String,
    /// The item's running time in seconds, zero where the catalog holds
    /// none.
    pub duration: i64,
    /// The content rating from the body, empty where the .nfo file named
    /// none.
    pub rating: String,
    /// The tagline from the body, empty where the .nfo file held none. A
    /// film's card leads with it.
    pub tagline: String,
}

/// One credited person and the part they played, from the body's cast.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Credit {
    /// The person's name.
    pub name: String,
    /// The part they played, empty where the .nfo file named none.
    pub role: String,
}

/// What a movie's page draws: the item's own columns, the fields of its
/// body, and the three files the page reads by role.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct MovieDetails {
    /// The name a person reads.
    pub title: String,
    /// The year or the date of release, as the catalog stores it.
    pub released: String,
    /// The running time in seconds, zero where the catalog holds none.
    pub duration: i64,
    /// The content rating, empty where the .nfo file named none.
    pub rating: String,
    /// The genres, in the order the .nfo file named them.
    pub genres: Vec<String>,
    /// The one-line tagline, empty where the .nfo file named none.
    pub tagline: String,
    /// The plot. The page cuts it to four lines.
    pub plot: String,
    /// The directors, in the order the .nfo file named them.
    pub directors: Vec<String>,
    /// The writers, in the order the .nfo file named them.
    pub writers: Vec<String>,
    /// The cast, in the order the .nfo file named them.
    pub cast: Vec<Credit>,
    /// The studios, in the order the .nfo file names them.
    pub studios: Vec<String>,
    /// Each site's score of the movie, keyed by the .nfo file's own name for
    /// the site, on that site's own scale.
    pub ratings: Vec<(String, f64)>,
    /// The id of the set the movie belongs to, empty where it belongs to
    /// none.
    pub set_id: String,
    /// The path of the backdrop file, relative to the library root, or
    /// empty where the item has none.
    pub backdrop: String,
    /// The path of the logo file, relative to the library root, or empty
    /// where the item has none.
    pub logo: String,
    /// The path of the trailer file, relative to the library root, or
    /// empty where the item has none.
    pub trailer: String,
}

/// One set and every movie in it, in release order, as the strip on a
/// movie's page draws them.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct MovieSet {
    /// The set's own title. The strip draws it as its heading.
    pub title: String,
    /// The movies in the set, in release order.
    pub members: Vec<Title>,
}

/// The name half of a `library` column, `namespace/name`, which is the
/// half a screen draws.
pub fn library_name(library: &str) -> &str {
    library.split_once('/').map_or(library, |(_, name)| name)
}

/// What a series' page draws: the item's own columns, the fields of its
/// body, the files it reads by role, and how many seasons its episodes
/// fall into.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct SeriesDetails {
    /// The name a person reads.
    pub title: String,
    /// The year or the date of release, as the catalog stores it.
    pub released: String,
    /// The running time in seconds, zero where the catalog holds none.
    pub duration: i64,
    /// The content rating, empty where the .nfo file named none.
    pub rating: String,
    /// The genres, in the order the .nfo file named them.
    pub genres: Vec<String>,
    /// The one-line tagline, empty where the .nfo file named none.
    pub tagline: String,
    /// The plot. The page cuts it to two lines.
    pub plot: String,
    /// The creators, in the order the .nfo file named them.
    pub creators: Vec<String>,
    /// The cast, in the order the .nfo file named them.
    pub cast: Vec<Credit>,
    /// The studios, in the order the .nfo file names them.
    pub studios: Vec<String>,
    /// Each site's score of the series, keyed by the .nfo file's own name for
    /// the site, on that site's own scale.
    pub ratings: Vec<(String, f64)>,
    /// The path of the backdrop file, relative to the library root, or
    /// empty where the item has none.
    pub backdrop: String,
    /// The path of the logo file, relative to the library root, or empty
    /// where the item has none.
    pub logo: String,
    /// The path of the trailer file, relative to the library root, or
    /// empty where the item has none.
    pub trailer: String,
    /// How many seasons the series' episodes fall into.
    pub seasons: i64,
}

/// One episode of a series, as one still of the series page's wall.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Episode {
    /// The episode's id inside its library, which its files are read by.
    pub id: String,
    /// The aired season number that places the episode.
    pub season: i64,
    /// The aired episode number inside the season.
    pub episode: i64,
    /// The name a person reads.
    pub title: String,
    /// The year or the date the episode aired, as the catalog stores it.
    pub released: String,
    /// The running time in seconds, zero where the catalog holds none.
    pub duration: i64,
    /// The plot, empty where the .nfo file named none.
    pub plot: String,
    /// The path the still draws, relative to the library root: the
    /// episode's own still, and the art of its series where the catalog
    /// holds no still for the episode. Empty where the series holds no
    /// art either. See [`art::still`].
    pub art: String,
    /// The second the episode's file arrived, in seconds since the Unix
    /// epoch, from the arrival ledger. The continue-watching row compares
    /// it with the audience's last play of the series.
    pub added: i64,
}

/// One slot of a title's stripe: the person, what they did on this
/// title, and where their entry lives.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct CreditSlot {
    /// The name a person reads, as the title's own credits name it.
    pub name: String,
    /// The character an actor played, empty for the crew and for an
    /// actor the credits gave no role.
    pub role: String,
    /// The person's directory relative to the library volume, empty
    /// where the library's store holds no entry for them.
    pub contributor: String,
    /// Whether `headshot.jpg` is beside that entry.
    pub headshot: bool,
}

/// One file of a title, as the foot of a page reads it: what the file is,
/// how it is encoded, and how large it is.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct FileFacts {
    /// The file's path relative to the library root.
    pub path: String,
    /// Which one of its kind the file is, such as `primary`.
    pub role: String,
    /// The file's category, such as `video` or `subtitle`.
    pub kind: String,
    /// The container the file is written in.
    pub container: String,
    /// The video codec, empty where the scanner read none.
    pub video_codec: String,
    /// The audio codec, empty where the scanner read none.
    pub audio_codec: String,
    /// The width in pixels, zero where the scanner read none.
    pub width: i64,
    /// The height in pixels, zero where the scanner read none.
    pub height: i64,
    /// The size in bytes, zero where the scanner read none.
    pub size_bytes: i64,
    /// The language tag the file name carries, empty where it carries none.
    pub language: String,
}

/// One title's credited people, split into the three stripes a page
/// draws, each in billing order.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Credits {
    /// The directors, in billing order.
    pub directors: Vec<CreditSlot>,
    /// The writers, in billing order.
    pub writers: Vec<CreditSlot>,
    /// The cast, in billing order.
    pub cast: Vec<CreditSlot>,
}

/// One person, as their own page draws them. `library` and `path` name
/// the entry the page opened from. The headshot and the biography can
/// each come from another library's entry for the same person, so the
/// four fields after the flags say which library and which directory
/// hold each file.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Person {
    /// The library the page opened from, as `namespace/name`.
    pub library: String,
    /// The person's directory in that library, relative to its
    /// volume.
    pub path: String,
    /// The name a person reads.
    pub name: String,
    /// The date of birth the entry holds, empty where it holds
    /// none.
    pub born: String,
    /// The date of death the entry holds, empty where it holds
    /// none.
    pub died: String,
    /// Whether any library holding this person has `biography.txt`
    /// beside the entry.
    pub biography: bool,
    /// Whether any library holding this person has `headshot.jpg`
    /// beside the entry.
    pub headshot: bool,
    /// The library whose entry holds the biography, empty where no
    /// library holds one.
    pub biography_library: String,
    /// The person's directory in that library.
    pub biography_path: String,
    /// The library whose entry holds the headshot, empty where no
    /// library holds one.
    pub headshot_library: String,
    /// The person's directory in that library.
    pub headshot_path: String,
}

/// What a source found changed since the browser last asked. The browser
/// keeps the two stores apart because they change on different terms:
/// the catalog changes when a scan lands, and the progress store changes
/// every second a film plays somewhere in the house. A progress change
/// arrives play by play through [`Source::touched`], so a progress change
/// here is only one the source cannot name, and it reads everything again.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum Change {
    #[default]
    None,
    Catalog,
    Progress,
    Both,
}

impl Change {
    /// The two flags a source holds, as one value.
    pub fn of(catalog: bool, progress: bool) -> Self {
        match (catalog, progress) {
            (false, false) => Self::None,
            (true, false) => Self::Catalog,
            (false, true) => Self::Progress,
            (true, true) => Self::Both,
        }
    }

    /// Whether the catalog itself changed. A person sees that change at
    /// once, so the browser reads it at once.
    pub fn catalog(self) -> bool {
        matches!(self, Self::Catalog | Self::Both)
    }

    /// Whether the progress store changed in a way no play names.
    pub fn progress(self) -> bool {
        matches!(self, Self::Progress | Self::Both)
    }

    /// Both changes: what either one holds.
    pub fn and(self, other: Self) -> Self {
        Self::of(
            self.catalog() || other.catalog(),
            self.progress() || other.progress(),
        )
    }
}

/// What the views read. Every list comes back in the order the views draw
/// it, so the views sort nothing: titles by the scanner's sort key, and
/// episodes by their aired numbers.
///
/// Every method reads local state and returns at once; no call waits on a
/// network. [`Source::changed`] carries the freshness contract: a
/// source that follows its files takes the changes in behind these calls,
/// wakes the loop through the handle from [`Source::wake_by`], and names
/// what changed once, and the views then re-read what they show.
pub trait Source {
    /// The newest position this source has read, including reads on the page thread.
    fn observed_position(&self) -> progress::Version {
        progress::Version::default()
    }

    /// Start one home page read. A source can retain repeated answers until
    /// [`Source::end_page_read`].
    fn begin_page_read(&mut self) {}

    /// End one home page read and release any answers retained for it.
    fn end_page_read(&mut self) {}

    /// Every library in the catalog, ordered by name. Which libraries a
    /// screen shows is an open problem, so until that resource exists the
    /// home page's libraries strip shows them all.
    fn libraries(&mut self) -> Vec<LibraryEntry>;

    /// Every genre the catalog holds, in name order, each with its count
    /// of titles and the art the strip draws it as. One read, because the
    /// genres strip is a row of every home page.
    fn genres(&mut self) -> Vec<GenreEntry>;

    /// Every subgenre that has a title, in name order, the way [`genres`]
    /// answers the genres. A source that knows no themes has none.
    ///
    /// [`genres`]: Source::genres
    fn subgenres(&mut self) -> Vec<SubgenreEntry> {
        Vec::new()
    }

    /// Every franchise the catalog holds, across every library of the
    /// namespace, in the sort order a wall of them draws. The franchises strip
    /// of the home page reads it, and draws every row and not a sample of
    /// them, the way the genres strip does.
    fn franchises(&mut self) -> Vec<FranchiseEntry>;

    /// The one read behind every wall. Every slot carries its library and
    /// its kind, so one wall draws a library, a person's works, a set, and
    /// a franchise's held members from the same answer. The answer names
    /// what the query is about and holds its slots in the query's order.
    /// It is empty where the query names nothing the catalog holds.
    fn wall(&mut self, query: &Query) -> Answer;

    /// Every candidate strip this day may draw, with its weight: every
    /// person with more than `WORKS_FLOOR` works or the ones
    /// whose birthday it is, and every genre, set, and list with
    /// enough titles for a strip. The pool is one read because the
    /// draw is a pure function of the date and the pool, so the draw needs
    /// nothing else.
    fn pool(&mut self, today: draw::Date) -> Vec<pool::Candidate>;

    /// The seasons the home page has a strip for. A source that was told of
    /// none has none.
    fn seasons(&self) -> Vec<season::Season> {
        Vec::new()
    }

    /// How much of each theme the catalog holds, as one count. A source
    /// that knows no themes holds none.
    fn themes(&mut self) -> std::sync::Arc<Vec<theme::Held>> {
        Default::default()
    }

    /// The people who died lately, as the strips that show their work on
    /// this day. A source that knows of no death has none.
    fn remembered(&mut self, _today: draw::Date) -> std::sync::Arc<memoriam::Memorial> {
        Default::default()
    }

    /// One movie's details, or nothing where the library holds no movie
    /// under that id.
    fn movie(&mut self, library: &str, id: &str) -> Option<MovieDetails>;

    /// One series' details, or nothing where the library holds no series
    /// under that id.
    fn series(&mut self, library: &str, id: &str) -> Option<SeriesDetails>;

    /// Every episode of one series, in aired order: by season, and by
    /// episode inside a season.
    fn episodes(&mut self, library: &str, series: &str) -> Vec<Episode>;

    /// One set and its members in release order, or nothing where the
    /// library holds no set under that id.
    fn set(&mut self, library: &str, id: &str) -> Option<MovieSet>;

    /// Every franchise one title belongs to, with the members some library
    /// of the namespace holds, in story order. The strip on the title's
    /// page draws them, so it draws what a person can play. The title's
    /// own aliases find the franchises, so a member resolves by string
    /// match and no library reads another's volume.
    fn franchises_of(&mut self, library: &str, id: &str) -> Vec<Membership>;

    /// Every other film of the library that shares a director or a lead
    /// actor with this one, with its score, in no order. A source that
    /// keeps no credits answers none.
    fn alike(&mut self, _library: &str, _id: &str) -> Vec<Alike> {
        Vec::new()
    }

    /// Every title of the catalog whose body names each of these
    /// studios, one answer for each name in the order given, each newest
    /// release first. The default reads each studio's wall, which a
    /// source with few titles may keep. The local catalog answers all of
    /// them in one statement, because a title's page reads it when it
    /// opens.
    fn studios(&mut self, names: &[String]) -> Vec<Studio> {
        names
            .iter()
            .map(|name| Studio {
                name: name.clone(),
                titles: self.wall(&Query::studio(name)).slots,
            })
            .collect()
    }

    // Every franchise any of these works belongs to, each once, in the
    // order of the franchise's library and id, with the members some
    // library holds in story order: the same rows `franchises_of` answers
    // for one work. It is one read for the continue-watching row's seeds,
    // which are hundreds of works. The default folds `franchises_of` over
    // the works, which a source with few works may keep.
    fn memberships(&mut self, works: &[(String, String)]) -> Vec<Membership> {
        let mut found: Vec<Membership> = Vec::new();
        for (library, id) in works {
            for membership in self.franchises_of(library, id) {
                if !found
                    .iter()
                    .any(|held| held.library == membership.library && held.id == membership.id)
                {
                    found.push(membership);
                }
            }
        }
        found.sort_by(|one, other| (&one.library, &one.id).cmp(&(&other.library, &other.id)));
        found
    }

    /// One franchise as its own page draws it, or nothing where that
    /// `Library` holds no franchise under that id. Every entry is in story
    /// order, held or not, so a gap draws with the file's own title.
    fn franchise(&mut self, library: &str, id: &str) -> Option<Franchise>;

    /// The play list one choice resolves to: one item, or none. The list is
    /// for an album, one work in several files. An episode is a work of its
    /// own, so what follows it is the `Play`'s next block and not a second
    /// item.
    /// A choice whose own main file is missing resolves to nothing.
    fn play(&mut self, library: &str, selection: &Selection) -> Vec<PlayItem>;

    /// Where one episode is in its main file: its part, the file's parts and
    /// duration, and the file's last episode. A play of an episode runs to
    /// the end of its file, so the offer after it and the seconds it runs
    /// read this place. A source with no files answers an episode that is
    /// the whole of its file.
    fn place(&mut self, _library: &str, _series: &str, numbers: (i64, i64)) -> Place {
        Place::whole(numbers)
    }

    /// One title's credited people, split by part and in billing
    /// order within a part.
    fn credits(&mut self, library: &str, id: &str) -> Credits;

    /// Every file of one item, in path order, as the foot of a page reads
    /// them.
    fn files(&mut self, library: &str, item: &str) -> Vec<FileFacts>;

    /// The streams of one video file and the subtitle files mpv loads
    /// beside it. A source that records no streams answers none.
    fn tracks(&mut self, _library: &str, _path: &str) -> stream::Tracks {
        stream::Tracks::default()
    }

    /// The language preferences of the `Player` this browser runs for. A
    /// source that knows of no `Player` answers none, and a page then marks
    /// no subtitle track.
    fn preferences(&self) -> crate::tracks::Preferences {
        crate::tracks::Preferences::default()
    }

    /// One person by the library and the directory that name them,
    /// or nothing where that library holds no such entry.
    fn person(&mut self, library: &str, path: &str) -> Option<Person>;

    /// The work this choice plays, as the providers name it. A source with
    /// no aliases answers the default, and a play of it is then recorded
    /// against the `Player` alone.
    fn identity(&mut self, _library: &str, _selection: &Selection) -> Identity {
        Identity::default()
    }

    /// Every play these people are on, one row per play and work across
    /// every library, newest first, finished or not. A source with no
    /// progress store answers nothing.
    fn continue_watching(&mut self, _people: &[String]) -> Vec<Resume> {
        Vec::new()
    }

    // Every play these people are on of one movie or one series, newest
    // first. A source with no progress store answers nothing.
    fn plays_of(&mut self, _library: &str, _id: &str, _people: &[String]) -> Vec<Resume> {
        Vec::new()
    }

    /// How far each of these people got in every film any of them has a
    /// play of, across every library, keyed by the film's library and id.
    /// A source with no progress store answers an empty map.
    fn film_reach(&mut self, _people: &[String]) -> HashMap<Work, Reach> {
        HashMap::new()
    }

    /// How far each of these people got in every series any of them has a
    /// counted play of, across every library, keyed by the series' library
    /// and id. A source with no progress store answers an empty map.
    fn series_reach(&mut self, _people: &[String]) -> SeriesReaches {
        SeriesReaches::default()
    }

    /// The versions of this source's files as its own connection reads
    /// them, or nothing for a source that keeps no copy of the plays.
    fn versions(&mut self) -> Option<local::Versions> {
        None
    }

    /// Read every play these people are on, and what the series rule
    /// builds on them, as a copy another source over the same files can
    /// adopt. The reader thread reads it so the frame thread never runs
    /// the progress statement for a touch. A source that keeps no copy
    /// answers nothing.
    fn read_plays(&mut self, _people: &[String]) -> Option<local::Kept> {
        None
    }

    /// Take this copy as the answer of the progress read while the files
    /// stand at `at`, the versions this source read before the copy was
    /// asked for. The copy was read after that, so it holds every play up
    /// to `at`. Where the files have moved since, the copy may miss a
    /// write, so it is refused, and the answer is whether it was taken.
    fn adopt_plays(&mut self, _plays: local::Kept, _at: local::Versions) -> bool {
        false
    }

    /// Where these people reached in each episode of one series: the latest
    /// play per episode, in aired order.
    // An episode is in the answer when every one of these people has a play
    // of it, in any group.
    fn episode_progress(
        &mut self,
        _library: &str,
        _series: &str,
        _people: &[String],
    ) -> Vec<Progress> {
        Vec::new()
    }

    /// The strip of what was recommended to these people, the newest
    /// recommendation first, each slot with the people who recommended it.
    /// One person has what was recommended to them, and a room has only what was recommended to
    /// everyone in it. A title leaves when it is over for everyone at the
    /// screen, so a play changes this strip too. A source with no progress
    /// store answers nothing, and an empty room has nothing.
    fn recommended(&mut self, _room: &Room) -> Vec<Slot> {
        Vec::new()
    }

    /// Who recommended one title to the people at the screen, and whom they
    /// recommended it to, with the presses of [`Source::hold`] in the answer.
    fn recommendations(&mut self, _library: &str, _id: &str, _room: &Room) -> Recommendations {
        Recommendations::default()
    }

    /// How far each of these people got in one title, one answer for each
    /// person in the order given. The picker asks it for the people who are
    /// away from the screen, so a source reads their plays of this one title
    /// and keeps the plays of the room that it has.
    fn got(&mut self, _library: &str, _id: &str, people: &[String]) -> Vec<(String, Got)> {
        people
            .iter()
            .map(|person| (person.clone(), Got::Nothing))
            .collect()
    }

    /// Every recommendation the progress store changed since the last call,
    /// resolved to the works and to the people on either side of it. A
    /// source that follows no store answers nothing.
    fn recommendations_touched(&mut self) -> Vec<Touched> {
        Vec::new()
    }

    /// Take the presses that the store does not have yet, in place of the
    /// ones before them. `bus::recommend::Presses` calls it.
    fn hold(&mut self, _presses: &[recommend::Press]) {}

    /// Whether the store has the rows of this press.
    fn recorded(&mut self, _press: &recommend::Press) -> bool {
        false
    }

    /// How large this source's search index is, or nothing where the
    /// source holds none. The stats line reports the numbers, so a run
    /// says what the index cost on the machine it ran on. A source that
    /// answers `Search` from no index of its own answers nothing.
    fn index_size(&mut self) -> Option<search::Size> {
        None
    }

    /// Look for this text in what is said in every video, in place of the
    /// text before it, or for nothing. The answer is whether one will
    /// come: a source with a dialogue index reads it on a thread of its
    /// own, wakes the loop, and gives the answer to [`Source::heard`]. A
    /// source with none answers no.
    fn listen(&mut self, _ask: Option<dialogue::ask::Ask>) -> bool {
        false
    }

    /// The answer to the last [`Source::listen`], once, or nothing while
    /// the source still reads.
    fn heard(&mut self) -> Option<dialogue::Heard> {
        None
    }

    /// What changed since the last call. A progress change here is one the
    /// source cannot name play by play, such as another copy of the store, so
    /// every progress a screen draws is read again.
    fn changed(&mut self) -> Change;

    /// Every play the progress store changed since the last call, resolved
    /// to the works and the people it names. A source that follows
    /// no store answers nothing.
    fn touched(&mut self) -> Vec<Touched> {
        Vec::new()
    }

    /// Compare this screen's copy of a store with these totals from now on,
    /// or with nothing where none are known. A source with no copy of its
    /// own ignores them.
    fn expect(&mut self, _store: copy::Store, _totals: Option<copy::Rows>) {}

    /// Whether a film runs or is about to. A source then leaves the
    /// machine to the player and counts its copies as seldom as it can.
    fn yield_to_film(&mut self, _playing: bool) {}

    /// Each copy that was counted since the last call.
    fn counted(&mut self) -> Vec<(copy::Store, copy::Compared)> {
        Vec::new()
    }

    /// A second source over the same catalog, for a reader thread of its
    /// own, so a read runs off the frame thread. A source that has no
    /// second read to give answers nothing, and the caller then reads in
    /// place. The second source reports no changes and wakes no loop: the
    /// first one takes them.
    fn reader(&mut self) -> Option<Box<dyn Source + Send>> {
        None
    }

    /// Take the handle that wakes the loop, for a source that follows
    /// its files. Another source takes it and does nothing.
    fn wake_by(&mut self, wake: Waker);
}

/// What a person chose, as the three things that resolve to a play
/// list: a movie by its id, a trailer by its title's id, and an
/// episode by its series, season, and aired number. The library is not in here because every read
/// takes it beside the choice.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Selection {
    /// One movie, named by its provider-scoped id.
    Movie {
        /// The movie's id inside its library.
        id: String,
    },
    /// One title's trailer, named by the title's own id.
    Trailer {
        /// The movie's or the series' id inside its library.
        id: String,
    },
    // One episode, which is one work.
    Episode {
        /// The parent series' id inside the library.
        series: String,
        /// The aired season number.
        season: i64,
        /// The aired episode number the person chose.
        episode: i64,
    },
}

impl Selection {
    /// The choice as the browser's log lines name it. Each id goes
    /// through `log::opaque`, so an id that carries a folder name
    /// names no title in the pod log.
    pub fn named(&self) -> String {
        match self {
            Self::Movie { id } => opaque(id),
            Self::Trailer { id } => format!("{} trailer", opaque(id)),
            Self::Episode {
                series,
                season,
                episode,
            } => format!("{} S{season}E{episode}", opaque(series)),
        }
    }
}

/// One item of a play list: the main file's path relative to the
/// library root, and the words the film's own display shows.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PlayItem {
    /// The main file's path, relative to the library root.
    pub path: String,
    /// The catalog's slug for this item, such as `some-film-1999`. The
    /// operator folds the chosen item's slug into the `Play`'s name, so
    /// `kubectl get plays` reads as titles.
    pub slug: String,
    /// The second of the file where the chosen work starts: 0 for a film,
    /// a trailer, and an episode alone in its file, and the start of the
    /// episode's part for an episode of a file of several. Nothing for an
    /// episode of a file of several that has no duration to split, which a
    /// play starts at the beginning of the file.
    pub start: Option<i64>,
    /// The presentation the operator passes through to the `Play`.
    pub presentation: Presentation,
}

/// media-operator's own presentation block, as the catalog answers it.
/// Every empty field is left out of the request, so this type carries
/// the same absences the JSON does.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Presentation {
    /// The medium, `video` for everything this plan resolves. It is
    /// `type` in the JSON, which Rust reserves.
    pub kind: String,
    /// What the item is, `movie` or `series`.
    pub hint: String,
    /// The part the file plays in the work: `trailer`, or empty for the
    /// work itself.
    pub role: String,
    /// The movie's title. An episode carries none.
    pub title: String,
    /// The series' title, from the series row.
    pub series: String,
    /// The aired season number.
    pub season: i64,
    /// The aired episode number.
    pub episode: i64,
    /// The episode's own title.
    pub episode_title: String,
    /// The year of release, the first four digits of the catalog's
    /// released column.
    pub year: i64,
    /// The full ISO date of release, where the catalog holds one.
    pub date: String,
    /// The art path, relative to the library root.
    pub art: String,
    /// The title's logo file, relative to the library root: a film's own,
    /// and an episode's series'. The player's header draws it in place
    /// of the title, and the title as text where this is empty.
    pub logo: String,
    /// The trickplay path, relative to the library root.
    pub trickplay: String,
    /// The spans file the appearances fact wrote for the main file, and
    /// the library's .contributors directory that the spans file names each
    /// portrait under, both relative to the library root. Both are empty
    /// for a file the fact found no faces in.
    pub appearances: String,
    pub contributors: String,
    /// Every span the catalog holds for the main file, in the order the
    /// marks ledger holds them.
    pub marks: Vec<Mark>,
    /// The main file's embedded subtitle streams in container order, then
    /// the text subtitle files beside it that mpv loads, in name order.
    pub subtitles: Vec<Subtitle>,
    /// The main file's audio streams in container order. It is empty for a
    /// file that the probe has not read.
    pub audio: Vec<Audio>,
    /// The main file's video streams in container order, with the active
    /// area of each. It is empty for a file that the probe has not read.
    pub video: Vec<Video>,
}

#[cfg(test)]
mod tests {
    use super::*;

    fn entry(name: &str, art: &[&str]) -> GenreEntry {
        GenreEntry {
            name: name.into(),
            titles: art.len() as u64,
            art: art
                .iter()
                .map(|path| ("screening/films".to_string(), (*path).to_string()))
                .collect(),
        }
    }

    fn posters(entry: &GenreEntry) -> Vec<&str> {
        entry.art.iter().map(|(_, path)| path.as_str()).collect()
    }

    #[test]
    fn a_genre_draws_the_first_four_posters_no_earlier_genre_took() {
        let mut entries = [
            entry("Crime", &["a", "b", "c", "d", "e", "f"]),
            entry("Drama", &["a", "b", "e", "g", "h", "i"]),
        ];
        unrepeated(entries.iter_mut().map(|entry| &mut entry.art));
        assert_eq!(posters(&entries[0]), ["a", "b", "c", "d"]);
        assert_eq!(posters(&entries[1]), ["e", "g", "h", "i"]);
    }

    #[test]
    fn a_genre_whose_candidates_run_out_draws_fewer() {
        let mut entries = [
            entry("Crime", &["a", "b"]),
            entry("Drama", &["a", "b", "c"]),
            entry("Silent", &[]),
        ];
        unrepeated(entries.iter_mut().map(|entry| &mut entry.art));
        assert_eq!(posters(&entries[0]), ["a", "b"]);
        assert_eq!(posters(&entries[1]), ["c"]);
        assert!(entries[2].art.is_empty());
    }

    #[test]
    fn a_genre_whose_every_poster_is_taken_draws_its_first_one_again() {
        let mut entries = [entry("Crime", &["a", "b"]), entry("Drama", &["b", "a"])];
        unrepeated(entries.iter_mut().map(|entry| &mut entry.art));
        assert_eq!(posters(&entries[0]), ["a", "b"]);
        assert_eq!(posters(&entries[1]), ["b"]);
    }

    #[test]
    fn one_path_in_two_libraries_is_two_posters() {
        let mut entries = [
            entry("Crime", &["a"]),
            GenreEntry {
                art: vec![("screening/serials".into(), "a".into())],
                ..entry("Drama", &[])
            },
        ];
        unrepeated(entries.iter_mut().map(|entry| &mut entry.art));
        assert_eq!(entries[0].art, [("screening/films".into(), "a".into())]);
        assert_eq!(entries[1].art, [("screening/serials".into(), "a".into())]);
    }

    #[test]
    fn a_library_names_itself_after_its_namespace() {
        assert_eq!(library_name("screening/features"), "features");
        assert_eq!(library_name("features"), "features");
    }

    #[test]
    fn every_choice_names_itself_for_the_log() {
        assert_eq!(
            Selection::Movie {
                id: "movie:tmdb:7001".into()
            }
            .named(),
            "movie:tmdb:7001"
        );
        assert_eq!(
            Selection::Trailer {
                id: "movie:tmdb:7001".into()
            }
            .named(),
            "movie:tmdb:7001 trailer"
        );
        assert_eq!(
            Selection::Episode {
                series: "series:tvdb:1".into(),
                season: 2,
                episode: 4,
            }
            .named(),
            "series:tvdb:1 S2E4"
        );
    }

    #[test]
    fn a_choice_named_by_its_folder_names_no_folder_in_the_log() {
        let named = Selection::Movie {
            id: "movie:path:Film A (2001)".into(),
        }
        .named();
        assert_eq!(named, crate::log::opaque("movie:path:Film A (2001)"));
        assert!(!named.contains("Film A"));
    }
}
