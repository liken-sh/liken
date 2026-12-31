use std::sync::Arc;
use std::time::Duration;

use recording::{Recorder, Recording, Studio};
use serde_json::json;

use super::{SongRoom, Wanted};
use crate::facts::Facts;
use crate::fake_api::Reply;
use crate::pages::Pages;
use crate::requests::NO_ANSWER;
use crate::requests::desk::{nobody, wait};
use crate::room::press::tests::{Room, room, session};
use crate::time::{Span, Time};

const NAME: &str = "practice-now";
const FINISHING: &str = "Take canceled: the last session is still finishing";

/// Acts as the loop of `control` for the Recording of a song.
struct Evening {
    room: Room,
    songs: SongRoom,
    pages: Pages,
    facts: Facts,
}

fn evening() -> Evening {
    let room = room();
    let songs = SongRoom::new(
        room.presser.clone(),
        room.desk.clock.clone(),
        room.desk.underway.clone(),
        nobody(),
    );
    let facts = Facts {
        now: room.desk.clock.now(),
        ..Facts::default()
    };
    Evening {
        room,
        songs,
        pages: Pages::default(),
        facts,
    }
}

impl Evening {
    /// Asks for the Recording as a take does, which waits for 10 seconds.
    fn take(&mut self) {
        let until: Time = self.room.desk.clock.now() + Span::seconds(10);
        self.songs.want(Wanted {
            name: NAME.into(),
            song: "harbor-lights".into(),
            until,
        });
    }

    /// Goes on for some seconds, with a turn of the loop every 100 ms.
    async fn go_on(&mut self, seconds: i64) {
        for _ in 0..seconds * 10 {
            self.facts.now = self.room.desk.clock.now();
            self.songs.hear(&self.facts, &mut self.pages);
            self.songs.go_on(&self.facts, &mut self.pages, true);
            wait(Span::millis(100)).await;
        }
    }

    fn recording(&self) -> Option<serde_json::Value> {
        self.room.desk.api.get::<Recording>("music", NAME)
    }
}

/// A take follows the click of its song, so the clock of the room isn't part of it.
#[tokio::test(start_paused = true)]
async fn a_take_gets_its_recording() {
    let mut evening = evening();
    evening.take();
    evening.go_on(20).await;
    let spec = &evening.recording().unwrap()["spec"];
    assert_eq!(
        (&spec["song"], &spec["armed"]),
        (&json!("harbor-lights"), &json!(true))
    );
    assert!(spec.get("clock").is_none());
    assert_eq!(evening.room.desk.writes(), ["POST recordings"]);
    assert_eq!(evening.pages.complaint, "");
    assert!(evening.songs.wish.is_none());
}

/// The first request can carry it out without an answer. The next one finds the Recording.
#[tokio::test(start_paused = true)]
async fn a_lost_answer_makes_no_second_recording() {
    let mut evening = evening();
    let mut writes = 0;
    evening.room.desk.api.answer(move |asked| {
        writes += i32::from(asked.is_write());
        if asked.is_write() && writes == 1 {
            Reply::Lost
        } else {
            Reply::Usual
        }
    });
    evening.take();
    evening.go_on(20).await;
    assert_eq!(evening.room.desk.writes(), ["POST recordings"]);
    assert_eq!(evening.pages.complaint, "");
}

#[tokio::test(start_paused = true)]
async fn a_take_waits_for_the_last_session_and_not_for_longer_than_its_time() {
    for (ends_after, complaint, writes) in [(3, "", 1), (30, FINISHING, 0)] {
        let mut evening = evening();
        let api = evening.room.desk.api.clone();
        api.put::<Recording>(session("tuesday", false));
        evening.take();
        evening.go_on(ends_after).await;
        api.delete::<Recording>("music", "tuesday");
        evening.go_on(9).await;
        assert_eq!(evening.room.desk.writes().len(), writes);
        assert_eq!(evening.pages.complaint, complaint);
    }
}

/// The page knows from the watch that the last session is finishing, and nobody has to ask.
#[tokio::test(start_paused = true)]
async fn a_take_asks_nothing_while_the_watch_shows_the_last_session() {
    let mut evening = evening();
    let shown: Recording = serde_json::from_value(session("tuesday", false)).unwrap();
    evening.facts.room.shown = Some(Arc::new(shown));
    evening.take();
    evening.go_on(11).await;
    assert_eq!(evening.room.desk.api.asked().len(), 0);
    assert_eq!(evening.pages.complaint, FINISHING);
}

#[tokio::test(start_paused = true)]
async fn why_a_take_gets_no_recording() {
    type Act = fn(&crate::fake_api::FakeApi);
    let cases: [(Act, &str); 5] = [
        (
            |api| _ = api.put::<Recording>(session("tuesday", true)),
            "Take canceled: something else is recording",
        ),
        (
            |api| api.delete::<Recorder>("music", "practice"),
            "This screen's Recorder was deleted",
        ),
        (
            |api| api.undefine::<Studio>(),
            "Take canceled. The cluster has no Studio kind. Install studio-operator",
        ),
        (
            |api| {
                api.answer(|asked| {
                    if asked.is_write() {
                        Reply::refused(422)
                    } else {
                        Reply::Usual
                    }
                })
            },
            "That didn't work: the API server refused the Recording practice-now: the request was refused with 422",
        ),
        (|api| api.answer(|_| Reply::Broken), NO_ANSWER),
    ];
    for (act, complaint) in cases {
        let mut evening = evening();
        act(&evening.room.desk.api);
        evening.take();
        evening.go_on(12).await;
        assert_eq!(evening.pages.complaint, complaint);
        assert!(evening.recording().is_none());
        assert!(evening.songs.wish.is_none());
    }
}

/// Somebody closed the song before its Recording was there.
#[tokio::test(start_paused = true)]
async fn a_recording_that_nobody_wants_any_more() {
    let mut evening = evening();
    evening.take();
    evening.pages.unwanted = NAME.into();
    evening.go_on(2).await;
    assert_eq!(evening.room.desk.api.asked().len(), 0);
}

#[tokio::test(start_paused = true)]
async fn the_end_of_a_recording() {
    for (reply, armed, complaint) in [
        (Reply::Usual, false, ""),
        (Reply::Lost, false, NO_ANSWER),
        (Reply::Never, true, NO_ANSWER),
    ] {
        let mut evening = evening();
        let api = evening.room.desk.api.clone();
        let uid = api.put::<Recording>(session(NAME, true))["metadata"]["uid"].clone();
        let given = reply.clone();
        api.answer(move |_| given.clone());
        evening
            .songs
            .stop(NAME.into(), uid.as_str().unwrap().into());
        evening.go_on(6).await;
        assert_eq!(
            evening.recording().unwrap()["spec"]["armed"],
            armed,
            "{reply:?}"
        );
        assert_eq!(evening.pages.complaint, complaint, "{reply:?}");
        assert_eq!(api.writes().len(), 1);
    }
}

/// The room is over when the pod goes, and a take that nobody can play needs no Recording.
#[tokio::test(start_paused = true)]
async fn control_ends_during_the_requests() {
    let mut evening = evening();
    let api = evening.room.desk.api.clone();
    let uid = api.put::<Recording>(session("tuesday", true))["metadata"]["uid"].clone();
    api.answer(|_| Reply::Late(Duration::from_secs(1)));
    evening.take();
    evening
        .songs
        .go_on(&evening.facts, &mut evening.pages, true);
    evening
        .songs
        .stop("tuesday".into(), uid.as_str().unwrap().into());
    crate::requests::desk::settle().await;
    evening.room.desk.underway.end().await;
    assert_eq!(evening.room.desk.writes(), ["PATCH recordings/tuesday"]);
    let ended = api.get::<Recording>("music", "tuesday").unwrap();
    assert_eq!(ended["spec"]["armed"], false);
}
