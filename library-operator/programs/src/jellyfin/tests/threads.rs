//! What happens when two parts of the role work at the same time, and what comes of a refusal.

use std::thread;
use std::time::Duration;

use serde_json::{Value, json};

use super::super::limit::Limit;
use super::super::reconcile::{Next, Schedule, once};
use super::super::webhook::Answer;
use super::{KEY, Rig};
use crate::ending::Ending;

fn house() -> Value {
    json!({
        "users": [{ "Name": "person-a", "Id": "user-a" }, { "Name": "person-b", "Id": "user-b" }],
        "items": [
            { "Id": "item-film", "Type": "Movie", "ProviderIds": { "Tmdb": "1101" }, "RunTimeTicks": 81_600_000_000_i64 },
            { "Id": "item-series", "Type": "Series", "ProviderIds": { "Tmdb": "2101" } },
        ],
        "lists": {
            "user-a": { "played": [played("item-film", "2026-09-01T20:00:00Z")] },
            "user-b": { "played": [played("item-film", "2026-09-02T20:00:00Z")] },
        },
        "userData": {},
    })
}

fn played(item: &str, at: &str) -> Value {
    json!({
        "Id": item, "Type": "Movie", "ProviderIds": { "Tmdb": "1101" }, "RunTimeTicks": 81_600_000_000_i64,
        "UserData": { "Played": true, "LastPlayedDate": at },
    })
}

impl Rig {
    fn says(&self, tree: &str, kind: &str, message: Value) {
        self.role.receive(
            &format!("{tree}/plays/house/play-1/{kind}"),
            message.to_string().as_bytes(),
        );
    }

    fn is_watched_by(&self, people: &[&str]) {
        self.says(
            "liken/library",
            "audience",
            json!({ "player": "den", "people": people, "aliases": { "tmdb": "1101" } }),
        );
    }

    fn pass(&self) {
        let (ending, _end) = Ending::by_hand().unwrap();
        self.role.pass(&Limit::until_the_end(&self.clock, &ending));
    }

    /// Returns the position of each write, in seconds.
    fn written(&self) -> Vec<i64> {
        let writes = self
            .jellyfin
            .take()
            .into_iter()
            .filter(|asked| asked.method == "POST");
        writes
            .map(|asked| asked.body["PlaybackPositionTicks"].as_i64().unwrap() / 10_000_000)
            .collect()
    }

    /// Does the readings as they come due, and returns the seconds before each of them.
    fn reconcile(&self, schedule: &mut Schedule, readings: usize) -> Vec<Option<u64>> {
        let (ending, _end) = Ending::by_hand().unwrap();
        let limit = Limit::until_the_end(&self.clock, &ending);
        let mut waits = Vec::new();
        for _ in 0..readings {
            let wait = schedule.wait();
            waits.push(wait.map(|wait| wait.as_secs()));
            self.clock.pass(wait.unwrap_or_default());
            let next = self.role.requests.next(Some(Duration::ZERO));
            let whose = schedule.begin(next).expect("a reading");
            schedule.end(once(&self.role.history, &self.log, &whose, &limit, &|_| ()));
        }
        waits
    }

    /// Returns the people of each play that the role sent.
    fn sent_for(&self) -> Vec<String> {
        let plays = self.messages.take().into_iter().map(|message| {
            serde_json::from_slice::<Value>(&message.payload).unwrap()["people"][0]
                .as_str()
                .unwrap()
                .to_string()
        });
        plays.collect()
    }
}

#[test]
fn the_last_position_waits_for_the_write_before_it() {
    let rig = Rig::new(house());
    rig.role.out.index.prime(&Limit::of_one_event(&rig.clock));
    rig.is_watched_by(&["person-a"]);
    rig.says(
        "liken/media",
        "status",
        json!({ "position": "0:10:00", "duration": "2:16:00" }),
    );
    rig.jellyfin.take();
    rig.jellyfin.hold("/UserItems/");
    thread::scope(|threads| {
        threads.spawn(|| rig.pass());
        rig.jellyfin.until_asked("/UserItems/");
        threads.spawn(|| {
            rig.says(
                "liken/library",
                "final",
                json!({ "phase": "Finished", "position": "0:20:00", "duration": "2:16:00" }),
            )
        });
        rig.jellyfin.open();
    });
    assert_eq!(rig.written(), [600, 1200]);
}

#[test]
fn an_event_has_its_version_from_before_the_reading_of_its_series() {
    let rig = Rig::new(house());
    let event = |kind: &str, ticks: i64| {
        json!({
            "event": kind, "user": "person-a", "userId": "user-a", "itemId": "item-episode", "itemType": "Episode",
            "seriesId": "item-series", "season": "1", "episode": "2", "positionTicks": ticks.to_string(),
        })
        .to_string()
    };
    rig.jellyfin.hold("ids=item-series");
    thread::scope(|threads| {
        let first = threads.spawn(|| {
            rig.role
                .webhook
                .receive(event("PlaybackProgress", 10_000_000).as_bytes())
        });
        rig.jellyfin.until_asked("ids=item-series");
        // The film's event needs no reading, so it is done first.
        let film = json!({
            "event": "PlaybackStop", "user": "person-a", "userId": "user-a", "itemId": "item-film", "itemType": "Movie", "tmdb": "1101",
        });
        assert_eq!(
            rig.role.webhook.receive(film.to_string().as_bytes()),
            Answer::Taken
        );
        rig.jellyfin.open();
        assert_eq!(first.join().unwrap(), Answer::Taken);
    });
    let sent = rig.messages.take();
    let versions: Vec<String> = sent
        .iter()
        .map(|message| {
            serde_json::from_slice::<Value>(&message.payload).unwrap()["positionVersion"]
                .as_str()
                .unwrap()
                .to_string()
        })
        .collect();
    assert!(
        sent[0].topic.contains("item-film") && versions[1] < versions[0],
        "{sent:?}"
    );
}

#[test]
fn a_first_reading_that_jellyfin_refused_is_done_again() {
    let rig = Rig::new(house());
    rig.jellyfin.set("status", 503.into());
    rig.role
        .receive("liken/library/progress/house/availability", b"online");
    let mut schedule = Schedule::default();
    assert_eq!(rig.reconcile(&mut schedule, 2), [None, Some(5)]);
    assert!(rig.sent_for().is_empty());
    rig.jellyfin.set("status", Value::Null);
    assert_eq!(rig.reconcile(&mut schedule, 1), [Some(10)]);
    assert_eq!(rig.sent_for(), ["person-a", "person-b"]);
    assert_eq!(schedule.wait(), None, "everything is read");
}

#[test]
fn only_the_user_whose_items_were_refused_is_read_again() {
    let rig = Rig::new(house());
    rig.jellyfin.set("refuseUser", "user-a".into());
    rig.role
        .receive("liken/library/progress/house/availability", b"online");
    let mut schedule = Schedule::default();
    rig.reconcile(&mut schedule, 1);
    assert_eq!(rig.sent_for(), ["person-b"]);
    rig.jellyfin.set("refuseUser", Value::Null);
    rig.reconcile(&mut schedule, 1);
    assert_eq!(rig.sent_for(), ["person-a"]);
    assert_eq!(schedule.wait(), None);
}

#[test]
fn a_user_that_jellyfin_deleted_is_not_read_again() {
    let rig = Rig::new(house());
    rig.jellyfin.set("deletedUser", "user-a".into());
    rig.role
        .receive("liken/library/progress/house/availability", b"online");
    let mut schedule = Schedule::default();
    rig.reconcile(&mut schedule, 1);
    assert_eq!(rig.sent_for(), ["person-b"]);
    assert_eq!(
        schedule.wait(),
        None,
        "only the next list can have the user"
    );
    let lines = rig.lines.take().join("\n");
    assert!(
        lines.contains("could not read the items of the user person-a: jellyfin /Items")
            && lines.contains("read 2 users and could not read 1: "),
        "{lines}"
    );
}

#[test]
fn a_new_request_reads_everybody_again() {
    let mut schedule = Schedule::default();
    let rig = Rig::new(house());
    rig.jellyfin.set("status", 503.into());
    rig.role.requests.ask();
    rig.reconcile(&mut schedule, 3);
    rig.role.requests.ask();
    rig.reconcile(&mut schedule, 1);
    assert_eq!(schedule.wait(), Some(Duration::from_secs(5)));
    assert!(schedule.begin(Next::Ended).is_none());
}

#[test]
fn a_bus_that_is_full_ends_a_reading_and_refuses_an_event() {
    let rig = Rig::new(house());
    *rig.messages.is_full.lock().unwrap() = true;
    rig.role.requests.ask();
    let mut schedule = Schedule::default();
    rig.reconcile(&mut schedule, 1);
    assert_eq!(schedule.wait(), None, "jellyfin refused nothing");
    assert!(
        rig.lines
            .take()
            .join("\n")
            .contains("publishing a play of the user person-a: the list is full")
    );
    let film = json!({
        "event": "PlaybackStop", "user": "person-a", "userId": "user-a", "itemId": "item-film", "itemType": "Movie", "tmdb": "1101",
    });
    assert_eq!(
        rig.role.webhook.receive(film.to_string().as_bytes()),
        Answer::Busy
    );
}

#[test]
fn the_message_about_a_sent_mark_waits_for_a_place() {
    let rig = Rig::new(house());
    *rig.messages.is_full.lock().unwrap() = true;
    let pressed = 1_788_897_800;
    rig.says("liken/library", "mark", json!({
        "mark": "watched", "player": "den", "people": ["person-a"], "aliases": { "tmdb": "1101" },
        "position": 8160, "duration": 8160, "at": pressed,
    }));
    rig.pass();
    assert_eq!(rig.written(), [8160]);
    *rig.messages.is_full.lock().unwrap() = false;
    rig.pass();
    let sent = rig.messages.take();
    assert_eq!(sent.len(), 1);
    assert_eq!(sent[0].topic, "liken/library/plays/house/play-1/sent");
    assert_eq!(
        sent[0].payload,
        json!({ "at": pressed }).to_string().as_bytes()
    );
    assert!(rig.written().is_empty(), "the mark went out once");
}

#[test]
fn a_key_that_the_server_repeats_is_in_no_line() {
    let rig = Rig::new(house());
    let transport = |_: &crate::http::Request| {
        let text = format!("no access for Token=\"{KEY}\"");
        Ok(crate::http::Response {
            status: 401,
            headers: Vec::new(),
            body: Box::new(std::io::Cursor::new(text.into_bytes())),
        })
    };
    let api = super::super::api::Api::new(
        "http://jellyfin.example",
        KEY,
        std::sync::Arc::new(transport),
    );
    let error = api.users(&Limit::of_one_event(&rig.clock)).unwrap_err();
    assert_eq!(
        error,
        "jellyfin /Users: 401 Unauthorized: no access for Token=\"[redacted]\""
    );
}
