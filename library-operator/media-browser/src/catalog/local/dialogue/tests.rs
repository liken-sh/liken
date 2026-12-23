// Dialogue search over a fixture replica and a library root of real text
// files: what a pass indexes, what it leaves for later, and what a source
// answers to the text a person types.

use std::fs;
use std::sync::{Condvar, Mutex};
use std::time::{Duration, SystemTime};

use rusqlite::Connection;
use tempfile::TempDir;

use super::keep::{Pass, pass};
use super::*;
use crate::catalog::dialogue::How;
use crate::catalog::dialogue::index::{Index, Reader};
use crate::catalog::local::LocalCatalog;
use crate::catalog::local::clock::Monotonic;
use crate::catalog::{Slot, Source};

const FEATURES: &str = "screening/features";
const SERIALS: &str = "screening/serials";
const SCHEMA: &str = concat!(
    env!("CARGO_MANIFEST_DIR"),
    "/../corrosion/schema/catalog.sql"
);

// The second every fixture's text file was written at.
const WRITTEN: i64 = 1_000_000;

// One screen's files: the replica, a library root, and a place for the
// index.
struct Screen {
    dir: TempDir,
}

impl Screen {
    fn new() -> Self {
        let screen = Self {
            dir: TempDir::new().unwrap(),
        };
        fs::create_dir(screen.root()).unwrap();
        screen
            .catalog()
            .execute_batch(&fs::read_to_string(SCHEMA).unwrap())
            .unwrap();
        screen
    }

    fn root(&self) -> PathBuf {
        self.dir.path().join("library")
    }

    fn catalog(&self) -> Connection {
        Connection::open(self.dir.path().join("catalog.db")).unwrap()
    }

    fn files(&self) -> Files {
        self.files_with(0)
    }

    fn files_with(&self, reserve: u64) -> Files {
        Files {
            database: self.dir.path().join("catalog.db"),
            dialogue: self.dialogue(reserve),
            short: AtomicBool::new(false),
            torn: AtomicBool::new(false),
        }
    }

    fn dialogue(&self, reserve: u64) -> Dialogue {
        Dialogue {
            index: self.dir.path().join("dialogue.db"),
            roots: [FEATURES, SERIALS]
                .map(|library| (library.to_string(), self.root()))
                .to_vec(),
            languages: vec!["fra".into()],
            reserve,
        }
    }

    // A film whose text file is there.
    fn film(&self, number: i64, rating: f64, line: &str) {
        self.film_named(number, rating);
        self.text(&format!("film-{number}"), line, WRITTEN);
    }

    // A film the catalog names a text file for.
    fn film_named(&self, number: i64, rating: f64) {
        let (id, base) = (format!("movie:{number}"), format!("film-{number}"));
        self.catalog()
            .execute(
                "INSERT INTO movies (library, id, title, released, art, rating) \
                 VALUES (?, ?, ?, '1931-01-01', ?, ?)",
                (
                    FEATURES,
                    &id,
                    format!("Film {number}"),
                    format!("{base}.jpg"),
                    rating,
                ),
            )
            .unwrap();
        self.video(FEATURES, &base, &[&id]);
    }

    // The episodes of one file, in their order.
    fn episodes(&self, series: i64, file: &str, numbers: &[i64], line: &str) {
        let series = format!("series:{series}");
        self.catalog()
            .execute(
                "INSERT OR IGNORE INTO series (library, id, title, art) VALUES (?, ?, 'The Serial', 'p.jpg')",
                (SERIALS, &series),
            )
            .unwrap();
        let ids: Vec<String> = numbers.iter().map(|n| format!("{series}:{n}")).collect();
        for (id, number) in ids.iter().zip(numbers) {
            self.catalog()
                .execute(
                    "INSERT INTO episodes (library, id, title, series, season, episode, art) \
                     VALUES (?, ?, ?, ?, 1, ?, 'still.jpg')",
                    (SERIALS, id, format!("Part {number}"), &series, number),
                )
                .unwrap();
        }
        let ids: Vec<&str> = ids.iter().map(String::as_str).collect();
        self.video(SERIALS, file, &ids);
        self.text(file, line, WRITTEN);
    }

    fn video(&self, library: &str, base: &str, items: &[&str]) {
        let catalog = self.catalog();
        let path = format!("{base}.mkv");
        catalog
            .execute(
                "INSERT INTO files (library, path, type, role, trickplay, duration_ms) \
                 VALUES (?, ?, 'video', 'primary', ?, 2400000)",
                (library, &path, format!("{base}.trickplay")),
            )
            .unwrap();
        for (part, item) in items.iter().enumerate() {
            catalog
                .execute(
                    "INSERT INTO file_items (library, path, item, part, parts) VALUES (?, ?, ?, ?, ?)",
                    (library, &path, item, part as i64 + 1, items.len() as i64),
                )
                .unwrap();
        }
        catalog
            .execute(
                "INSERT INTO dialogue (library, path, language, text, source, modified) \
                 VALUES (?, ?, 'en', ?, 'sidecar', ?)",
                (library, &path, format!("{base}.srt"), WRITTEN),
            )
            .unwrap();
    }

    // One more text of a video, in another language.
    fn text_in(&self, base: &str, language: &str, line: &str) {
        let text = format!("{base}.{language}");
        self.catalog()
            .execute(
                "INSERT INTO dialogue (library, path, language, text, source, modified) \
                 VALUES (?, ?, ?, ?, 'sidecar', ?)",
                (
                    FEATURES,
                    format!("{base}.mkv"),
                    language,
                    format!("{text}.srt"),
                    WRITTEN,
                ),
            )
            .unwrap();
        self.text(&text, line, WRITTEN);
    }

    // A text file with one line, 30 minutes in.
    fn text(&self, base: &str, line: &str, written: i64) {
        let path = self.root().join(format!("{base}.srt"));
        fs::write(&path, format!("1\n00:30:05,000 --> 00:30:07,000\n{line}\n")).unwrap();
        let at = SystemTime::UNIX_EPOCH + Duration::from_secs(written as u64);
        fs::File::open(&path).unwrap().set_modified(at).unwrap();
    }

    fn indexed(&self) -> usize {
        let index = Index::open(&self.dialogue(0).index).unwrap();
        index.held().unwrap().len()
    }

    // The whole answer to one text, as the source's own threads give it.
    fn answer(&self, text: &str, named: &[(&str, &str)]) -> Heard {
        let window = Arc::new(Shared::default());
        let bell = Arc::new((Mutex::new(0), Condvar::new()));
        let rung = bell.clone();
        *window.wake.lock().unwrap() = Some(Arc::new(move || {
            *rung.0.lock().unwrap() += 1;
            rung.1.notify_all();
        }));
        let asks = Arc::new(answer::Asks::new(window));
        let changes = Arc::new(Shared::default());
        answer::follow(Arc::new(self.files()), asks.clone(), changes, Monotonic);
        asks.ask(Some(Ask {
            text: text.into(),
            named: named
                .iter()
                .map(|(library, id)| (library.to_string(), id.to_string()))
                .collect(),
        }));
        let mut rings = bell.0.lock().unwrap();
        loop {
            if let Some(heard) = asks.heard()
                && !heard.more
            {
                asks.halt();
                return heard;
            }
            let (held, late) = bell.1.wait_timeout(rings, Duration::from_secs(5)).unwrap();
            assert!(!late.timed_out(), "no answer to {text}");
            rings = held;
        }
    }
}

fn ids(heard: &Heard) -> Vec<&str> {
    heard.lines.iter().map(|slot| slot.id.as_str()).collect()
}

fn said(slot: &Slot) -> &crate::catalog::dialogue::Said {
    slot.said.as_deref().unwrap()
}

fn passed(screen: &Screen) -> Pass {
    pass(&screen.files(), &Shared::default()).unwrap()
}

#[test]
fn a_line_answers_with_its_film_its_time_and_its_frame() {
    let screen = Screen::new();
    screen.film(1, 7.0, "Bring the lantern down to the boat!");
    assert_eq!(passed(&screen), Pass::Done);

    let heard = screen.answer("bring the lantern", &[]);
    assert_eq!(heard.how, How::Exact);
    let slot = &heard.lines[0];
    assert_eq!(
        (slot.kind.as_str(), slot.title.as_str()),
        ("movies", "Film 1")
    );
    assert_eq!(slot.art, "film-1.jpg");
    assert_eq!(said(slot).at, 1_805);
    let frame = said(slot).frame.as_ref().unwrap();
    assert_eq!(
        (frame.trickplay.as_str(), frame.second),
        ("film-1.trickplay", 1_805)
    );
    assert_eq!(
        said(slot).quote.cut(|_| true),
        "\u{201c}Bring the lantern down to the boat!\u{201d}"
    );
}

#[test]
fn films_stand_before_episodes_and_the_better_rated_first() {
    let screen = Screen::new();
    screen.episodes(1, "s1e1", &[1], "Bring the lantern.");
    screen.film(1, 5.0, "Bring the lantern.");
    screen.film(2, 8.0, "Bring the lantern.");
    passed(&screen);
    assert_eq!(
        ids(&screen.answer("bring the lantern", &[])),
        ["movie:2", "movie:1", "series:1:1"]
    );
}

#[test]
fn a_series_takes_two_cards_and_a_work_on_the_wall_by_name_takes_none() {
    let screen = Screen::new();
    for number in 1..=4 {
        screen.episodes(1, &format!("a{number}"), &[number], "Bring the lantern.");
    }
    screen.episodes(2, "b1", &[1], "Bring the lantern.");
    screen.film(1, 5.0, "Bring the lantern.");
    passed(&screen);

    let heard = screen.answer("bring the lantern", &[]);
    assert_eq!(heard.lines.len(), 4);
    let named = [(FEATURES, "movie:1"), (SERIALS, "series:1")];
    assert_eq!(
        ids(&screen.answer("bring the lantern", &named)),
        ["series:2:1"]
    );
}

// A video with a text in each of several languages is one card, with the
// text that meets the words best.
#[test]
fn a_video_of_several_texts_is_shown_once_with_its_best_line() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern to the boat.");
    screen.text_in("film-1", "sv", "Bring lyktan to the lantern boat.");
    screen.text_in("film-1", "fr", "Apporte la lanterne au bateau.");
    passed(&screen);
    for (text, quote) in [
        (
            "bring the lantern",
            "\u{201c}Bring the lantern to the boat.\u{201d}",
        ),
        (
            "apporte la lanterne",
            "\u{201c}Apporte la lanterne au bateau.\u{201d}",
        ),
    ] {
        let heard = screen.answer(text, &[]);
        assert_eq!(ids(&heard), ["movie:1"], "{text}");
        assert_eq!(said(&heard.lines[0]).quote.cut(|_| true), quote);
    }
}

// The screen prefers French, and the film speaks Danish first.
#[test]
fn of_two_texts_that_tie_the_screens_language_wins_and_then_the_videos() {
    let quoted = |screen: &Screen| {
        let heard = screen.answer("taxi taxi stop", &[]);
        assert_eq!(heard.lines.len(), 1);
        said(&heard.lines[0]).quote.cut(|_| true)
    };
    let cases = [(["da", "fr", "sv"], "fr"), (["sv", "da", "no"], "da")];
    for (languages, chosen) in cases {
        let screen = Screen::new();
        screen.film(1, 5.0, "Nothing is said here.");
        screen
            .catalog()
            .execute(
                "INSERT INTO streams (library, path, ordinal, kind, language) \
                 VALUES (?, 'film-1.mkv', 1, 'audio', 'dan')",
                (FEATURES,),
            )
            .unwrap();
        for language in languages {
            screen.text_in("film-1", language, &format!("Taxi, taxi, stop! {language}"));
        }
        passed(&screen);
        assert!(quoted(&screen).contains(chosen), "{chosen}");
    }
}

#[test]
fn a_line_in_a_file_of_two_episodes_answers_with_the_one_that_says_it() {
    let screen = Screen::new();
    // The file runs 40 minutes, so 30:05 is 10:05 of the second episode.
    screen.episodes(1, "s1e1-e2", &[1, 2], "Bring the lantern.");
    passed(&screen);
    let heard = screen.answer("bring the lantern", &[]);
    assert_eq!(ids(&heard), ["series:1:2"]);
    assert_eq!(said(&heard.lines[0]).at, 605);
    assert_eq!(said(&heard.lines[0]).frame.as_ref().unwrap().second, 1_805);
}

#[test]
fn a_misremembered_line_is_found_loosely_with_the_closest_first() {
    let screen = Screen::new();
    screen.film(1, 9.0, "Take a lantern up to the house and wait.");
    screen.film(2, 5.0, "Bring the lantern down to the boat.");
    passed(&screen);
    let heard = screen.answer("bring a lantern down to the boat", &[]);
    assert_eq!(heard.how, How::Loose);
    assert_eq!(ids(&heard)[0], "movie:2");
}

// The third film is one word off, which is a hit only where nothing better
// is.
#[test]
fn a_near_miss_is_no_hit_beside_a_line_that_holds_every_word() {
    let screen = Screen::new();
    screen.film(1, 5.0, "You can't carry the lantern.");
    screen.film(2, 6.0, "The lantern. You can't carry it.");
    screen.film(3, 9.0, "You can't even carry the ladder.");
    passed(&screen);
    let heard = screen.answer("you cant carry the lantern", &[]);
    assert_eq!(heard.how, How::Exact);
    assert_eq!(ids(&heard), ["movie:1", "movie:2"]);

    let heard = screen.answer("you cant carry the kettle", &[]);
    assert_eq!(heard.how, How::Loose);
    assert_eq!(heard.lines.len(), 3);
}

#[test]
fn a_line_that_many_videos_say_is_common_and_fills_one_wall() {
    let screen = Screen::new();
    for number in 1..=30 {
        screen.film(number, 5.0, "I love you.");
    }
    passed(&screen);
    let heard = screen.answer("i love you", &[]);
    assert_eq!(heard.how, How::Common);
    assert_eq!(heard.lines.len(), titles::CARDS);
}

#[test]
fn a_text_that_nothing_says_answers_with_no_lines() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    passed(&screen);
    assert!(screen.answer("somewhere quite else", &[]).lines.is_empty());
}

#[test]
fn a_file_that_is_missing_stays_pending_and_is_read_once_it_is_there() {
    let screen = Screen::new();
    screen.film_named(1, 5.0);
    assert_eq!(passed(&screen), Pass::Pending);
    assert_eq!(screen.indexed(), 0);

    screen.text("film-1", "Bring the lantern.", WRITTEN);
    assert_eq!(passed(&screen), Pass::Done);
    assert_eq!(ids(&screen.answer("bring the lantern", &[])), ["movie:1"]);
}

#[test]
fn a_file_older_than_its_row_answers_and_stays_pending() {
    let screen = Screen::new();
    screen.film_named(1, 5.0);
    // The volume still answers with the bytes the row replaced.
    screen.text("film-1", "Bring the rope.", WRITTEN - 60);
    assert_eq!(passed(&screen), Pass::Pending);
    assert_eq!(ids(&screen.answer("bring the rope", &[])), ["movie:1"]);
    assert_eq!(passed(&screen), Pass::Pending);

    screen.text("film-1", "Bring the lantern.", WRITTEN);
    assert_eq!(passed(&screen), Pass::Done);
    assert!(screen.answer("bring the rope", &[]).lines.is_empty());
    assert_eq!(ids(&screen.answer("bring the lantern", &[])), ["movie:1"]);
}

#[test]
fn a_row_that_left_the_catalog_leaves_the_index() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    passed(&screen);
    screen
        .catalog()
        .execute("DELETE FROM dialogue", ())
        .unwrap();
    assert_eq!(passed(&screen), Pass::Done);
    assert_eq!(screen.indexed(), 0);
}

#[test]
fn a_catalog_with_no_dialogue_table_leaves_the_index_as_it_is() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    passed(&screen);
    screen.catalog().execute("DROP TABLE dialogue", ()).unwrap();
    assert!(pass(&screen.files(), &Shared::default()).is_err());
    assert_eq!(screen.indexed(), 1);
}

#[test]
fn a_volume_below_the_reserve_takes_no_index_and_a_search_reads_titles_only() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    let files = screen.files_with(u64::MAX);
    assert_eq!(pass(&files, &Shared::default()).unwrap(), Pass::Pending);
    assert!(files.short.load(Ordering::Acquire));
    assert!(!files.dialogue.index.exists());
    assert!(screen.answer("bring the lantern", &[]).lines.is_empty());
}

#[test]
fn an_index_a_read_found_damaged_is_built_again() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    passed(&screen);
    let files = screen.files();
    let index = &files.dialogue.index;
    // The first page stays whole, so only a read of the words finds the
    // damage.
    let mut bytes = fs::read(index).unwrap();
    bytes[4_096..].fill(0x5a);
    fs::write(index, bytes).unwrap();
    assert!(Reader::open(index).is_ok());

    let changes = Shared::default();
    files.damaged(&changes);
    assert_eq!(*changes.revision.lock().unwrap(), 1);
    assert_eq!(pass(&files, &changes).unwrap(), Pass::Done);
    assert_eq!(ids(&screen.answer("bring the lantern", &[])), ["movie:1"]);
}

#[test]
fn a_row_of_an_unknown_library_is_no_work_to_wait_for() {
    let screen = Screen::new();
    screen
        .catalog()
        .execute(
            "INSERT INTO dialogue (library, path, text) VALUES ('screening/other', 'a.mkv', 'a.srt')",
            (),
        )
        .unwrap();
    assert_eq!(passed(&screen), Pass::Done);
}

// The whole source: a video whose row lands while the browser runs is
// found without a restart.
#[test]
fn a_source_indexes_on_a_thread_of_its_own_and_answers_through_the_waker() {
    let screen = Screen::new();
    screen.film(1, 5.0, "Bring the lantern.");
    let (sender, woken) = std::sync::mpsc::channel();
    let mut source = LocalCatalog::new(screen.dir.path().join("catalog.db"), "http://127.0.0.1:1")
        .with_dialogue(screen.dialogue(0), "http://127.0.0.1:1");
    source.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));
    let ask = || {
        Some(Ask {
            text: "bring the lantern ".into(),
            named: Vec::new(),
        })
    };
    // The first ask can come before the first pass ends, and each answer
    // wakes the loop, so a fresh ask follows each empty one.
    assert!(source.listen(ask()));
    let deadline = std::time::Instant::now() + Duration::from_secs(10);
    loop {
        let left = deadline.saturating_duration_since(std::time::Instant::now());
        woken.recv_timeout(left).expect("the line is found");
        if let Some(heard) = source.heard() {
            if ids(&heard) == ["movie:1"] {
                return;
            }
            source.listen(ask());
        }
    }
}
