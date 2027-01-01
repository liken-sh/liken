mod reopened;
mod sessions;

use std::sync::Arc;
use std::time::Duration;

use recording::{Layer, Recorder, Recording, Take};
use serde_json::{from_value, json};

use super::*;
use crate::fake_api::Reply;
use crate::keys::{ENTER, KeyPress, N};
use crate::requests::NO_ANSWER;
use crate::requests::desk::{Desk, nobody, settle, wait};
use crate::songs::writer::SongWriter;
use crate::songs::{SongEdit, open_sessions};
use crate::time::Span;

const NAME: &str = "practice-2026-12-28-200100";
const A: u16 = 30;
const B: u16 = 48;
const F: u16 = 33;
const M: u16 = 50;
const UP: u16 = 103;
const DOWN: u16 = 108;

/// An open song, and the API server behind it.
struct Evening {
    desk: Desk,
    writer: SongWriter,
    pages: Pages,
    facts: Facts,
    /// The sessions before this one.
    sessions: Vec<Arc<Recording>>,
}

/// A song with a guitar of 20 seconds and no click.
fn practice() -> Song {
    let mut song = Song::default();
    song.metadata.name = NAME.into();
    song.metadata.namespace = "music".into();
    song.spec.recorder = "practice".into();
    song.spec.sample_rate = 48000;
    song.spec.title = "Morning".into();
    song.spec.layers = vec![Layer {
        id: "l1".into(),
        name: "guitar".into(),
        take: "t1".into(),
        ..Layer::default()
    }];
    song.spec.takes = vec![Take {
        id: "t1".into(),
        number: 1,
        layer: "l1".into(),
        frames: Some(960_000),
        ..Take::default()
    }];
    song
}

impl Evening {
    async fn new() -> Self {
        let desk = Desk::new();
        desk.api.define::<Song>();
        desk.api.put::<Song>(practice());
        let writer = SongWriter::new(
            desk.cluster(),
            "music",
            desk.clock.clone(),
            desk.underway.clone(),
            nobody(),
            desk.log(),
        );
        let recorder: Recorder = from_value(json!({
            "metadata": {"name": "practice"},
            "spec": {"screen": {}, "layers": {"playback": "song"}},
        }))
        .unwrap();
        let facts = Facts {
            now: desk.clock.now(),
            recorder: Some(Arc::new(recorder)),
            sample_rate: 48000,
            ..Facts::default()
        };
        let mut evening = Self {
            desk,
            writer,
            pages: Pages::default(),
            facts,
            sessions: Vec::new(),
        };
        evening.watch();
        let song = Arc::clone(&evening.facts.songs[0]);
        evening.pages.open_song(&evening.facts, song);
        evening
    }

    /// The song that the API server has.
    fn stored(&self) -> Song {
        from_value(self.desk.api.get::<Song>("music", NAME).unwrap()).unwrap()
    }

    fn watch(&mut self) {
        let song = self.desk.api.get::<Song>("music", NAME);
        let songs = song.into_iter().map(|song| from_value(song).unwrap());
        self.writer.see(songs.collect());
        self.look();
    }

    /// Makes the list, as the loop of control does when it hears something of the API server.
    fn look(&mut self) {
        let mut songs = self.writer.all();
        self.facts.sessions = open_sessions(&self.sessions, &songs);
        songs.retain(|song| !song.metadata.uid.is_empty());
        self.facts.songs = songs;
    }

    fn carry_out(&mut self, effects: Vec<Effect>) {
        for effect in effects {
            if let Effect::WriteSong(wanted) = effect {
                self.writer.write(wanted);
            }
        }
    }

    fn turn(&mut self) {
        self.facts.now = self.desk.clock.now();
        let answers = self.writer.take();
        for answer in &answers {
            let effects = self.pages.answer(&self.facts, answer);
            self.carry_out(effects);
        }
        if !answers.is_empty() {
            self.look();
        }
        self.facts.unwritten = self.writer.trouble(NAME);
        let effects = self.pages.tick(&self.facts);
        self.carry_out(effects);
    }

    async fn wait(&mut self, seconds: i64) {
        for _ in 0..seconds {
            wait(Span::seconds(1)).await;
            self.turn();
        }
        settle().await;
        self.turn();
    }

    fn press(&mut self, code: u16) {
        self.press_key(code, false);
    }

    fn press_with_shift(&mut self, code: u16) {
        self.press_key(code, true);
    }

    fn press_key(&mut self, code: u16, shift: bool) {
        let press = KeyPress {
            code,
            shift,
            page: self.pages.id(),
            ..KeyPress::default()
        };
        let effects = self.pages.press(&self.facts, &press);
        self.carry_out(effects);
    }

    /// Ends a take while the API server is away.
    fn play_without_the_api_server(&mut self) {
        self.desk.api.go_down();
        let song = self.pages.opened_mut();
        song.edit_take(SongEdit::Place {
            take: "t1".into(),
            from: 0,
            frames: 960_000,
            at: 4800,
        });
        self.turn();
    }

    fn recover_with_slow_writes(&self, seconds: u64) {
        self.desk.api.answer(move |asked| {
            if asked.is_write() {
                Reply::Late(Duration::from_secs(seconds))
            } else {
                Reply::Usual
            }
        });
    }

    /// Types some letters after the name that is there.
    fn name(&mut self, letters: &[u16]) {
        for code in [&[N], letters, &[ENTER]].concat() {
            self.press(code);
        }
    }

    /// Types "ab" after the name of the lit layer.
    fn name_the_layer(&mut self) {
        self.name(&[A, B]);
    }

    fn told(&self) -> String {
        self.pages.clone().draw(&self.facts).1
    }
}

/// Returns a Song as "Morning / guitar / A at 0".
fn told(song: &Song) -> String {
    let layers: Vec<_> = song.spec.layers.iter().map(|held| &*held.name).collect();
    let sections = song.spec.sections.iter();
    let sections: Vec<_> = sections
        .map(|held| format!("{} {}", held.letter, held.name).trim().to_owned())
        .collect();
    format!(
        "{} / {} / {}",
        song.spec.title,
        layers.join(", "),
        sections.join(", ")
    )
}

/// The write of the take goes on until the API server is back, and the name waits for it.
#[tokio::test(start_paused = true)]
async fn what_somebody_types_while_a_take_waits_for_the_api_server_is_written_after_it() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.wait(2).await;
    evening.name_the_layer();
    evening.press(F);
    evening.press(F);
    evening.wait(60).await;
    let unwritten = "Your take isn't in the song yet. Can't reach the cluster";
    assert_eq!(evening.told(), unwritten);
    let page = evening.pages.opened().view();
    assert_eq!(told(&page), "Morning / guitarab / A verse");

    evening.desk.api.recover();
    evening.wait(20).await;
    assert_eq!(evening.stored().spec.takes[0].at, 4800);
    assert_eq!(told(&evening.stored()), "Morning / guitarab / A verse");
    assert_eq!(evening.told(), "");
}

/// The first name is given up, and the song still has the one from before it.
#[tokio::test(start_paused = true)]
async fn a_name_goes_on_after_the_one_before_it_failed() {
    let mut evening = Evening::new().await;
    evening.desk.api.go_down();
    evening.name_the_layer();
    evening.wait(2).await;
    evening.name_the_layer();
    evening.wait(4).await;
    assert_eq!(evening.told(), NO_ANSWER);
    evening.desk.api.recover();
    evening.wait(10).await;
    assert_eq!(told(&evening.stored()), "Morning / guitarabab / ");
}

/// A name from a minute ago doesn't go over one that somebody gave since.
#[tokio::test(start_paused = true)]
async fn a_late_name_does_not_replace_one_that_somebody_else_wrote() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.name_the_layer();
    evening.press(F);
    evening.wait(60).await;

    evening.desk.api.edit::<Song>("music", NAME, |song| {
        song["spec"]["layers"][0]["name"] = json!("banjo");
    });
    evening.desk.api.recover();
    evening.wait(6).await;
    assert_eq!(told(&evening.stored()), "Morning / banjo / A");
    let complaint = "Name not saved: somebody else changed it";
    assert_eq!(evening.told(), complaint);
}

#[tokio::test(start_paused = true)]
async fn a_section_that_somebody_removes_meanwhile_is_removed_after_the_take() {
    let mut evening = Evening::new().await;
    evening.press(F);
    evening.wait(2).await;
    assert_eq!(told(&evening.stored()), "Morning / guitar / A");
    evening.play_without_the_api_server();
    evening.press_with_shift(F);
    evening.wait(60).await;
    evening.desk.api.recover();
    evening.wait(20).await;
    assert_eq!(told(&evening.stored()), "Morning / guitar / ");
}

/// The section has its old name still, but it is somewhere else.
#[tokio::test(start_paused = true)]
async fn a_late_name_is_not_for_a_section_that_somebody_else_moved() {
    let mut evening = Evening::new().await;
    evening.press(F);
    evening.wait(2).await;
    evening.play_without_the_api_server();
    evening.press(F);
    evening.wait(60).await;
    evening.desk.api.edit::<Song>("music", NAME, |song| {
        song["spec"]["sections"][0]["at"] = json!(480_000);
    });
    evening.desk.api.recover();
    evening.wait(6).await;
    assert_eq!(told(&evening.stored()), "Morning / guitar / A");
    let complaint = "Section not saved: somebody else changed it";
    assert_eq!(evening.told(), complaint);
}

/// Two people put their first section into the song, and both have the letter A.
#[tokio::test(start_paused = true)]
async fn a_section_with_the_letter_of_another_one_is_a_conflict() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.press(F);
    evening.wait(60).await;
    evening.desk.api.edit::<Song>("music", NAME, |song| {
        song["spec"]["sections"] = json!([{"letter": "A", "at": 480_000}]);
    });
    evening.desk.api.recover();
    evening.wait(6).await;
    assert_eq!(evening.stored().spec.sections[0].at, 480_000);
    let complaint = "Section not saved: somebody else changed it";
    assert_eq!(evening.told(), complaint);
}

/// The name of the bass failed, so its old name can still be there. That says nothing about the
/// guitar.
#[tokio::test(start_paused = true)]
async fn a_name_that_failed_changes_nothing_for_another_layer() {
    let mut evening = Evening::new().await;
    evening.desk.api.edit::<Song>("music", NAME, |song| {
        let layers = song["spec"]["layers"].as_array_mut().unwrap();
        layers.push(json!({"id": "l2", "name": "bass"}));
    });
    evening.watch();
    evening.turn();
    evening.desk.api.go_down();
    evening.press(DOWN);
    evening.name_the_layer();
    evening.wait(2).await;
    evening.press(UP);
    evening.name_the_layer();
    evening.wait(4).await;
    evening.desk.api.recover();
    evening.desk.api.edit::<Song>("music", NAME, |song| {
        song["spec"]["layers"][0]["name"] = json!("bass");
    });
    evening.watch();
    evening.wait(20).await;
    assert_eq!(told(&evening.stored()), "Morning / bass, bass / ");
}

/// A mute or a tempo of a minute ago is of no use any more.
#[tokio::test(start_paused = true)]
async fn the_page_says_that_another_key_came_to_nothing() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.press(M);
    evening.wait(60).await;
    evening.desk.api.recover();
    evening.wait(6).await;
    assert!(!evening.stored().spec.layers[0].muted);
    assert_eq!(evening.told(), NO_ANSWER);
}

/// The name waits behind the mute until it is late, and no take needs the Song.
#[tokio::test(start_paused = true)]
async fn a_late_name_does_not_bring_back_a_deleted_song() {
    let mut evening = Evening::new().await;
    evening.desk.api.go_down();
    evening.press(M);
    evening.wait(2).await;
    evening.name_the_layer();
    evening.desk.api.recover();
    evening.desk.api.delete::<Song>("music", NAME);
    evening.writer.see(Vec::new());
    evening.wait(20).await;
    assert_eq!(evening.desk.api.get::<Song>("music", NAME), None);
    assert!(!evening.pages.opened().has_unwritten());
}

/// The name waited only for a moment, and it is older all the same.
#[tokio::test(start_paused = true)]
async fn a_name_of_a_moment_ago_does_not_replace_a_newer_one() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.name_the_layer();
    evening.desk.api.edit::<Song>("music", NAME, |song| {
        song["spec"]["layers"][0]["name"] = json!("lead");
    });
    evening.desk.api.recover();
    evening.wait(4).await;
    assert_eq!(told(&evening.stored()), "Morning / lead / ");
    let complaint = "Name not saved: somebody else changed it";
    assert_eq!(evening.told(), complaint);
}

#[tokio::test(start_paused = true)]
async fn the_same_name_from_somebody_else_is_no_conflict() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.name_the_layer();
    evening.wait(60).await;
    evening.desk.api.edit::<Song>("music", NAME, |song| {
        song["spec"]["layers"][0]["name"] = json!("guitarab");
    });
    evening.desk.api.recover();
    evening.wait(6).await;
    assert_eq!(told(&evening.stored()), "Morning / guitarab / ");
    assert_eq!(evening.told(), "");
}

#[tokio::test(start_paused = true)]
async fn a_late_name_for_a_layer_that_somebody_else_took_away_is_a_conflict() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.name_the_layer();
    evening.wait(60).await;
    evening.desk.api.edit::<Song>("music", NAME, |song| {
        song["spec"]["layers"] = json!([]);
    });
    evening.desk.api.recover();
    evening.wait(6).await;
    assert_eq!(told(&evening.stored()), "Morning /  / ");
    let complaint = "Name not saved: somebody else changed it";
    assert_eq!(evening.told(), complaint);
}

#[tokio::test(start_paused = true)]
async fn a_section_that_somebody_else_removed_too_is_no_conflict() {
    let mut evening = Evening::new().await;
    evening.press(F);
    evening.wait(2).await;
    evening.play_without_the_api_server();
    evening.press_with_shift(F);
    evening.wait(60).await;
    evening.desk.api.edit::<Song>("music", NAME, |song| {
        song["spec"]["sections"] = json!([]);
    });
    evening.desk.api.recover();
    evening.wait(6).await;
    assert_eq!(told(&evening.stored()), "Morning / guitar / ");
    assert_eq!(evening.told(), "");
}

/// Each write takes 3 seconds, and somebody typed the name 4 seconds before the take is in the
/// Song.
#[tokio::test(start_paused = true)]
async fn the_time_of_a_name_begins_after_the_take() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.wait(61).await;
    evening.name_the_layer();
    evening.recover_with_slow_writes(3);
    evening.wait(10).await;
    assert_eq!(told(&evening.stored()), "Morning / guitarab / ");
    assert_eq!(evening.told(), "");
}

/// Each write takes 2 seconds, and the mute has only one left when the take is in the Song.
#[tokio::test(start_paused = true)]
async fn a_mute_does_not_shorten_the_time_of_a_name() {
    let mut evening = Evening::new().await;
    evening.play_without_the_api_server();
    evening.name_the_layer();
    evening.wait(61).await;
    evening.press(M);
    evening.recover_with_slow_writes(2);
    evening.wait(8).await;
    assert_eq!(told(&evening.stored()), "Morning / guitarab / ");
    assert_eq!(evening.told(), "");
}
