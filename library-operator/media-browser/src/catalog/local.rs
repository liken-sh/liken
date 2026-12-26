// The Source over plan 06's delivery. Every read is a SQLite read of
// the agent's local file, and a background stream marks changes, so
// the views re-read the file and never ask a service.

use std::collections::{BTreeMap, HashMap};
use std::path::PathBuf;
use std::sync::Arc;
use std::sync::atomic::Ordering;

use rusqlite::{Connection, OpenFlags, Row};

use self::clock::{Clock, Monotonic};
use crate::catalog::copy::{Compared, Rows, Store};
use crate::catalog::dialogue::Heard;
use crate::catalog::dialogue::ask::Ask;
use crate::catalog::draw::Date;
use crate::catalog::franchise;
use crate::catalog::memoriam::Memorial;
use crate::catalog::pool::Candidate;
use crate::catalog::progress::seen::HeldEpisodes;
use crate::catalog::recency::DRAWN;
use crate::catalog::reception::Scored;
use crate::catalog::recommend::{Press, over, series_over};
use crate::catalog::season::Season;
use crate::catalog::stream::Tracks;
use crate::catalog::theme::{self, Held, Member, Theme};
use crate::catalog::{
    Alike, Answer, Change, Credits, Episode, FileFacts, Franchise, FranchiseEntry, GenreEntry, Got,
    Identity, LibraryEntry, Membership, MovieDetails, MovieSet, Order, Person, Place, PlayItem,
    Progress, Query, Reach, Recommendations, Resume, Room, SeasonSort, Seen, Selection,
    SeriesDetails, SeriesReaches, Slot, Sort, Source, Studio, TILES, Touched, Work, library_name,
    recency,
};
use crate::harness::Waker;
use crate::tracks::Preferences;

mod alike;
mod anniversaries;
mod clock;
mod count;
mod details;
mod dialogue;
mod disputed;
mod files;
mod franchises;
mod genres;
mod held;
mod identity;
mod item;
mod memoriam;
mod order;
mod people;
mod place;
mod play;
mod pool;
mod progress;
mod recent;
mod recommend;
mod search;
mod seen;
mod series;
mod streams;
mod studios;
mod subtitles;
mod themes;
mod touched;
mod updates;

pub use dialogue::{Dialogue, RESERVE};
pub use seen::{Kept, Versions};

// The file opens read-only because only scanners write, through their
// agents. A write from here would bypass the agent's CRDT bookkeeping,
// and the row would never reach a peer.
pub struct LocalCatalog {
    database: PathBuf,
    // The progress store's file, attached beside the catalog on the same
    // connection, so a progress read is one statement across the two.
    // Nothing here means the progress reads answer empty.
    store: Option<PathBuf>,
    connection: Option<Connection>,
    shared: Arc<updates::Shared>,
    // The thread that listens to the agent of a Database, in place of the
    // streams. The reader's copy has none.
    feed: Option<updates::socket::Feed>,
    shelf: Arc<search::Shelf>,
    // The dialogue index and the thread that answers from it. Nothing on a
    // source with no library root, and on the reader's copy, which answers
    // no search.
    dialogue: Option<dialogue::Threads>,
    // The threads that count this screen's copies, one for each store whose
    // totals arrived. The reader's copy has none.
    counters: BTreeMap<Store, count::Counter>,
    // Whether a film runs, which a counter that starts later must know too.
    playing: bool,
    page_reads: Option<PageReads>,
    // Whether this source owns the update streams. The source the browser
    // holds owns them and stops them when it drops. The second source over
    // the same file reads alone and stops nothing.
    streams: bool,
    // The last answer of the progress read. See `seen.rs`.
    kept: Option<seen::Kept>,
    // The language preferences of the `Player` this browser runs for,
    // which library-operator writes into the environment.
    preferences: Preferences,
    // The seasons a home page has a strip for, which library-operator
    // writes into the environment too.
    seasons: Vec<Season>,
}

type PersonEntries = Arc<Vec<(String, String)>>;

#[derive(Default)]
struct PageReads {
    people: HashMap<(String, String), PersonEntries>,
    kinds: Option<Arc<HashMap<String, String>>>,
    scored: Option<Arc<Vec<Scored>>>,
    themes: Option<Arc<Vec<Held>>>,
    remembered: Option<(Date, Arc<Memorial>)>,
}

impl LocalCatalog {
    // `database` is the agent's SQLite file, and `api` is the agent's
    // loopback HTTP base. One stream per table follows updates
    // from construction on, so an event before the first read still
    // marks a re-read and nothing lands unseen. `themes` is beside them,
    // because a scan can add a theme to titles that do not change.
    pub fn new(database: impl Into<PathBuf>, api: &str) -> Self {
        Self::with_clocks(database, api, Monotonic, Monotonic)
    }

    fn with_clocks(
        database: impl Into<PathBuf>,
        api: &str,
        retry: impl Clock + Clone,
        quiet: impl Clock,
    ) -> Self {
        let shared = Arc::new(updates::Shared::default());
        for table in ["movies", "series", "episodes", "themes"] {
            updates::follow(
                shared.clone(),
                api.to_string(),
                table,
                Change::Catalog,
                retry.clone(),
            );
        }
        Self::over(database.into(), shared, None, quiet)
    }

    /// The source over a Database of sqlite-operator. `socket` is in the same
    /// volume as the file, and its agent says when the file changed.
    pub fn beside(database: impl Into<PathBuf>, socket: impl Into<PathBuf>) -> Self {
        let database = database.into();
        let shared = Arc::new(updates::Shared::default());
        let feed =
            updates::socket::follow(shared.clone(), database.clone(), socket.into(), Monotonic);
        Self::over(database, shared, Some(feed), Monotonic)
    }

    fn over(
        database: PathBuf,
        shared: Arc<updates::Shared>,
        feed: Option<updates::socket::Feed>,
        quiet: impl Clock,
    ) -> Self {
        let shelf = Arc::new(search::Shelf::default());
        search::follow(shelf.clone(), shared.clone(), database.clone(), quiet);
        Self {
            database,
            store: None,
            connection: None,
            shared,
            feed,
            shelf,
            dialogue: None,
            counters: BTreeMap::new(),
            playing: false,
            page_reads: None,
            streams: true,
            kept: None,
            preferences: Preferences::default(),
            seasons: Vec::new(),
        }
    }

    /// The same source with the seasons its home page has a strip for.
    pub fn with_seasons(mut self, seasons: Vec<Season>) -> Self {
        self.seasons = seasons;
        self
    }

    /// The same source with the `Player`'s language preferences, which a
    /// movie's page marks the tracks of a play by.
    pub fn with_preferences(mut self, preferences: Preferences) -> Self {
        self.preferences = preferences;
        self
    }

    /// The same source with an index of its own over what is said in each
    /// video. `api` is the catalog agent's own HTTP API base, whose
    /// `dialogue` stream says when a text file is new. A source over a
    /// Database learns that from its socket.
    pub fn with_dialogue(mut self, dialogue: Dialogue, api: &str) -> Self {
        let changes = Arc::new(updates::Shared::default());
        match &self.feed {
            Some(feed) => feed.mark_dialogue(changes.clone()),
            None => updates::follow(
                changes.clone(),
                api.to_string(),
                "dialogue",
                Change::Catalog,
                Monotonic,
            ),
        }
        self.dialogue = Some(dialogue::Threads::start(
            self.database.clone(),
            dialogue,
            changes,
            self.shared.clone(),
            Monotonic,
        ));
        self
    }

    /// The same source with the progress store beside the catalog.
    /// `updates` is the progress agent's own HTTP API base. A change to any
    /// of the plays' tables names the play the row belongs to, and
    /// [`Source::touched`] answers the works and the people of each play.
    /// [`Source::recommendations_touched`] does the same for each press on
    /// the Recommend mark. A file that is not there yet leaves the progress
    /// reads empty.
    pub fn with_progress(self, path: PathBuf, updates: &str) -> Self {
        let shared = self.shared.clone();
        self.over_progress(path, |_| {
            for table in [
                "plays",
                "play_people",
                "play_aliases",
                "recommendations",
                "recommendation_people",
            ] {
                updates::follow(
                    shared.clone(),
                    updates.to_string(),
                    table,
                    Change::Progress,
                    Monotonic,
                );
            }
        })
    }

    /// The same source with a progress store that is a Database of
    /// sqlite-operator. `socket` is in the same volume as the file, and its
    /// agent says when the file changed. It names plays and presses as
    /// [`Self::with_progress`] does.
    pub fn with_progress_beside(self, path: PathBuf, socket: PathBuf) -> Self {
        let shared = self.shared.clone();
        self.over_progress(path, |path| {
            updates::socket::progress::follow(shared, path.clone(), socket, Monotonic);
        })
    }

    fn over_progress(mut self, path: PathBuf, follow: impl FnOnce(&PathBuf)) -> Self {
        if !path.exists() {
            eprintln!("media-browser: no progress store at {}", path.display());
            return self;
        }
        follow(&path);
        self.store = Some(path);
        self
    }

    // The connection opens on demand and drops on any failure, because
    // plan 06 lets the agent be absent for a moment. A missing or
    // half-born file reads as empty, and the next call retries. The
    // failure is logged, because a wall that draws nothing looks the
    // same whether the catalog is empty or the file is unreachable, and
    // the log is where the difference shows.
    fn read_result<T>(
        &mut self,
        run: impl FnOnce(&Connection) -> rusqlite::Result<T>,
    ) -> rusqlite::Result<T> {
        if self.connection.is_none() {
            let flags = OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX;
            match Connection::open_with_flags(&self.database, flags) {
                Ok(connection) => {
                    self.attach(&connection);
                    self.connection = Some(connection);
                    // A new connection's `data_version` counts from its own
                    // start, so a copy checked against the old one could
                    // match by chance.
                    self.kept = None;
                }
                Err(error) => {
                    eprintln!(
                        "media-browser: cannot open the catalog {}: {error}",
                        self.database.display()
                    );
                    return Err(error);
                }
            }
        }
        let result = run(self.connection.as_ref().expect("the connection opened"));
        if result.is_err() {
            self.connection = None;
        }
        result
    }

    // The progress file joins this connection as the schema `progress`.
    // SQLite opens an attached file with the flags the main file carries,
    // and the main file is read-only, so the store is read-only too, and no
    // write from here can bypass the agent's bookkeeping. A failed attach
    // leaves the progress reads answering empty, and the log line is
    // the only sign of the difference from an empty store.
    fn attach(&self, connection: &Connection) {
        let Some(store) = &self.store else {
            return;
        };
        let path = store.to_string_lossy().into_owned();
        if let Err(error) = connection.execute("ATTACH DATABASE ?1 AS progress", [&path]) {
            eprintln!(
                "media-browser: cannot open the progress store {}: {error}",
                store.display()
            );
        }
    }

    fn read<T>(&mut self, run: impl FnOnce(&Connection) -> rusqlite::Result<Vec<T>>) -> Vec<T> {
        self.read_result(run).unwrap_or_default()
    }

    // Every play this audience is on, from the kept copy while neither file
    // has changed, and from one read of the store otherwise. A failed read
    // answers nothing and keeps no copy, so the next call reads again. A
    // source with no store attached answers nothing and keeps its
    // connection.
    fn seen(&mut self, people: &[String]) -> Arc<Vec<Seen>> {
        if self.store.is_none() {
            return Arc::default();
        }
        let Ok(versions) = self.read_result(seen::versions) else {
            return Arc::default();
        };
        if let Some(kept) = self
            .kept
            .as_ref()
            .filter(|kept| kept.answers(people, versions))
        {
            return kept.seen.clone();
        }
        match self.read_result(|connection| progress::seen(connection, people)) {
            Ok(plays) => {
                if let Some(newest) = plays.iter().map(|row| row.resume.progress.order().0).max() {
                    let mut observed = self.shared.observed.lock().unwrap();
                    *observed = (*observed).max(newest);
                }
                let kept = seen::Kept::new(people, versions, plays);
                let answer = kept.seen.clone();
                self.kept = Some(kept);
                answer
            }
            Err(_) => Arc::default(),
        }
    }

    // The episodes the catalog holds of each series the kept plays name,
    // from the kept copy where it has them, and read into it otherwise. It
    // follows a call to `seen`, which leaves the copy current. A failed
    // read answers nothing and keeps nothing, so the next call reads again.
    fn held(&mut self) -> Arc<HeldEpisodes> {
        let Some(kept) = self.kept.as_ref() else {
            return Arc::default();
        };
        if let Some(held) = &kept.held {
            return held.clone();
        }
        let series = crate::catalog::progress::seen::named(&kept.seen);
        match self.read_result(|connection| held::held(connection, &series)) {
            Ok(episodes) => {
                let episodes = Arc::new(episodes);
                if let Some(kept) = self.kept.as_mut() {
                    kept.held = Some(episodes.clone());
                }
                episodes
            }
            Err(_) => Arc::default(),
        }
    }

    fn person_entries(&mut self, library: &str, path: &str) -> Option<PersonEntries> {
        let key = (library.to_string(), path.to_string());
        if let Some(entries) = self
            .page_reads
            .as_ref()
            .and_then(|reads| reads.people.get(&key))
        {
            return Some(entries.clone());
        }

        let entries = Arc::new(
            self.read_result(|connection| people::entries(connection, library, path))
                .ok()?,
        );
        if let Some(reads) = self.page_reads.as_mut()
            && reads.people.len() < DRAWN
        {
            reads.people.insert(key, entries.clone());
        }
        Some(entries)
    }

    fn library_kinds(&mut self) -> Option<Arc<HashMap<String, String>>> {
        if let Some(kinds) = self
            .page_reads
            .as_ref()
            .and_then(|reads| reads.kinds.as_ref())
        {
            return Some(kinds.clone());
        }

        let kinds = Arc::new(self.read_result(people::kinds).ok()?);
        if let Some(reads) = self.page_reads.as_mut() {
            reads.kinds = Some(kinds.clone());
        }
        Some(kinds)
    }

    // Every film's scores, from the page's own copy where it has read them,
    // because the pool weighs both sides and the drawn strip reads one.
    fn scored(&mut self) -> Arc<Vec<Scored>> {
        if let Some(scored) = self
            .page_reads
            .as_ref()
            .and_then(|reads| reads.scored.as_ref())
        {
            return scored.clone();
        }
        let scored = Arc::new(self.read(disputed::scored));
        if let Some(reads) = self.page_reads.as_mut() {
            reads.scored = Some(scored.clone());
        }
        scored
    }
}

impl LocalCatalog {
    // The titles one person directed or led.
    fn led(&mut self, library: &str, path: &str) -> Answer {
        let name = self.read(|connection| people::name(connection, library, path));
        let (Some(entries), Some(kinds)) =
            (self.person_entries(library, path), self.library_kinds())
        else {
            return Answer::default();
        };
        let titles = self.read_result(|connection| memoriam::titles(connection, &entries, &kinds));
        Answer {
            name: name.into_iter().next().unwrap_or_default(),
            slots: titles.map(|(led, _)| led).unwrap_or_default(),
        }
    }

    // The films and series of one theme.
    fn themed(&mut self, theme: &Theme) -> Vec<Member> {
        let Some(kinds) = self.library_kinds() else {
            return Vec::new();
        };
        self.read(|connection| themes::titles(connection, &theme.slug, &kinds))
    }

    // The episodes of one theme.
    fn themed_episodes(&mut self, theme: &Theme) -> Vec<Member> {
        let Some(kinds) = self.library_kinds() else {
            return Vec::new();
        };
        self.read(|connection| themes::episodes(connection, &theme.slug, &kinds))
    }
}

impl Drop for LocalCatalog {
    fn drop(&mut self) {
        if self.streams {
            self.shared.halt();
        }
    }
}

// The kind names the item table. This closed match is the whole of
// what may reach the SQL text, so no caller-supplied string is ever
// formatted into a query.
fn item_table(kind: &str) -> Option<&'static str> {
    match kind {
        "movies" => Some("movies"),
        "series" => Some("series"),
        _ => None,
    }
}

// One library's slots come off both item tables in one read. A library
// has one kind, so one half of the union is empty and the whole is that
// kind's rows, each stamped with its kind. The library binds once as
// `?1` for both halves, and the sort key is selected only to order the
// union.
// The sort formats into the outer ORDER BY. Title reads off the
// (library, sort_key) index, the two release orders off (library, released),
// and the two rating orders off (library, rating), so no order scans.
fn library_sql(sort: Sort, has_rating: bool) -> String {
    format!(
        "SELECT * FROM (\
           SELECT {columns}, {movies} AS seasons, 'movies' AS kind, sort_key, \
                  {score} \
           FROM movies WHERE library = ?1 \
           UNION ALL \
           SELECT {columns}, {series} AS seasons, 'series' AS kind, sort_key, \
                  {score} \
           FROM series WHERE library = ?1\
         ) ORDER BY {ordering}",
        columns = item::COLUMNS,
        movies = item::seasons("movies"),
        series = item::seasons("series"),
        score = match (sort.rates(), has_rating) {
            (false, _) => "NULL AS score".to_string(),
            (true, true) => format!("{} AS score, rating", item::SCORE),
            (true, false) => format!("{} AS score, NULL AS rating", item::BODY_SCORE),
        },
        ordering = ordering(sort),
    )
}

// The rating is null in a row the scan has not written since the column
// arrived, and in every row of a catalog that has no such column yet, and
// the ORDER BY puts those rows last. Their slots carry the number from the
// body, so a rating order sorts the answer again by the number each card
// shows. Once a full walk has filled the column, the rows are already in
// that order, and the sort is one comparison for each row.
fn library_slots(
    connection: &Connection,
    library: &str,
    sort: Sort,
) -> rusqlite::Result<Vec<Slot>> {
    let has_rating = sort.rates() && item::has_rating(connection)?;
    let sql = library_sql(sort, has_rating);
    let mut rows = collect(connection, &sql, &[&library], |row| {
        let kind: String = row.get(item::WIDTH + 1)?;
        Ok((
            row.get::<_, String>(item::WIDTH + 2)?,
            Slot {
                seasons: row.get(item::WIDTH)?,
                score: item::score(row, item::WIDTH + 3)?,
                ..Slot::of(library, &kind, item::title(row)?)
            },
        ))
    })?;
    if sort.rates() {
        rows.sort_by(|(key, slot), (other_key, other)| {
            order::compared(sort, (key, slot), (other_key, other))
        });
    }
    Ok(rows.into_iter().map(|(_, slot)| slot).collect())
}

/// The plan SQLite takes for a library's wall in one order, one line per
/// step, which the plan test reads.
#[cfg(test)]
fn library_plan(connection: &Connection, sort: Sort) -> rusqlite::Result<Vec<String>> {
    let sql = format!("EXPLAIN QUERY PLAN {}", library_sql(sort, true));
    collect(connection, &sql, &[&"test/films"], |row| row.get(3))
}

// The ORDER BY one sort names. The closed match is all that can reach
// the SQL text, and the sort key breaks every tie so a read answers the
// same order every time.
fn ordering(sort: Sort) -> &'static str {
    match sort {
        Sort::Title => "sort_key",
        Sort::Newest => "released DESC, sort_key",
        Sort::Oldest => "released ASC, sort_key",
        Sort::Highest => "rating DESC, sort_key",
        Sort::Lowest => "rating ASC NULLS LAST, sort_key",
    }
}

// The posters of one library's newest-added titles that have one, in the
// order the Added query reads them, and no more than a tile holds.
fn newest_art(connection: &Connection, library: &str, kind: &str) -> rusqlite::Result<Vec<String>> {
    let Some(table) = item_table(kind) else {
        return Ok(Vec::new());
    };
    let sql = format!(
        "SELECT art FROM {table} WHERE library = ?1 AND art != '' \
         ORDER BY added DESC, id LIMIT {TILES}"
    );
    collect(connection, &sql, &[&library], |row| row.get(0))
}

fn collect<T>(
    connection: &Connection,
    sql: &str,
    params: &[&dyn rusqlite::ToSql],
    map: impl Fn(&Row<'_>) -> rusqlite::Result<T>,
) -> rusqlite::Result<Vec<T>> {
    let mut statement = connection.prepare(sql)?;
    let rows = statement.query_map(params, |row| map(row))?;
    rows.collect()
}

impl Source for LocalCatalog {
    fn observed_position(&self) -> crate::catalog::progress::Version {
        *self.shared.observed.lock().unwrap()
    }

    fn begin_page_read(&mut self) {
        self.page_reads = Some(PageReads::default());
    }

    fn end_page_read(&mut self) {
        self.page_reads = None;
    }

    fn libraries(&mut self) -> Vec<LibraryEntry> {
        // A library has one kind, so the union yields one row per library, and
        // the outer ORDER BY gives the libraries strip its order.
        let sql = "SELECT library, kind, items FROM (\
                     SELECT library, 'movies' AS kind, COUNT(*) AS items \
                     FROM movies GROUP BY library \
                     UNION ALL \
                     SELECT library, 'series' AS kind, COUNT(*) AS items \
                     FROM series GROUP BY library\
                   ) ORDER BY library";
        let mut entries: Vec<LibraryEntry> = self.read(|connection| {
            collect(connection, sql, &[], |row| {
                Ok(LibraryEntry {
                    library: row.get(0)?,
                    kind: row.get(1)?,
                    items: row.get::<_, i64>(2)?.max(0) as u64,
                    art: Vec::new(),
                })
            })
        });
        // The art is one read per library, because the count is a grouped
        // read of the whole table and the art is the head of that library's
        // own (library, added) index.
        for entry in &mut entries {
            let library = entry.library.clone();
            let kind = entry.kind.clone();
            entry.art = self.read(|connection| newest_art(connection, &library, &kind));
        }
        entries
    }

    fn genres(&mut self) -> Vec<GenreEntry> {
        let Some(kinds) = self.library_kinds() else {
            return Vec::new();
        };
        self.read(|connection| genres::entries(connection, &kinds))
    }

    fn franchises(&mut self) -> Vec<FranchiseEntry> {
        self.read(franchises::all)
    }

    fn wall(&mut self, query: &Query) -> Answer {
        match query {
            Query::Library { library, sort } => Answer {
                name: library_name(library).to_string(),
                slots: self.read(|connection| library_slots(connection, library, *sort)),
            },
            Query::Person { library, path } => {
                let name = self
                    .read(|connection| people::name(connection, library, path))
                    .into_iter()
                    .next()
                    .unwrap_or_default();
                let slots = if let Some(entries) = self.person_entries(library, path) {
                    let kinds = self.library_kinds();
                    kinds.map_or_else(Vec::new, |kinds| {
                        self.read(|connection| people::works(connection, &entries, &kinds))
                    })
                } else {
                    Vec::new()
                };
                Answer { name, slots }
            }
            Query::Set { library, id } => {
                let Some(set) = self.set(library, id) else {
                    return Answer::default();
                };
                Answer {
                    name: set.title,
                    slots: set
                        .members
                        .into_iter()
                        .map(|member| Slot::of(library, "movies", member))
                        .collect(),
                }
            }
            Query::Released { fold } => Answer {
                name: String::new(),
                slots: recency::filled(
                    *fold,
                    self.read(|connection| recent::candidates(connection, Order::Released)),
                ),
            },
            Query::Added { fold } => Answer {
                name: String::new(),
                slots: recency::filled(
                    *fold,
                    self.read(|connection| recent::candidates(connection, Order::Added)),
                ),
            },
            Query::Genre { name, order, sort } => {
                let kinds = self.library_kinds();
                Answer {
                    name: name.clone(),
                    slots: kinds.map_or_else(Vec::new, |kinds| {
                        self.read(|connection| {
                            genres::titles(connection, name, *order, *sort, &kinds)
                        })
                    }),
                }
            }
            Query::Franchise { library, id } => franchise::answer(self.franchise(library, id)),
            Query::Studio { name, sort } => {
                let kinds = self.library_kinds();
                Answer {
                    name: name.clone(),
                    slots: kinds.map_or_else(Vec::new, |kinds| {
                        self.read(|connection| studios::titles(connection, name, *sort, &kinds))
                    }),
                }
            }
            Query::Search { text } => Answer {
                name: String::new(),
                slots: self.shelf.find(text),
            },
            Query::Anniversaries { today } => Answer {
                name: String::new(),
                slots: self.read(|connection| anniversaries::titles(connection, *today)),
            },
            Query::Disputed { side } => {
                let films = self.scored();
                Answer {
                    name: String::new(),
                    slots: self.read(|connection| disputed::titles(connection, &films, *side)),
                }
            }
            Query::Subgenre { theme, sort } => Answer {
                name: String::new(),
                slots: themes::sorted(self.themed(theme), *sort),
            },
            Query::Season { theme, sort } => Answer {
                name: String::new(),
                slots: theme::ordered(self.themed(theme), theme, *sort),
            },
            Query::SeasonEpisodes { theme, picked } => {
                let episodes = self.themed_episodes(theme);
                let sort = picked.map_or(SeasonSort::Strongest, SeasonSort::Picked);
                Answer {
                    name: String::new(),
                    slots: theme::ordered(episodes, theme, sort),
                }
            }
            Query::InMemoriam { today } => Answer {
                name: String::new(),
                slots: self.remembered(*today).shared.clone(),
            },
            Query::Remembered { library, path } => self.led(library, path),
            Query::Recommended { room } => Answer {
                name: String::new(),
                slots: self.recommended(room),
            },
        }
    }

    fn index_size(&mut self) -> Option<crate::catalog::search::Size> {
        Some(self.shelf.held()?.size())
    }

    fn pool(&mut self, today: Date) -> Vec<Candidate> {
        let mut pool = self.read(|connection| pool::candidates(connection, today));
        pool.extend(crate::catalog::pool::listed(self, today));
        pool
    }

    fn seasons(&self) -> Vec<Season> {
        self.seasons.clone()
    }

    // A page asks twice, for its strips and for the shared one's cards.
    fn remembered(&mut self, today: Date) -> Arc<Memorial> {
        if let Some((_, remembered)) = self
            .page_reads
            .as_ref()
            .and_then(|reads| reads.remembered.as_ref())
            .filter(|(date, _)| *date == today)
        {
            return remembered.clone();
        }
        let people = self.library_kinds().map_or_else(Vec::new, |kinds| {
            self.read(|connection| memoriam::shown(connection, today, &kinds))
        });
        let remembered = Arc::new(Memorial::of(people));
        if let Some(reads) = self.page_reads.as_mut() {
            reads.remembered = Some((today, remembered.clone()));
        }
        remembered
    }

    // A page asks twice, for its season and for its subgenres.
    fn themes(&mut self) -> Arc<Vec<Held>> {
        if let Some(themes) = self
            .page_reads
            .as_ref()
            .and_then(|reads| reads.themes.as_ref())
        {
            return themes.clone();
        }
        let themes = Arc::new(self.read(themes::held));
        if let Some(reads) = self.page_reads.as_mut() {
            reads.themes = Some(themes.clone());
        }
        themes
    }

    fn movie(&mut self, library: &str, id: &str) -> Option<MovieDetails> {
        self.read(|connection| details::movie(connection, library, id))
            .into_iter()
            .next()
    }

    fn set(&mut self, library: &str, id: &str) -> Option<MovieSet> {
        self.read(|connection| details::set(connection, library, id))
            .into_iter()
            .next()
    }

    fn series(&mut self, library: &str, id: &str) -> Option<SeriesDetails> {
        self.read(|connection| series::series(connection, library, id))
            .into_iter()
            .next()
    }

    fn episodes(&mut self, library: &str, id: &str) -> Vec<Episode> {
        self.read(|connection| series::episodes(connection, library, id))
    }

    fn play(&mut self, library: &str, selection: &Selection) -> Vec<PlayItem> {
        match selection {
            Selection::Movie { id } => self.read(|connection| play::movie(connection, library, id)),
            Selection::Trailer { id } => {
                self.read(|connection| play::trailer(connection, library, id))
            }
            Selection::Episode {
                series,
                season,
                episode,
            } => self
                .read(|connection| play::episodes(connection, library, series, *season, *episode)),
        }
    }

    fn place(&mut self, library: &str, series: &str, numbers: (i64, i64)) -> Place {
        self.read_result(|connection| place::place(connection, library, series, numbers))
            .unwrap_or_else(|_| Place::whole(numbers))
    }

    fn identity(&mut self, library: &str, selection: &Selection) -> Identity {
        // An episode records against its series, because an episode has no
        // provider id of its own. A trailer records against nothing, because
        // a trailer is not the work.
        let (item, season, episode) = match selection {
            Selection::Movie { id } => (id, 0, 0),
            Selection::Episode {
                series,
                season,
                episode,
            } => (series, *season, *episode),
            Selection::Trailer { .. } => return Identity::default(),
        };

        let mut found = self
            .read(|connection| identity::of(connection, library, item))
            .into_iter()
            .next()
            .unwrap_or_default();
        found.season = season;
        found.episode = episode;
        found
    }

    fn alike(&mut self, library: &str, id: &str) -> Vec<Alike> {
        self.read(|connection| alike::films(connection, library, id))
    }

    fn studios(&mut self, names: &[String]) -> Vec<Studio> {
        self.read(|connection| studios::named(connection, names))
    }

    fn franchises_of(&mut self, library: &str, id: &str) -> Vec<Membership> {
        self.read(|connection| franchises::strips(connection, library, id))
    }

    fn memberships(&mut self, works: &[(String, String)]) -> Vec<Membership> {
        if works.is_empty() {
            return Vec::new();
        }
        self.read(|connection| franchises::memberships(connection, works))
    }

    fn franchise(&mut self, library: &str, id: &str) -> Option<Franchise> {
        self.read(|connection| franchises::franchise(connection, library, id))
            .into_iter()
            .next()
    }

    fn credits(&mut self, library: &str, id: &str) -> Credits {
        self.read(|connection| people::credits(connection, library, id))
            .into_iter()
            .next()
            .unwrap_or_default()
    }

    fn files(&mut self, library: &str, item: &str) -> Vec<FileFacts> {
        self.read(|connection| files::files(connection, library, item))
    }

    fn tracks(&mut self, library: &str, path: &str) -> Tracks {
        self.read(|connection| {
            streams::tracks(connection, library, path).map(|tracks| vec![tracks])
        })
        .pop()
        .unwrap_or_default()
    }

    fn preferences(&self) -> Preferences {
        self.preferences.clone()
    }

    fn person(&mut self, library: &str, path: &str) -> Option<Person> {
        let person = self
            .read(|connection| people::local_person(connection, library, path))
            .into_iter()
            .next()?;
        if person.biography && person.headshot {
            return Some(person);
        }
        let entries = self.person_entries(library, path)?;
        self.read(|connection| people::person(connection, person, &entries))
            .into_iter()
            .next()
    }

    fn continue_watching(&mut self, people: &[String]) -> Vec<Resume> {
        crate::catalog::progress::seen::every(&self.seen(people), people, None)
    }

    fn plays_of(&mut self, library: &str, id: &str, people: &[String]) -> Vec<Resume> {
        crate::catalog::progress::seen::every(&self.seen(people), people, Some((library, id)))
    }

    fn film_reach(&mut self, people: &[String]) -> HashMap<Work, Reach> {
        crate::catalog::progress::seen::films(&self.seen(people), people)
    }

    // The answer is kept with the plays it was built from, so a wall that
    // reads it again on every re-read walks the plays once per write. The
    // copy holds one answer for each audience asked of it, and a write
    // drops them all with the plays.
    fn series_reach(&mut self, people: &[String]) -> SeriesReaches {
        let seen = self.seen(people);
        if seen.is_empty() {
            return SeriesReaches::default();
        }
        if let Some(answer) = self.kept.as_ref().and_then(|kept| kept.series(people)) {
            return answer;
        }
        let held = self.held();
        let answer = Arc::new(crate::catalog::progress::seen::series(&seen, &held, people));
        if let Some(kept) = self.kept.as_mut() {
            kept.series.push((people.to_vec(), answer.clone()));
        }
        answer
    }

    fn recommended(&mut self, room: &Room) -> Vec<Slot> {
        if self.store.is_none() {
            return Vec::new();
        }
        let offered = self.read(|connection| recommend::offered(connection, room));
        if offered.is_empty() {
            return Vec::new();
        }
        let films = self.film_reach(&room.here);
        let series = self.series_reach(&room.here);
        let seen = |offer: &recommend::Offered, person: &String| match offer.table {
            "series" => series_over(series.get(&offer.work), person),
            _ => films
                .get(&offer.work)
                .is_some_and(|reach| reach.finish(person).is_some()),
        };
        let standing: Vec<recommend::Offered> = offered
            .into_iter()
            .filter(|offer| !room.here.iter().all(|person| seen(offer, person)))
            .collect();
        self.read(|connection| recommend::slots(connection, &standing))
    }

    fn recommendations(&mut self, library: &str, id: &str, room: &Room) -> Recommendations {
        if self.store.is_none() {
            return Recommendations::default();
        }
        let stored = self
            .read_result(|connection| recommend::page(connection, library, id, room))
            .unwrap_or_default();
        let held = self.shared.presses.lock().unwrap();
        over(stored, &held, library, id, room)
    }

    // The plays of the room stay in the kept copy, because this read is of
    // other people and of one title.
    fn got(&mut self, library: &str, id: &str, people: &[String]) -> Vec<(String, Got)> {
        let mut plays = Vec::new();
        if self.store.is_some() && !people.is_empty() {
            plays = self.read(|connection| progress::seen_of(connection, people, library, id));
        }
        let work: Work = (library.to_string(), id.to_string());
        let named = crate::catalog::progress::seen::named(&plays);
        let held = match named.contains(&work) {
            true => self
                .read_result(|connection| held::held(connection, &[work.clone()].into()))
                .unwrap_or_default(),
            false => HeldEpisodes::default(),
        };
        let films = crate::catalog::progress::seen::films(&plays, people);
        let series = crate::catalog::progress::seen::series(&plays, &held, people);
        people
            .iter()
            .map(|person| {
                let got = match series.get(&work) {
                    Some(reach) => Got::series(Some(reach), person),
                    None => Got::film(films.get(&work), person),
                };
                (person.clone(), got)
            })
            .collect()
    }

    // Resolved on the browser's own connection, as `touched` is.
    fn recommendations_touched(&mut self) -> Vec<Touched> {
        if !self.streams || self.store.is_none() {
            return Vec::new();
        }
        let presses = self.shared.take_recommended();
        if presses.is_empty() {
            return Vec::new();
        }
        match self.read_result(|connection| recommend::resolve(connection, &presses)) {
            Ok(touched) => touched,
            Err(_) => {
                self.shared.progressed.store(true, Ordering::Release);
                Vec::new()
            }
        }
    }

    fn hold(&mut self, presses: &[Press]) {
        *self.shared.presses.lock().unwrap() = presses.to_vec();
    }

    fn recorded(&mut self, press: &Press) -> bool {
        self.store.is_some()
            && self
                .read_result(|connection| recommend::recorded(connection, press))
                .unwrap_or(false)
    }

    fn versions(&mut self) -> Option<Versions> {
        self.store.as_ref()?;
        self.read_result(seen::versions).ok()
    }

    // Everything a progress read of this audience needs, read here: the
    // plays, the episodes held of each series they name, and the series
    // rule's answer. A read that fails leaves the copy of an earlier read
    // in place, so the copy is answered only where it answers this
    // audience at the files' versions now.
    fn read_plays(&mut self, people: &[String]) -> Option<Kept> {
        self.store.as_ref()?;
        self.series_reach(people);
        let now = self.versions()?;
        self.kept
            .as_ref()
            .filter(|kept| kept.answers(people, now))
            .cloned()
    }

    fn adopt_plays(&mut self, plays: Kept, at: Versions) -> bool {
        if self.versions() != Some(at) {
            return false;
        }
        self.kept = Some(plays.adopted(at));
        true
    }

    fn episode_progress(
        &mut self,
        library: &str,
        series: &str,
        people: &[String],
    ) -> Vec<Progress> {
        crate::catalog::progress::seen::episodes(&self.seen(people), library, series, people)
    }

    fn listen(&mut self, ask: Option<Ask>) -> bool {
        let Some(dialogue) = &self.dialogue else {
            return false;
        };
        dialogue.ask(ask);
        true
    }

    fn heard(&mut self) -> Option<Heard> {
        self.dialogue.as_ref()?.heard()
    }

    fn changed(&mut self) -> Change {
        if !self.streams {
            return Change::None;
        }
        Change::of(
            self.shared.changed.swap(false, Ordering::AcqRel),
            self.shared.progressed.swap(false, Ordering::AcqRel),
        )
    }

    // The plays resolve on the browser's own connection, because the
    // stream's thread holds none. A resolve that fails marks the progress
    // store changed, so the browser reads everything it draws instead of
    // losing the change.
    fn touched(&mut self) -> Vec<Touched> {
        if !self.streams || self.store.is_none() {
            return Vec::new();
        }
        let plays = self.shared.take_touched();
        if plays.is_empty() {
            return Vec::new();
        }
        match self.read_result(|connection| touched::resolve(connection, &plays)) {
            Ok(touched) => touched,
            Err(_) => {
                self.shared.progressed.store(true, Ordering::Release);
                Vec::new()
            }
        }
    }

    fn wake_by(&mut self, wake: Waker) {
        if self.streams {
            *self.shared.wake.lock().unwrap() = Some(wake);
        }
    }

    // The thread of a store starts with its first totals, so a run that
    // hears of none counts nothing.
    fn expect(&mut self, store: Store, totals: Option<Rows>) {
        if !self.counters.contains_key(&store) && totals.is_some() {
            let database = match store {
                Store::Catalog => Some(self.database.clone()),
                Store::Progress => self.store.clone(),
            };
            let shared = self.shared.clone();
            let wake: Waker = Arc::new(move || {
                let wake = shared.wake.lock().unwrap().clone();
                if let Some(wake) = wake {
                    wake();
                }
            });
            if let Some(counter) = database
                .and_then(|database| count::Counter::start(store, database, count::PACE, wake))
            {
                counter.busy(self.playing);
                self.counters.insert(store, counter);
            }
        }
        if let Some(counter) = self.counters.get(&store) {
            counter.expect(totals);
        }
    }

    fn yield_to_film(&mut self, playing: bool) {
        self.playing = playing;
        for counter in self.counters.values() {
            counter.busy(playing);
        }
    }

    fn counted(&mut self) -> Vec<(Store, Compared)> {
        self.counters
            .iter()
            .filter_map(|(store, counter)| Some((*store, counter.counted()?)))
            .collect()
    }

    // The second source over the same file: its own read-only connection,
    // opened on its first read, and no claim on the streams.
    // It attaches the same progress store and carries the same preferences,
    // so a read off the reader thread answers what the first source answers.
    fn reader(&mut self) -> Option<Box<dyn Source + Send>> {
        Some(Box::new(Self {
            database: self.database.clone(),
            store: self.store.clone(),
            connection: None,
            shared: self.shared.clone(),
            feed: None,
            shelf: self.shelf.clone(),
            dialogue: None,
            counters: BTreeMap::new(),
            playing: false,
            page_reads: None,
            streams: false,
            kept: None,
            preferences: self.preferences.clone(),
            seasons: self.seasons.clone(),
        }))
    }
}

#[cfg(test)]
mod tests;
