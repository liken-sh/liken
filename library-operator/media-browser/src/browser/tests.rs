// The browser through its two routes: the keyboard names a key, the bus
// delivers a press or a moment, and both reach one handler.
//
// This file holds what every group of tests under it builds from: the
// catalog they read, the store they draw from, and the bus they fold.

mod arrival;
mod art_counts;
mod audience;
mod banner;
mod biography;
mod cleared;
mod clock;
mod copies;
mod dialogue;
mod doubles;
mod faces;
mod grounds;
mod home;
mod identity;
mod keys;
mod lines;
mod live;
mod live_reader;
mod loading;
mod marks;
mod moments;
mod outline;
mod pages;
mod paging;
mod people;
mod pickup;
mod plays;
mod prefetch;
mod rail;
mod reader;
mod recommend;
mod resume;
mod search;
mod starting;
mod strip;
mod upnext;
mod volume;
mod waiting;
mod walls;

use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::Arc;
use std::sync::Mutex;
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};

use media_screen::Refused;
use media_screen::status::{Activity, Status};

use super::*;
use crate::art::{ArtCounts, Ground, Image, Shape, Shown};
use crate::catalog::copy::{Compared, Rows, Store};
use crate::catalog::dialogue::Heard;
use crate::catalog::dialogue::ask::Ask;
use crate::catalog::draw::Date;
use crate::catalog::pool::Candidate;
use crate::catalog::recommend as rows;
use crate::catalog::{
    Answer, Change, Credit, CreditSlot, Credits, Entry, Episode, FileFacts, Fold, Franchise,
    FranchiseEntry, GenreEntry, GenreSort, Got, Held, Identity, InSeries, LibraryEntry, Membership,
    MovieDetails, MovieSet, Order, Person, Place, PlayItem, Presentation, Progress, Query, Reach,
    Recommendations, Resume, Room, SeriesDetails, SeriesReach, Slot, Title, Touched, Work,
};
use crate::screens::home::Home;
use crate::screens::movie::Focus;
use crate::screens::series::Focus as SeriesFocus;
use crate::screens::wall::Wall;
use crate::views::footing::Request;
use crate::views::wall;

// The topic the operator names on a screen pod, so a test reads what the
// browser published on the topic a cluster would give it.
const PLAY_TOPIC: &str = "liken/library/players/house/den/play";

// The topic the browser keeps who is watching on, named the same way.
const AUDIENCE_TOPIC: &str = "liken/library/players/house/den/audience";

// The second the clock's own frame falls on. The minute turns on the
// wall clock, and no test may depend on it, so a case that measures a
// schedule states the second itself, past every other second it names.
const MINUTE: f64 = 600.0;

// A minute that turns after a press's motion ends and before the focus
// outline's first breath, so a case that reads which frame a resting
// browser asks for next reads the rest or the clock and not the breath.
const TURN: f64 = 2.0;

// A second after every motion a press at zero starts, and before the minute
// above turns.
const STILL: f64 = 1.0;

// The set the first movies of the fake library belong to, and how many
// of them: four, because a drawn strip of fewer holds nothing.
const SET: &str = "set:films";
const IN_SET: usize = 4;

#[derive(Default, Clone)]
struct Fake {
    movies: usize,
    changed: bool,
    // A change on the progress store that names no play, which reads every
    // progress the screen draws again.
    progressed: bool,
    // The plays the store named since the browser last asked.
    touched: Vec<Touched>,
    woken: bool,
    calls: Vec<&'static str>,
    // The newest position this source has read from the store.
    observed: crate::catalog::progress::Version,
    // The play list this source answers, and the last choice it was asked
    // to resolve.
    items: Vec<PlayItem>,
    chosen: Option<(String, Selection)>,
    // The work this source names every choice by, so a test reads the
    // identity the browser published rather than the one a catalog holds.
    identity: Identity,
    // Whether the series library holds any episode at all. A library the
    // scanner has not reached looks like that.
    empty: bool,
    // Whether the movies carry a trailer file, and whether they carry a
    // set and the art a page draws over.
    trailers: bool,
    sets: bool,
    // Whether the titles belong to franchise orders, so `franchises_of`
    // answers the three orders below.
    orders: bool,
    // Whether the movies credit anybody, so a page carries the
    // stripes a walk to a person's page starts from.
    people: bool,
    // Whether the recency queries answer anything: an airing episode, a
    // series with a back catalog, and a movie, newest first. Without it
    // the home page is the libraries strip alone.
    recent: bool,
    // Whether the pool holds candidates: two genres, the one person, and
    // the one set, so every draw takes all four and only their order is the
    // date's.
    pool: bool,
    // Whether no title carries a backdrop. A bare catalog exists because
    // the banner holds nothing without backdrops.
    bare: bool,
    // Whether the catalog answers a second source of its own, so the home
    // page reads on a thread.
    threaded: bool,
    // How many home pages this catalog read, which every clone of it
    // counts into.
    reads: Arc<AtomicUsize>,
    // How many reads of the plays the reader thread's copy ran, and the
    // lock each of them takes first, which a test holds to keep a read in
    // flight.
    plays_reads: Arc<AtomicUsize>,
    plays_gate: Arc<Mutex<()>>,
    // How many copies of the plays the browser's source refuses before it
    // takes one, as a source does when its files moved after the ask.
    refusals: usize,
    // What the audience is in the middle of, which the continue-watching
    // row reads.
    continues: Vec<Resume>,
    // Where the audience reached in one work, by the library and the id
    // that name it, and in each episode of one series. The two pages read
    // them.
    reached: HashMap<(String, String), Progress>,
    episodes_reached: Vec<Progress>,
    // How far the audience got in each series, by its library and id, as
    // the share of the one episode the fake holds of it.
    series_reached: HashMap<(String, String), f32>,
    // Whether a search finds the serials library's shows in place of the
    // films.
    finds_series: bool,
    // The first film a search finds by its plot alone, and zero where it
    // finds every one by its title.
    aside_from: usize,
    // Whether this source searches dialogue, the last text it was asked
    // for, and the answer it has ready.
    listens: bool,
    asked: Option<Ask>,
    heard: Option<Heard>,
    // Where each episode of the fake serial is in its file, by its numbers.
    // An episode not named here is the whole of its file.
    places: Vec<((i64, i64), Place)>,
    // What each title's page says about recommendations, by the title's id,
    // the presses the browser holds over it, and the names of the ones the
    // store has.
    told: HashMap<String, Recommendations>,
    held: Vec<rows::Press>,
    stored: Vec<String>,
    // The strip of what somebody recommended to the people at the screen, and
    // the rows the store changed since the browser last asked.
    recommended: Vec<Slot>,
    retold: Vec<Touched>,
    // How far a person who is away got in every title, by name.
    got: HashMap<String, Got>,
    // The totals the browser handed over, whether it said that a film runs,
    // and the counts this source has ready.
    expected: Vec<(Store, Option<Rows>)>,
    playing: bool,
    counted: Vec<(Store, Compared)>,
    // The people the last of the three progress reads named.
    watching: Vec<String>,
}

// The library the fake serial is in, and the serial's id.
const SERIALS: &str = "screening/serials";
const SERIAL: &str = "series:1";

// Two more shows of that library, beside the serial the recency rows hold,
// so a resume and a franchise order can name a show no other row draws.
const OTHER_SERIAL: &str = "series:2";
const LAST_SERIAL: &str = "series:3";

// The one person the fake library credits, and the directory their
// entry sits in.
const PLAYER: &str = "A Player";
// The player's strip heading: the name and, after the dot, the roles
// across the works the fake credits them with.
const PLAYER_STRIP: &str = "A Player · director";
const ENTRY: &str = ".contributors/A Player";

// The letter each circle of a row of viewers draws where the person has
// no face.
fn letters(viewers: &[crate::audience::Viewer]) -> Vec<&str> {
    viewers
        .iter()
        .map(|viewer| viewer.letter.as_str())
        .collect()
}

// The catalog's date this many days before today. A date is named by
// its distance from today because the released strip keeps a window of
// today, and no test may depend on the wall clock.
fn days_ago(days: i64) -> String {
    Date::from_seconds(Date::today().seconds() - days * 86_400).iso()
}

// The serial as a wall answers it. The recency queries and the genre
// query both hold it, so a genre wall counts a kind other than a movie.
fn serial() -> Slot {
    Slot {
        library: SERIALS.into(),
        kind: "series".into(),
        id: SERIAL.into(),
        title: "The Serial".into(),
        released: days_ago(14),
        art: "serial.jpg".into(),
        ..Slot::default()
    }
}

// The number at the end of a fake id. It places a movie in the library's
// one set.
fn numbered(id: &str) -> usize {
    id.rsplit(':')
        .next()
        .and_then(|tail| tail.parse().ok())
        .unwrap_or(0)
}

impl Fake {
    // What the recency queries answer, by the fold: every episode folds
    // to the serial under Titles, and the airing episode stands alone
    // under the other two.
    fn recency(&self, fold: Fold) -> Answer {
        if !self.recent {
            return Answer::default();
        }
        let episode = Slot {
            library: SERIALS.into(),
            kind: "episodes".into(),
            id: "episode:1:2".into(),
            title: "Segment 2".into(),
            released: days_ago(2),
            art: "s1e2.jpg".into(),
            duration: 2_760,
            episode: Some(InSeries {
                series: SERIAL.into(),
                name: "The Serial".into(),
                season: 1,
                episode: 2,
            }),
            ..Slot::default()
        };
        let movie = Slot::of("screening/films", "movies", self.member(1));
        Answer {
            name: String::new(),
            slots: match fold {
                Fold::Titles => vec![serial(), movie],
                _ => vec![episode, serial(), movie],
            },
        }
    }

    // The backdrop of one title's page, empty on a bare catalog.
    fn backdrop(&self, id: &str) -> String {
        match self.bare {
            true => String::new(),
            false => format!("{id}.backdrop.jpg"),
        }
    }

    fn member(&self, number: usize) -> Title {
        Title {
            id: format!("movies:{number}"),
            title: format!("Entry {number}"),
            released: "1980".into(),
            duration: 5_400,
            rating: "PG".into(),
            ..Title::default()
        }
    }
}

// One held member of an order, as the strip read answers it.
fn order_member(position: i64, library: &str, id: &str, kind: &str, title: &str) -> Entry {
    Entry {
        position,
        kind: match kind {
            "movies" => crate::catalog::franchise::MOVIE.to_string(),
            _ => crate::catalog::franchise::SERIES.to_string(),
        },
        alias: format!("{kind}:tmdb:{position}"),
        title: title.to_string(),
        held: Some(Held {
            library: library.to_string(),
            id: id.to_string(),
            kind: kind.to_string(),
            title: title.to_string(),
            released: "1980".into(),
            art: format!("{id}.jpg"),
            ..Held::default()
        }),
        ..Entry::default()
    }
}

// The three orders the fake titles belong to. The Cycle ends on the film
// after the finished one. The Saga runs from that film through the last
// serial to the film the audience is in the middle of. The Run puts a film
// after the last serial, and cuts that serial to its first season.
fn orders() -> Vec<Membership> {
    let films = "screening/films";
    let order = |id: &str, title: &str, members: Vec<Entry>| Membership {
        library: "screening/orders".to_string(),
        id: id.to_string(),
        title: title.to_string(),
        movies: members.len() as i64,
        series: 0,
        members,
    };
    vec![
        order(
            "franchise:name:the-cycle",
            "The Cycle",
            vec![
                order_member(1, films, "movies:2", "movies", "Entry 2"),
                order_member(2, films, "movies:3", "movies", "Entry 3"),
            ],
        ),
        order(
            "franchise:name:the-saga",
            "The Saga",
            vec![
                order_member(1, films, "movies:2", "movies", "Entry 2"),
                order_member(2, SERIALS, LAST_SERIAL, "series", "Last Serial"),
                order_member(3, films, "movies:1", "movies", "Entry 1"),
            ],
        ),
        order(
            "franchise:name:the-run",
            "The Run",
            vec![
                Entry {
                    runs: vec![(1, 0)],
                    ..order_member(1, SERIALS, LAST_SERIAL, "series", "Last Serial")
                },
                // The one member whose length the catalog holds, so an offer
                // of it carries the seconds it runs.
                Entry {
                    held: order_member(2, films, "movies:4", "movies", "Entry 4")
                        .held
                        .map(|held| Held {
                            duration: 5_400,
                            ..held
                        }),
                    ..order_member(2, films, "movies:4", "movies", "Entry 4")
                },
            ],
        ),
    ]
}

impl Source for Fake {
    fn expect(&mut self, store: Store, totals: Option<Rows>) {
        self.expected.push((store, totals));
    }

    fn yield_to_film(&mut self, playing: bool) {
        self.playing = playing;
    }

    fn counted(&mut self) -> Vec<(Store, Compared)> {
        std::mem::take(&mut self.counted)
    }

    fn observed_position(&self) -> crate::catalog::progress::Version {
        self.observed
    }

    // Two franchises, so the home page's franchises strip draws one with art
    // and one with none. The one with no art draws as the tile of words every
    // slot with no art draws.
    fn franchises(&mut self) -> Vec<FranchiseEntry> {
        self.calls.push("franchises");
        vec![
            FranchiseEntry {
                library: "screening/orders".into(),
                id: "franchise:name:the-cycle".into(),
                title: "The Cycle".into(),
                art: "cycle.jpg".into(),
                art_library: "screening/films".into(),
                slug: "the-cycle".into(),
                movies: 3,
                series: 1,
            },
            FranchiseEntry {
                library: "screening/orders".into(),
                id: "franchise:name:the-saga".into(),
                title: "The Saga".into(),
                art: String::new(),
                art_library: String::new(),
                slug: "the-saga".into(),
                movies: 1,
                series: 0,
            },
        ]
    }

    // The orders the fake titles belong to, cut to the ones that hold the
    // item asked for, as the catalog's own read answers them.
    fn franchises_of(&mut self, library: &str, id: &str) -> Vec<Membership> {
        if !self.orders {
            return Vec::new();
        }
        orders()
            .into_iter()
            .filter(|order| {
                order.members.iter().any(|entry| {
                    entry
                        .held
                        .as_ref()
                        .is_some_and(|held| held.library == library && held.id == id)
                })
            })
            .collect()
    }

    // The page of an order is that order, so a page and the row's own walk
    // of it read one list of members. The Saga has no page, so a strip can
    // name a franchise the catalog no longer holds.
    fn franchise(&mut self, library: &str, id: &str) -> Option<Franchise> {
        if id == "franchise:name:the-saga" {
            return None;
        }
        let order = orders().into_iter().find(|order| order.id == id)?;
        Some(Franchise {
            library: library.to_string(),
            id: id.to_string(),
            title: order.title,
            entries: order.members,
            ..Franchise::default()
        })
    }

    fn libraries(&mut self) -> Vec<LibraryEntry> {
        self.calls.push("libraries");
        vec![
            LibraryEntry {
                library: "screening/films".into(),
                kind: "movies".into(),
                items: self.movies as u64,
                art: vec!["1.jpg".into()],
            },
            LibraryEntry {
                library: SERIALS.into(),
                kind: "series".into(),
                items: 2,
                art: vec!["serial.jpg".into()],
            },
        ]
    }

    fn genres(&mut self) -> Vec<GenreEntry> {
        self.calls.push("genres");
        vec![
            GenreEntry {
                name: "Drama".into(),
                titles: 2,
                art: vec![("screening/films".into(), "1.jpg".into())],
            },
            GenreEntry {
                name: "Western".into(),
                titles: 1,
                art: vec![(SERIALS.into(), "serial.jpg".into())],
            },
        ]
    }

    fn wall(&mut self, query: &Query) -> Answer {
        self.calls.push(match query {
            Query::Recommended { .. } => "recommended",
            _ => "wall",
        });
        match query {
            Query::Library { library, .. } => {
                let kind = match library.as_str() {
                    "screening/films" => "movies",
                    _ => "series",
                };
                let count = if kind == "movies" { self.movies } else { 2 };
                Answer {
                    name: library.rsplit('/').next().unwrap_or_default().to_string(),
                    slots: (1..=count)
                        .map(|number| {
                            Slot::of(
                                library,
                                kind,
                                Title {
                                    id: format!("{kind}:{number}"),
                                    title: format!("Entry {number}"),
                                    released: "1980".into(),
                                    ..Title::default()
                                },
                            )
                        })
                        .collect(),
                }
            }
            Query::Person { path, .. } => {
                if !self.people || path != ENTRY {
                    return Answer::default();
                }
                Answer {
                    name: PLAYER.into(),
                    slots: (1..=self.movies)
                        .map(|number| Slot {
                            library: "screening/films".into(),
                            kind: "movies".into(),
                            id: format!("movies:{number}"),
                            title: format!("Entry {number}"),
                            released: "1980".into(),
                            art: format!("{number}.jpg"),
                            duration: 5_400,
                            rating: "PG".into(),
                            parts: "Director".into(),
                            ..Slot::default()
                        })
                        .collect(),
                }
            }
            Query::Set { id, .. } => match self.set("screening/films", id) {
                Some(set) => Answer {
                    name: set.title,
                    slots: set
                        .members
                        .into_iter()
                        .map(|member| Slot::of("screening/films", "movies", member))
                        .collect(),
                },
                None => Answer::default(),
            },
            Query::Franchise { library, id } => {
                crate::catalog::franchise::answer(self.franchise(library, id))
            }
            Query::Released { fold, .. } | Query::Added { fold, .. } => self.recency(*fold),
            Query::Anniversaries { .. }
            | Query::Disputed { .. }
            | Query::Subgenre { .. }
            | Query::Season { .. }
            | Query::SeasonEpisodes { .. }
            | Query::InMemoriam { .. }
            | Query::Remembered { .. } => Answer::default(),
            Query::Recommended { room } => Answer {
                name: "Recommended to you".into(),
                slots: self.recommended(room),
            },
            Query::Genre { name, .. } | Query::Studio { name, .. } => Answer {
                name: name.clone(),
                slots: (1..=self.movies)
                    .map(|number| Slot::of("screening/films", "movies", self.member(number)))
                    .chain(std::iter::once(serial()))
                    .collect(),
            },
            // The fixture matches the typed text against the film titles
            // alone. That is enough to test that a search result is a wall
            // like any other; the tests of the search itself run over the
            // sample source.
            Query::Search { .. } if self.finds_series => Answer {
                name: String::new(),
                slots: self
                    .wall(&Query::Library {
                        library: SERIALS.into(),
                        sort: Default::default(),
                    })
                    .slots,
            },
            Query::Search { text } => Answer {
                name: String::new(),
                slots: (1..=self.movies)
                    .map(|number| Slot::of("screening/films", "movies", self.member(number)))
                    .filter(|slot| slot.title.to_lowercase().contains(&text.to_lowercase()))
                    .map(|slot| Slot {
                        aside: (1..=numbered(&slot.id)).contains(&self.aside_from),
                        ..slot
                    })
                    .collect(),
            },
        }
    }

    fn pool(&mut self, _today: crate::catalog::draw::Date) -> Vec<Candidate> {
        self.calls.push("pool");
        self.reads.fetch_add(1, Ordering::SeqCst);
        if !self.pool {
            return Vec::new();
        }
        vec![
            Candidate {
                query: Query::Genre {
                    name: "Western".into(),
                    order: Order::Released,
                    sort: GenreSort::default(),
                },
                name: "Western".into(),
                weight: 200,
            },
            Candidate {
                query: Query::Genre {
                    name: "Drama".into(),
                    order: Order::Released,
                    sort: GenreSort::default(),
                },
                name: "Drama".into(),
                weight: 40,
            },
            Candidate {
                query: Query::Person {
                    library: "screening/films".into(),
                    path: ENTRY.into(),
                },
                name: PLAYER.into(),
                weight: 4,
            },
            Candidate {
                query: Query::Set {
                    library: "screening/films".into(),
                    id: SET.into(),
                },
                name: "The Entries".into(),
                weight: 3,
            },
        ]
    }

    fn series(&mut self, _library: &str, id: &str) -> Option<SeriesDetails> {
        self.calls.push("series");
        if !id.starts_with("series:") {
            return None;
        }
        Some(SeriesDetails {
            title: "The Serial".into(),
            released: "1980".into(),
            rating: "TV-14".into(),
            genres: vec!["Adventure".into(), "Mystery".into()],
            plot: "A plot.".into(),
            ratings: vec![("imdb".into(), 8.1), ("themoviedb".into(), 7.0)],
            seasons: 2,
            backdrop: self.backdrop(id),
            ..SeriesDetails::default()
        })
    }

    fn episodes(&mut self, _library: &str, _series: &str) -> Vec<Episode> {
        self.calls.push("episodes");
        if self.empty {
            return Vec::new();
        }
        (1..=2)
            .flat_map(|season| {
                (1..=4).map(move |episode| Episode {
                    id: format!("episode:{season}:{episode}"),
                    season,
                    episode,
                    title: format!("Segment {episode}"),
                    released: format!("{}", 1979 + season),
                    duration: 2_760,
                    plot: format!("The plot of S{season} E{episode}."),
                    art: format!("s{season}e{episode}.jpg"),
                    added: 0,
                })
            })
            .collect()
    }

    fn movie(&mut self, _library: &str, id: &str) -> Option<MovieDetails> {
        self.calls.push("movie");
        let number = numbered(id);
        if !id.starts_with("movies:") || number == 0 || number > self.movies {
            return None;
        }
        Some(MovieDetails {
            title: format!("Entry {number}"),
            released: "1980".into(),
            duration: 5_400,
            rating: "PG".into(),
            genres: vec!["Drama".into(), "Western".into()],
            plot: "A plot.".into(),
            ratings: vec![("imdb".into(), 6.5), ("tomatometerallcritics".into(), 83.0)],
            cast: vec![Credit {
                name: "A Player".into(),
                role: "The Part".into(),
            }],
            set_id: if self.sets && number <= IN_SET {
                SET.into()
            } else {
                String::new()
            },
            backdrop: self.backdrop(id),
            trailer: if self.trailers {
                format!("{id}.trailer.mkv")
            } else {
                String::new()
            },
            ..MovieDetails::default()
        })
    }

    fn set(&mut self, _library: &str, id: &str) -> Option<MovieSet> {
        self.calls.push("set");
        if id != SET {
            return None;
        }
        Some(MovieSet {
            title: "The Entries".into(),
            members: (1..=IN_SET.min(self.movies))
                .map(|number| self.member(number))
                .collect(),
        })
    }

    fn play(&mut self, library: &str, selection: &Selection) -> Vec<PlayItem> {
        self.calls.push("play");
        self.chosen = Some((library.to_string(), selection.clone()));
        self.items.clone()
    }

    fn place(&mut self, _library: &str, _series: &str, numbers: (i64, i64)) -> Place {
        self.places
            .iter()
            .find(|(at, _)| *at == numbers)
            .map_or(Place::whole(numbers), |(_, place)| *place)
    }

    fn identity(&mut self, _library: &str, _selection: &Selection) -> Identity {
        self.identity.clone()
    }

    fn continue_watching(&mut self, people: &[String]) -> Vec<Resume> {
        self.calls.push("continue_watching");
        self.watching = people.to_vec();
        self.continues.clone()
    }

    // The reach of every film, out of the same rows the work read answers
    // from, so one fixture field feeds a page and a wall alike. Every person
    // of the audience reached the row's share.
    fn film_reach(&mut self, people: &[String]) -> HashMap<Work, Reach> {
        self.watching = people.to_vec();
        let audience = match people.is_empty() {
            true => vec![String::new()],
            false => people.to_vec(),
        };
        self.reached
            .iter()
            .map(|(work, progress)| {
                let share = progress.played().fraction();
                let people = audience.iter().map(|name| (name.clone(), share)).collect();
                (
                    work.clone(),
                    Reach {
                        people,
                        ..Reach::default()
                    },
                )
            })
            .collect()
    }

    // The reach of every series the fixture names: every person of the
    // audience reached the series' share of its one held episode.
    fn series_reach(&mut self, people: &[String]) -> crate::catalog::SeriesReaches {
        self.calls.push("series_reach");
        self.watching = people.to_vec();
        let audience = match people.is_empty() {
            true => vec![String::new()],
            false => people.to_vec(),
        };
        self.series_reached
            .iter()
            .map(|(work, share)| {
                let people = audience
                    .iter()
                    .map(|name| (name.clone(), [((1, 1), *share)].into()))
                    .collect();
                let held = [(1, 1)].into();
                (work.clone(), SeriesReach { people, held })
            })
            .collect::<HashMap<Work, SeriesReach>>()
            .into()
    }

    fn episode_progress(
        &mut self,
        _library: &str,
        _series: &str,
        people: &[String],
    ) -> Vec<Progress> {
        self.calls.push("episode_progress");
        self.watching = people.to_vec();
        self.episodes_reached.clone()
    }

    // The plays of one work: the rows the continue-watching read answers,
    // the play of the work the `reached` map holds, and the episode rows of a
    // series. The last two are always the audience's own.
    fn plays_of(&mut self, library: &str, id: &str, people: &[String]) -> Vec<Resume> {
        self.calls.push("plays_of");
        self.watching = people.to_vec();
        let mut plays: Vec<Resume> = self
            .continues
            .iter()
            .filter(|play| play.library == library && play.id == id)
            .cloned()
            .collect();
        plays.extend(
            self.reached
                .get(&(library.to_string(), id.to_string()))
                .map(|progress| Resume {
                    library: library.to_string(),
                    kind: "movie".into(),
                    id: id.to_string(),
                    progress: progress.clone(),
                    exact: true,
                    ..Resume::default()
                }),
        );
        plays.extend(self.episodes_reached.iter().map(|progress| Resume {
            library: library.to_string(),
            kind: "series".into(),
            id: id.to_string(),
            progress: progress.clone(),
            exact: true,
            ..Resume::default()
        }));
        plays
    }

    fn credits(&mut self, _library: &str, _id: &str) -> Credits {
        self.calls.push("credits");
        if !self.people {
            return Credits::default();
        }
        Credits {
            directors: vec![CreditSlot {
                name: PLAYER.into(),
                role: String::new(),
                contributor: ENTRY.into(),
                headshot: true,
            }],
            ..Credits::default()
        }
    }

    fn person(&mut self, library: &str, path: &str) -> Option<Person> {
        self.calls.push("person");
        if !self.people || path != ENTRY {
            return None;
        }
        Some(Person {
            library: library.to_string(),
            path: path.to_string(),
            name: PLAYER.into(),
            headshot: true,
            headshot_library: library.to_string(),
            headshot_path: path.to_string(),
            biography: true,
            biography_library: library.to_string(),
            biography_path: path.to_string(),
            ..Person::default()
        })
    }

    fn files(&mut self, _library: &str, _item: &str) -> Vec<FileFacts> {
        Vec::new()
    }

    fn listen(&mut self, ask: Option<Ask>) -> bool {
        self.asked = ask;
        self.listens
    }

    fn heard(&mut self) -> Option<Heard> {
        self.heard.take()
    }

    fn changed(&mut self) -> Change {
        match std::mem::take(&mut self.changed) {
            true => Change::Catalog,
            false => Change::of(false, std::mem::take(&mut self.progressed)),
        }
    }

    fn touched(&mut self) -> Vec<Touched> {
        std::mem::take(&mut self.touched)
    }

    fn recommended(&mut self, room: &Room) -> Vec<Slot> {
        match room.here.is_empty() {
            true => Vec::new(),
            false => self.recommended.clone(),
        }
    }

    fn recommendations(&mut self, library: &str, id: &str, room: &Room) -> Recommendations {
        let stored = self.told.get(id).cloned().unwrap_or_default();
        rows::over(stored, &self.held, library, id, room)
    }

    fn got(&mut self, _library: &str, _id: &str, people: &[String]) -> Vec<(String, Got)> {
        people
            .iter()
            .map(|name| {
                (
                    name.clone(),
                    self.got.get(name).copied().unwrap_or_default(),
                )
            })
            .collect()
    }

    fn recommendations_touched(&mut self) -> Vec<Touched> {
        std::mem::take(&mut self.retold)
    }

    fn hold(&mut self, presses: &[rows::Press]) {
        self.held = presses.to_vec();
    }

    fn recorded(&mut self, press: &rows::Press) -> bool {
        self.stored.contains(&press.name)
    }

    // The fake keeps no plays of its own, so the copy is empty, and the
    // frame thread's reads answer from the fixture's fields once it is
    // adopted.
    fn versions(&mut self) -> Option<crate::catalog::local::Versions> {
        Some((0, 0))
    }

    fn read_plays(&mut self, people: &[String]) -> Option<crate::catalog::local::Kept> {
        let _held = self
            .plays_gate
            .lock()
            .expect("no test panics with the gate");
        self.plays_reads.fetch_add(1, Ordering::SeqCst);
        Some(crate::catalog::local::Kept::new(people, (0, 0), Vec::new()))
    }

    fn adopt_plays(
        &mut self,
        _plays: crate::catalog::local::Kept,
        _at: crate::catalog::local::Versions,
    ) -> bool {
        self.calls.push("adopt_plays");
        if self.refusals > 0 {
            self.refusals -= 1;
            return false;
        }
        true
    }

    fn wake_by(&mut self, _wake: Waker) {
        self.woken = true;
    }

    fn reader(&mut self) -> Option<Box<dyn Source + Send>> {
        self.threaded
            .then(|| Box::new(self.clone()) as Box<dyn Source + Send>)
    }
}

#[derive(Default)]
struct NoArt {
    delivers: bool,
    counts: ArtCounts,
    cache_bytes: Option<usize>,
    // Every ask the views and the prefetch made: the library, the art,
    // and the size they asked at.
    asked: Vec<(String, String, u32, u32)>,
    // The grounds among them, and what this store answers for one.
    grounds: Vec<Request>,
    ground: Option<Shown<Ground>>,
    // The grounds asked for ahead of their page, and how often the store was
    // told to forget what waits.
    ahead: Vec<String>,
    cleared: usize,
    // What this store answers for a logo.
    logo: Option<Shown>,
    // The root of every library's volume.
    volume: Option<PathBuf>,
}

impl Art for NoArt {
    fn covered(&mut self, library: &str, art: &str, width: u32, height: u32) -> Option<Image> {
        self.asked
            .push((library.to_string(), art.to_string(), width, height));
        None
    }

    fn fitted(&mut self, library: &str, art: &str, width: u32, height: u32) -> Shown {
        self.asked
            .push((library.to_string(), art.to_string(), width, height));
        self.logo.clone().unwrap_or(Shown::Missing)
    }

    fn ground(
        &mut self,
        library: &str,
        art: &str,
        width: u32,
        height: u32,
        shape: Shape,
    ) -> Shown<Ground> {
        self.asked
            .push((library.to_string(), art.to_string(), width, height));
        self.grounds.push(Request {
            library: library.to_string(),
            art: art.to_string(),
            shape,
            size: (width, height),
        });
        self.ground.clone().unwrap_or(Shown::Missing)
    }

    fn ahead(&mut self, library: &str, art: &str, width: u32, height: u32, shape: Shape) {
        self.ahead.push(art.to_string());
        let _ = self.ground(library, art, width, height, shape);
    }

    fn clear(&mut self) {
        self.cleared += 1;
    }

    fn delivered(&mut self) -> bool {
        std::mem::take(&mut self.delivers)
    }

    fn counts(&self) -> ArtCounts {
        self.counts
    }

    fn cache_bytes(&self) -> Option<usize> {
        self.cache_bytes
    }

    fn file(&self, _library: &str, path: &str) -> Option<PathBuf> {
        Some(self.volume.as_ref()?.join(path))
    }
}

fn browser(movies: usize) -> Browser<Fake, NoArt> {
    Browser::new(
        Fake {
            movies,
            ..Fake::default()
        },
        NoArt::default(),
    )
}

// The home page the browser is showing.
fn showing_home(browser: &Browser<Fake, NoArt>) -> &Home {
    match browser.top() {
        screens::Screen::Home(home) => home,
        _ => panic!("the browser is not showing the home page"),
    }
}

// The franchise page the browser is showing, so a test reads the screen a
// press on the franchises strip opened.
fn showing_franchise(browser: &Browser<Fake, NoArt>) -> &crate::screens::franchise::Franchise {
    match browser.top() {
        screens::Screen::Franchise(page) => page,
        _ => panic!("the browser is not showing a franchise page"),
    }
}

// The wall the browser is showing, so a test reads the screen it is on.
fn showing_wall(browser: &Browser<Fake, NoArt>) -> &Wall {
    match browser.top() {
        screens::Screen::Wall(wall) => wall,
        _ => panic!("the browser is not showing a wall"),
    }
}

// One strip of the home page by its row index, which a test reads a
// strip's focus through.
fn strip_at(browser: &Browser<Fake, NoArt>, index: usize) -> &crate::screens::home::Strip {
    showing_home(browser).blocks[index]
        .strip()
        .expect("the row is a strip")
}

// The movie page the browser is showing.
fn showing_page(browser: &Browser<Fake, NoArt>) -> &screens::movie::Movie {
    match browser.top() {
        screens::Screen::Movie(page) => page,
        _ => panic!("the browser is not showing a page"),
    }
}

// The person's page the browser is showing.
fn showing_person(browser: &Browser<Fake, NoArt>) -> &screens::person::Person {
    match browser.top() {
        screens::Screen::Person(page) => page,
        _ => panic!("the browser is not showing a person's page"),
    }
}

// The series page the browser is showing.
fn showing_series(browser: &Browser<Fake, NoArt>) -> &screens::series::Series {
    match browser.top() {
        screens::Screen::Series(page) => page,
        _ => panic!("the browser is not showing a series page"),
    }
}
// A browser on a wall with sets, after the frame the first press asked
// for, so a test starts at the beginning of a rest.
fn resting(movies: usize) -> Browser<Fake, NoArt> {
    let mut browser = browser(movies);
    browser.source.sets = true;
    browser.tick(0.0);
    browser.key("enter");
    browser
}
// What the browser said an outage does to a message.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Kept {
    // Not at all: it matters only now.
    No,
    // The last one of its topic.
    Last,
    // Each one, until the broker has it.
    Each,
}

// One message the browser published, as a test reads it back.
type Published = (String, Vec<u8>, Kept);

// The bus a test folds through: the moments the crate would deliver, and
// the requests the browser publishes, with no socket under either.
#[derive(Debug, Default, Clone)]
struct FakeBus {
    inbound: Arc<Mutex<Vec<Moment>>>,
    sleeps: Arc<AtomicUsize>,
    woken: Arc<AtomicUsize>,
    published: Arc<Mutex<Vec<Published>>>,
    offline: Arc<AtomicBool>,
}

impl FakeBus {
    fn publish(&self, topic: &str, payload: Vec<u8>, kept: Kept) {
        self.published
            .lock()
            .expect("no test panics with the lock")
            .push((topic.to_string(), payload, kept));
    }
}

impl Bus for FakeBus {
    fn drain(&self) -> Vec<Moment> {
        std::mem::take(&mut self.inbound.lock().expect("no test panics with the lock"))
    }

    fn sleep(&self) {
        self.sleeps.fetch_add(1, Ordering::SeqCst);
    }

    fn event(&self, topic: &str, payload: Vec<u8>) -> Result<(), Refused> {
        if self.offline.load(Ordering::SeqCst) {
            return Err(Refused::Offline);
        }
        self.publish(topic, payload, Kept::No);
        Ok(())
    }

    fn state(&self, topic: &str, payload: Vec<u8>) {
        self.publish(topic, payload, Kept::Last);
    }

    fn record(&self, topic: &str, payload: Vec<u8>) {
        self.publish(topic, payload, Kept::Each);
    }

    fn wake_on_delivery(&self, _wake: Waker) {
        self.woken.fetch_add(1, Ordering::SeqCst);
    }
}

// One status of the unit, with the activity a case names and the rest of
// the fields at rest. The status is the whole word the browser has on
// whether a film covers its surface, so a case that plays or ends a film
// states it here.
fn status(activity: Activity) -> Moment {
    Moment::Status(Status {
        activity,
        ..Status::default()
    })
}

fn on_bus(movies: usize, moments: Vec<Moment>) -> (Browser<Fake, NoArt>, FakeBus) {
    let bus = FakeBus::default();
    *bus.inbound.lock().expect("no test panics with the lock") = moments;
    (
        browser(movies).with_bus(
            Some(Box::new(bus.clone())),
            PLAY_TOPIC.into(),
            AUDIENCE_TOPIC.into(),
        ),
        bus.clone(),
    )
}

// The play requests the browser published, in order. The room travels
// on a topic of its own, so a case that reads a request reads these
// alone. A request is an event and is never retained.
fn requests(bus: &FakeBus) -> Vec<Vec<u8>> {
    bus.published
        .lock()
        .expect("no test panics with the lock")
        .iter()
        .filter(|(topic, _, _)| topic == PLAY_TOPIC)
        .map(|(_, payload, kept)| {
            assert_eq!(*kept, Kept::No, "a request is an event");
            payload.clone()
        })
        .collect()
}

// Whether the browser asked for no play at all.
fn published_nothing(bus: &FakeBus) -> bool {
    requests(bus).is_empty()
}
// One resolved item, so a test reads what the browser published rather
// than what a catalog would have answered.
fn one_item() -> PlayItem {
    PlayItem {
        path: "Some Film (1999)/Some Film (1999).mkv".into(),
        slug: "some-film-1999".into(),
        start: Some(0),
        presentation: Presentation {
            kind: "video".into(),
            hint: "movie".into(),
            title: "Some Film".into(),
            year: 1999,
            ..Presentation::default()
        },
    }
}

// The browser on a bus, with the play list its source answers.
fn playing(items: Vec<PlayItem>) -> (Browser<Fake, NoArt>, FakeBus) {
    let (mut browser, bus) = on_bus(3, Vec::new());
    browser.source.items = items;
    (browser, bus)
}

// Play the episode whose still holds focus: select on a still opens the
// episode's row, and select on its first button plays it.
fn play_episode(browser: &mut Browser<Fake, NoArt>) {
    browser.key("enter");
    browser.key("enter");
}

// The one request the browser published, decoded.
fn published(bus: &FakeBus) -> serde_json::Value {
    let requests = requests(bus);
    assert_eq!(requests.len(), 1);
    serde_json::from_slice(&requests[0]).expect("the request is JSON")
}
