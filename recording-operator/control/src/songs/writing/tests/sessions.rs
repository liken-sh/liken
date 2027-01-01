//! Somebody opens an old session, changes it, leaves it, and opens it again. Its Song isn't there
//! yet, so the list still has the session.

use super::*;
use crate::facts::SoundSpan;
use crate::fake_api::Asked;
use crate::take::KeptTake;

const UID: &str = "6f1c8a52";

/// A session of 20 seconds with a kick and a voice.
fn session() -> Recording {
    from_value(json!({
        "metadata": {"name": NAME, "namespace": "music", "uid": UID},
        "status": {
            "sampleRate": 48000,
            "startedAt": "2026-12-21T19:15:00Z",
            "endedAt": "2026-12-21T19:15:20Z",
            "archive": {"directory": "practice-room/1", "markers": "1b2c"},
            "snapshot": {"tracks": [{"number": 1, "name": "kick"}, {"number": 2, "name": "vocal"}]},
        },
    }))
    .unwrap()
}

impl Evening {
    /// The session is open, and there is no Song.
    async fn of_a_session(with_sound: &[&str]) -> Self {
        let mut evening = Self::new().await;
        evening.pages = Pages::default();
        evening.desk.api.delete::<Song>("music", NAME);
        evening.sessions = vec![Arc::new(session())];
        let span = SoundSpan {
            from: 0,
            to: 960_000,
            heard: 0,
        };
        let sounds = with_sound.iter().map(|name| ((*name).to_owned(), span));
        let sounds = [(UID.to_owned(), sounds.collect())];
        evening.facts.sounds = Arc::new(sounds.into());
        evening.watch();
        for code in [ENTER, DOWN, ENTER] {
            evening.press(code);
            evening.turn();
        }
        evening
    }
}

/// Returns the layers and the takes of a song, as "kick, vocal from t1 of l1, t2 of l2".
fn played(song: &Song) -> String {
    let layers: Vec<_> = song.spec.layers.iter().map(|held| &*held.name).collect();
    let takes = song.spec.takes.iter();
    let takes: Vec<_> = takes
        .map(|take| format!("{} of {}", take.id, take.layer))
        .collect();
    format!("{} from {}", layers.join(", "), takes.join(", "))
}

#[tokio::test(start_paused = true)]
async fn a_session_has_each_layer_once_after_its_write_failed() {
    let mut evening = Evening::of_a_session(&["kick", "vocal"]).await;
    evening.desk.api.go_down();
    evening.name(&[A]);
    evening.open_again();
    assert_eq!(
        played(&evening.pages.opened().view()),
        "kick, a from t1 of l1, t2 of l2"
    );
    evening.wait(6).await;
    assert_eq!(evening.told(), NO_ANSWER);
    evening.desk.api.recover();
    evening.wait(6).await;
    evening.name(&[B]);
    evening.wait(2).await;
    assert_eq!(played(&evening.stored()), "kick, b from t1 of l1, t2 of l2");
}

#[tokio::test(start_paused = true)]
async fn a_session_has_each_layer_once_after_its_write_landed() {
    let mut evening = Evening::of_a_session(&["kick", "vocal"]).await;
    evening.recover_with_slow_writes(3);
    evening.name(&[A]);
    evening.open_again();
    evening.wait(4).await;
    evening.name(&[B]);
    evening.wait(4).await;
    assert_eq!(
        played(&evening.stored()),
        "kick, ab from t1 of l1, t2 of l2"
    );
    assert_eq!(evening.told(), "");
}

#[tokio::test(start_paused = true)]
async fn a_session_has_each_layer_once_while_its_write_is_on_its_way() {
    let mut evening = Evening::of_a_session(&["kick", "vocal"]).await;
    evening.recover_with_slow_writes(3);
    evening.name(&[A]);
    evening.open_again();
    evening.name(&[B]);
    evening.wait(8).await;
    assert_eq!(
        played(&evening.stored()),
        "kick, ab from t1 of l1, t2 of l2"
    );
    assert_eq!(evening.told(), "");
}

/// Nothing was heard in it, so its song begins with the take.
#[tokio::test(start_paused = true)]
async fn a_silent_session_keeps_its_first_take_when_somebody_opens_it_again() {
    let mut evening = Evening::of_a_session(&[]).await;
    evening.desk.api.go_down();
    let layer = Layer {
        id: "l1".into(),
        name: "guitar".into(),
        take: "t1".into(),
        ..Layer::default()
    };
    let take = Take {
        id: "t1".into(),
        layer: "l1".into(),
        frames: Some(960_000),
        ..Take::default()
    };
    let kept = KeptTake {
        layer,
        fresh: true,
        takes: vec![take],
        ..KeptTake::default()
    };
    let song = evening.pages.opened_mut();
    song.edit_take(SongEdit::Keep(Box::new(kept)));
    evening.turn();
    evening.open_again();
    assert_eq!(evening.pages.opened().lit, "l1");
    evening.wait(6).await;
    evening.desk.api.recover();
    evening.wait(6).await;
    assert_eq!(played(&evening.stored()), "guitar from t1 of l1");
}

/// The Song is there, and only the answer to its first write got lost. The name after it waits in
/// a closed song.
#[tokio::test(start_paused = true)]
async fn a_closed_song_learns_from_the_watch_that_its_first_write_landed() {
    let mut evening = Evening::of_a_session(&["kick", "vocal"]).await;
    evening.desk.api.answer(first_answer_gets_lost());
    evening.name(&[A]);
    evening.wait(1).await;
    evening.name(&[B]);
    evening.go_to_the_list();
    evening.watch();
    evening.wait(20).await;
    assert_eq!(
        played(&evening.stored()),
        "kick, ab from t1 of l1, t2 of l2"
    );
}

/// The list has the session again, so its song begins once more, with the names that wait.
#[tokio::test(start_paused = true)]
async fn a_session_whose_song_somebody_deleted_is_a_song_again() {
    let mut evening = Evening::of_a_session(&["kick", "vocal"]).await;
    evening.name(&[A]);
    evening.wait(2).await;
    evening.watch();
    evening.turn();
    evening.desk.api.go_down();
    evening.name(&[B]);
    evening.wait(3).await;
    evening.name(&[A]);
    evening.wait(3).await;
    evening.desk.api.recover();
    evening.desk.api.delete::<Song>("music", NAME);
    evening.watch();
    evening.open_again();
    evening.turn();
    evening.name(&[B]);
    evening.wait(6).await;
    assert_eq!(
        played(&evening.stored()),
        "kick, abab from t1 of l1, t2 of l2"
    );
}

/// The API server carries out the first write, and nobody gets its answer.
fn first_answer_gets_lost() -> impl FnMut(&Asked) -> Reply + Send + 'static {
    let mut is_first = true;
    move |asked| {
        if asked.is_write() && std::mem::take(&mut is_first) {
            Reply::Lost
        } else {
            Reply::Usual
        }
    }
}
