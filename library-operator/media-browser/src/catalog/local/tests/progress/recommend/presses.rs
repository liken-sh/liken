// The presses the browser holds until its own copy of the store has them,
// over a real store that a case writes the way the progress role does.

use std::cell::RefCell;

use media_screen::{Bus, Moment, Refused, Waker};
use serde_json::Value;

use super::*;

// A bus that keeps every message it was given.
#[derive(Debug, Default)]
struct Sends(RefCell<Vec<(String, Value)>>);

impl Bus for Sends {
    fn drain(&self) -> Vec<Moment> {
        Vec::new()
    }

    fn sleep(&self) {}

    fn event(&self, _topic: &str, _payload: Vec<u8>) -> Result<(), Refused> {
        panic!("an outage must not lose a press")
    }

    fn state(&self, _topic: &str, _payload: Vec<u8>) {
        panic!("a press must go out until the broker has it")
    }

    fn record(&self, topic: &str, payload: Vec<u8>) {
        let payload = serde_json::from_slice(&payload).unwrap();
        self.0.borrow_mut().push((topic.to_string(), payload));
    }

    fn wake_on_delivery(&self, _wake: Waker) {}
}

impl Sends {
    fn take(&self) -> Vec<(String, Value)> {
        self.0.take()
    }

    // The last segment of each topic that a message went to.
    fn names(&self) -> Vec<String> {
        let last = |topic: String| topic.rsplit('/').next().unwrap().to_string();
        self.take().into_iter().map(|(at, _)| last(at)).collect()
    }
}

struct Desk {
    source: LocalCatalog,
    bus: Sends,
    presses: Presses,
    room: Room,
    dir: TempDir,
}

impl Desk {
    fn new(here: &[&str], writes: impl FnOnce(&Path)) -> Self {
        let dir = TempDir::new().unwrap();
        Self {
            source: super::over(&dir, writes),
            bus: Sends::default(),
            presses: Presses::new("base/recommendations/house".into(), "den".into()),
            room: room(here),
            dir,
        }
    }

    fn choose(&mut self, chosen: &[&str], version: &str) -> Sent {
        let choice = Choice {
            library: FILMS,
            id: FILM,
            kind: Kind::Movie,
            room: &self.room,
            chosen: &names(chosen),
        };
        self.presses
            .choose(&mut self.source, Some(&self.bus), &choice, version, 50)
    }

    // Everyone the page says the room recommended the film to.
    fn told(&mut self) -> Vec<String> {
        let page = self.source.recommendations(FILMS, FILM, &self.room);
        page.to.into_iter().map(|given| given.person).collect()
    }

    fn store(&self) -> PathBuf {
        self.dir.path().join("progress.db")
    }
}

#[test]
fn a_choice_sends_what_it_changes_and_the_page_shows_it_at_once() {
    let mut desk = Desk::new(&["ada", "bo"], |store| {
        film_press(store, "old", 5, &["ada>cy", "bo>cy", "xan>di"]);
    });
    assert_eq!(desk.choose(&["cy"], "v1"), Sent::Unchanged);
    assert_eq!(desk.bus.take(), []);

    assert_eq!(
        desk.choose(&["di"], "v2"),
        Sent::Sent { given: 1, taken: 1 }
    );
    assert_eq!(desk.told(), ["di"]);
    let sends = desk.bus.take();
    let (withdraw, recommend) = (&sends[0], &sends[1]);
    assert_eq!(withdraw.0, "base/recommendations/house/withdraw-den-v2");
    assert_eq!(withdraw.1["rows"].as_array().unwrap().len(), 2);
    assert_eq!(recommend.0, "base/recommendations/house/recommend-den-v2");
    assert_eq!(recommend.1["from"], serde_json::json!(["ada", "bo"]));
    assert_eq!(recommend.1["to"], serde_json::json!(["di"]));
    assert_eq!(recommend.1["aliases"], serde_json::json!({"tmdb": "7001"}));
}

// The reader thread reads a page on a source of its own.
#[test]
fn the_reader_s_source_reads_a_page_with_the_held_presses() {
    let mut desk = Desk::new(&["ada"], |_| {});
    desk.choose(&["cy"], "v1");
    let mut reader = desk.source.reader().unwrap();
    let page = reader.recommendations(FILMS, FILM, &desk.room);
    assert_eq!(page.to[0].person, "cy");
}

// A broker that restarts can lose a press that it had, so a press goes out
// again with each session until the store has it.
#[test]
fn a_press_goes_out_again_until_the_store_has_it() {
    let mut desk = Desk::new(&["ada"], |_| {});
    desk.choose(&["cy", "di"], "v1");
    assert_eq!(desk.bus.names(), ["recommend-den-v1"]);
    assert!(!desk.presses.settle(&mut desk.source));
    desk.presses.republish(&desk.bus);
    assert_eq!(desk.bus.names(), ["recommend-den-v1"]);

    film_press(&desk.store(), "recommend-den-v1", 50, &["ada>cy", "ada>di"]);
    assert!(desk.presses.settle(&mut desk.source));
    assert_eq!(desk.told(), ["cy", "di"]);
    desk.presses.republish(&desk.bus);
    assert_eq!(desk.bus.take(), []);
}

// A person can take a press back before the store has it, and the withdraw
// then names a row that only the browser knows.
#[test]
fn a_press_is_taken_back_before_the_store_has_it() {
    let mut desk = Desk::new(&["ada"], |_| {});
    desk.choose(&["cy"], "v1");
    assert_eq!(desk.choose(&[], "v2"), Sent::Sent { given: 0, taken: 1 });
    assert_eq!(desk.told(), Vec::<String>::new());
    desk.presses.republish(&desk.bus);
    assert_eq!(
        desk.bus.names(),
        [
            "recommend-den-v1",
            "withdraw-den-v2",
            "recommend-den-v1",
            "withdraw-den-v2"
        ]
    );

    film_press(&desk.store(), "recommend-den-v1", 50, &["ada>cy-"]);
    assert!(desk.presses.settle(&mut desk.source));
    assert!(desk.presses.held().is_empty());
    assert_eq!(desk.told(), Vec::<String>::new());
}
