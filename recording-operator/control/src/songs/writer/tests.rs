use recording::{Click, Layer, Object, Section, Song};
use serde_json::{Value, json};

use super::SongWriter;
use crate::effects::{SongAnswer, SongChange, WriteSong};
use crate::fake_api::Reply;
use crate::requests::NO_ANSWER;
use crate::requests::desk::{Desk, nobody, settle, wait};
use crate::songs::SongEdit;
use crate::time::Span;

const NAME: &str = "practice-2026-12-28-200100";
const GONE: &str = "This song was deleted";

/// How long a key has. A take has no limit.
const KEY_TIME: Span = Span::seconds(5);

/// Has the writer and the API server behind it. The watch shows a Song only when the test says
/// so.
struct Songs {
    desk: Desk,
    writer: SongWriter,
}

/// A song with a guitar and a click of 96.
fn new_song() -> Song {
    let mut song = Song::default();
    song.metadata.name = NAME.into();
    song.metadata.namespace = "music".into();
    song.spec.recorder = "practice".into();
    song.spec.sample_rate = 48000;
    song.spec.click = Some(Click {
        beats_per_minute: 96.0,
        beats: 4,
        unit: 4,
        count_in_bars: 1,
        ..Click::default()
    });
    song.spec.layers = vec![Layer {
        id: "l1".into(),
        name: "guitar".into(),
        ..Layer::default()
    }];
    song
}

fn songs() -> Songs {
    let desk = Desk::new();
    desk.api.define::<Song>();
    let writer = SongWriter::new(
        desk.cluster(),
        "music",
        desk.clock.clone(),
        desk.underway.clone(),
        nobody(),
        desk.log(),
    );
    Songs { desk, writer }
}

/// Has a Song that the watch shows.
async fn with_song() -> Songs {
    let songs = songs();
    songs.create();
    settle().await;
    songs.watch();
    songs.writer.take();
    songs
}

fn tempo(beats: f64) -> SongEdit {
    SongEdit::Tempo(beats)
}

fn title(title: &str) -> SongEdit {
    SongEdit::Title(title.into())
}

/// Adds a section. A take is a longer one of these edits.
fn section(letter: &str) -> SongEdit {
    SongEdit::AddSection(Section {
        letter: letter.into(),
        ..Section::default()
    })
}

/// Returns a Song as "title 96 A B".
fn told(song: Option<&Song>) -> String {
    let Some(song) = song else {
        return "nothing".into();
    };
    let click = song
        .spec
        .click
        .as_ref()
        .map_or(0.0, |click| click.beats_per_minute);
    let sections = crate::song::places(&song.spec).iter();
    let letters: Vec<_> = sections.map(|held| &*held.letter).collect();
    format!("{} {click} {}", song.spec.title, letters.join(" "))
}

impl Songs {
    fn create(&self) {
        self.writer.write(WriteSong {
            id: 1,
            change: SongChange::Create(Box::new(new_song())),
            until: Some(self.desk.clock.now() + KEY_TIME),
        });
    }

    fn write(&self, id: i64, edit: SongEdit, limit: Option<Span>) {
        self.writer.write(WriteSong {
            id,
            change: SongChange::Edit {
                name: NAME.into(),
                uid: String::new(),
                edits: vec![edit],
            },
            until: limit.map(|limit| self.desk.clock.now() + limit),
        });
    }

    fn edit(&self, edit: SongEdit) {
        self.write(2, edit, Some(KEY_TIME));
    }

    /// Makes an edit as a take does.
    fn keep(&self, edit: SongEdit) {
        self.write(3, edit, None);
    }

    fn stored(&self) -> Option<Song> {
        let song = self.desk.api.get::<Song>("music", NAME)?;
        serde_json::from_value(song).ok()
    }

    fn watch(&self) {
        self.writer
            .see(self.stored().into_iter().map(Into::into).collect());
    }

    /// Returns what `control` shows and what the API server has.
    fn both(&self) -> (String, String) {
        let shown = self.writer.song(NAME);
        (told(shown.as_deref()), told(self.stored().as_ref()))
    }

    fn complaints(&self) -> Vec<String> {
        let failed = self
            .writer
            .take()
            .into_iter()
            .filter(|answer| answer.song.is_none());
        failed.map(|answer| answer.complaint).collect()
    }

    /// Is somebody who writes the Song with kubectl.
    fn meddle(&self, act: impl FnOnce(&mut Value)) {
        self.desk.api.edit::<Song>("music", NAME, act);
    }
}

fn pair(shown: &str, held: &str) -> (String, String) {
    (shown.into(), held.into())
}

#[tokio::test(start_paused = true)]
async fn a_new_song_and_its_first_take() {
    let songs = songs();
    songs.create();
    songs.keep(section("A"));
    assert_eq!(songs.both(), pair(" 96 A", "nothing"));
    settle().await;
    assert_eq!(songs.both(), pair(" 96 A", " 96 A"));
    assert_eq!(songs.writer.all().len(), 1);
    songs.watch();
    assert_eq!(songs.both(), pair(" 96 A", " 96 A"));
    let state = songs.writer.0.state();
    assert!(state.songs.is_empty(), "control keeps what the watch has");
    assert_eq!(
        songs.desk.writes(),
        ["POST songs", &format!("PATCH songs/{NAME}")]
    );
    let created = &songs.desk.api.writes()[0];
    assert_eq!(
        created.parameter("fieldManager"),
        Some("recording-operator-keys")
    );
    assert_eq!(created.body["kind"], Song::KIND);
    assert_eq!(
        created.body["metadata"],
        json!({"name": NAME, "namespace": "music"})
    );
}

#[tokio::test(start_paused = true)]
async fn edits_keep_their_order_and_the_page_does_not_jump_back() {
    let songs = with_song().await;
    for beats in 97_i32..=110 {
        songs.edit(tempo(beats.into()));
    }
    songs.edit(title("Harbor Lights"));
    assert_eq!(songs.both(), pair("Harbor Lights 110 ", " 96 "));
    settle().await;
    // The watch still has the first version.
    assert_eq!(
        songs.both(),
        pair("Harbor Lights 110 ", "Harbor Lights 110 ")
    );
    songs.watch();
    assert_eq!(
        songs.both(),
        pair("Harbor Lights 110 ", "Harbor Lights 110 ")
    );
    assert_eq!(songs.complaints(), [""; 0]);
}

/// The second change is in the list that the edit replaces.
#[tokio::test(start_paused = true)]
async fn an_edit_after_a_conflict_keeps_both_changes() {
    let songs = with_song().await;
    songs.meddle(|song| {
        song["spec"]["title"] = json!("Harbor Lights");
        song["spec"]["sections"] = json!([{"letter": "A", "at": 0}]);
    });
    songs.keep(section("B"));
    settle().await;
    assert_eq!(
        songs.both(),
        pair("Harbor Lights 96 A B", "Harbor Lights 96 A B")
    );
    let asked: Vec<_> = songs
        .desk
        .api
        .asked()
        .iter()
        .map(|a| a.method.clone())
        .collect();
    assert_eq!(asked, ["POST", "PATCH", "GET", "PATCH"]);
}

#[tokio::test(start_paused = true)]
async fn an_edit_leaves_alone_what_this_program_does_not_know() {
    let songs = with_song().await;
    songs.meddle(|song| {
        song["spec"]["future"] = json!("field");
        song["spec"]["title"] = json!("Harbor Lights");
        song["metadata"]["labels"] = json!({"mine": "yes"});
    });
    songs.watch();
    songs.edit(title(""));
    settle().await;
    let song = songs.desk.api.get::<Song>("music", NAME).unwrap();
    assert_eq!(song["spec"]["future"], "field");
    assert_eq!(song["metadata"]["labels"]["mine"], "yes");
    assert!(song["spec"].get("title").is_none());
}

#[tokio::test(start_paused = true)]
async fn each_edit_has_its_answer() {
    let songs = songs();
    songs.create();
    songs.edit(tempo(480.0));
    songs.keep(section("A"));
    settle().await;
    let answers = songs.writer.take().into_iter();
    let told: Vec<_> = answers.map(|a| (a.id, told(a.song.as_deref()))).collect();
    let want = [(1, " 96 "), (2, " 480 "), (3, " 480 A")];
    assert_eq!(told, want.map(|(id, song)| (id, song.to_owned())));
}

#[tokio::test(start_paused = true)]
async fn an_edit_that_changes_nothing_sends_nothing() {
    let songs = with_song().await;
    songs.edit(tempo(96.0));
    settle().await;
    assert_eq!(songs.desk.writes(), ["POST songs"]);
    assert_eq!(songs.complaints(), [""; 0]);
}

#[tokio::test(start_paused = true)]
async fn a_lost_answer_makes_no_edit_twice() {
    let songs = with_song().await;
    songs.desk.api.answer(|_| Reply::Lost);
    songs.keep(section("A"));
    settle().await;
    songs.watch();
    assert_eq!(songs.both(), pair(" 96 A", " 96 A"));
    wait(Span::seconds(5)).await;
    songs.desk.api.recover();
    wait(Span::seconds(1)).await;
    assert_eq!(songs.both(), pair(" 96 A", " 96 A"));
    assert_eq!(songs.writer.trouble(NAME), "");
    assert_eq!(songs.desk.writes().len(), 2);
}

#[tokio::test(start_paused = true)]
async fn a_lost_answer_does_not_lose_a_new_song() {
    let songs = songs();
    songs.desk.api.answer(|_| Reply::Lost);
    songs.create();
    songs.keep(section("A"));
    wait(Span::seconds(5)).await;
    songs.desk.api.recover();
    wait(Span::seconds(1)).await;
    assert_eq!(songs.both(), pair(" 96 A", " 96 A"));
    assert_eq!(songs.complaints(), [""; 0]);
}

#[tokio::test(start_paused = true)]
async fn the_edit_of_a_take_survives_an_api_server_that_is_away() {
    let songs = with_song().await;
    songs.desk.api.answer(|_| Reply::Broken);
    songs.edit(title("Harbor Lights"));
    songs.keep(section("A"));
    songs.edit(tempo(120.0));
    assert_eq!(songs.both(), pair("Harbor Lights 120 A", " 96 "));
    wait(KEY_TIME).await;
    assert_eq!(songs.both(), pair(" 96 A", " 96 "));
    assert_eq!(songs.complaints(), [NO_ANSWER; 2]);
    wait(Span::minutes(10)).await;
    let trouble = "Your take isn't in the song yet. Can't reach the cluster";
    assert_eq!(songs.writer.trouble(NAME), trouble);
    songs.desk.api.recover();
    wait(Span::seconds(5)).await;
    assert_eq!(songs.both(), pair(" 96 A", " 96 A"));
    assert_eq!(songs.complaints(), [""; 0]);
    assert_eq!(songs.writer.trouble(NAME), "");
    assert_eq!(
        songs.desk.logs().len(),
        2,
        "one for the title and one for the take"
    );
}

/// A new song during an outage waits for as long as its take does.
#[tokio::test(start_paused = true)]
async fn a_song_waits_for_an_api_server_when_it_has_a_take() {
    let cases: [(Option<Span>, &str, &str, &[&str]); 2] = [
        (None, " 96 A", " 96 A", &[]),
        (Some(KEY_TIME), "nothing", "nothing", &[NO_ANSWER; 2]),
    ];
    for (limit, shown, held, failures) in cases {
        let songs = songs();
        songs.desk.api.answer(|_| Reply::Broken);
        songs.create();
        wait(Span::seconds(1)).await;
        songs.write(2, section("A"), limit);
        wait(Span::seconds(10)).await;
        assert_eq!(songs.both(), pair(shown, "nothing"));
        songs.desk.api.recover();
        wait(Span::seconds(10)).await;
        assert_eq!(songs.both(), pair(shown, held));
        assert_eq!(songs.complaints(), failures);
    }
}

#[tokio::test(start_paused = true)]
async fn a_refused_edit() {
    let songs = with_song().await;
    songs.desk.api.answer(|_| Reply::Refused {
        status: 422,
        reason: "Invalid",
        message: "Song Harbor Lights is invalid".into(),
    });
    songs.edit(title("Harbor Lights"));
    songs.keep(section("A"));
    wait(Span::seconds(1)).await;
    assert_eq!(songs.both(), pair(" 96 A", " 96 "));
    let why = "the API server answered 422 Unprocessable Entity";
    assert_eq!(songs.complaints(), [format!("That didn't work: {why}")]);
    let trouble = format!("Your take couldn't be added to the song: {why}");
    assert_eq!(songs.writer.trouble(NAME), trouble);
    // Somebody can type a password into a title.
    assert!(!songs.desk.logs().concat().contains("Harbor"));
    songs.desk.api.recover();
    wait(Span::seconds(5)).await;
    assert_eq!(songs.both(), pair(" 96 A", " 96 A"));
}

/// Somebody can type a password into a title, and the API server says it again.
#[tokio::test(start_paused = true)]
async fn no_refusal_repeats_what_somebody_typed() {
    for (status, reason) in [
        (403, "Forbidden"),
        (422, "Invalid"),
        (429, "TooManyRequests"),
        (500, "InternalError"),
    ] {
        let songs = with_song().await;
        songs.desk.api.answer(move |_| Reply::Refused {
            status,
            reason,
            message: "Song x is invalid: spec.title: Invalid value: Harbor Lights".into(),
        });
        songs.edit(title("Harbor Lights"));
        wait(KEY_TIME + KEY_TIME).await;
        let mut said = songs.complaints();
        said.extend(songs.desk.logs());
        assert_eq!(said.len(), 2, "{status}: {said:?}");
        assert!(!said.concat().contains("Harbor"), "{status}: {said:?}");
    }
}

#[tokio::test(start_paused = true)]
async fn a_song_that_somebody_deleted() {
    for is_made_again in [false, true] {
        let songs = with_song().await;
        songs.desk.api.answer(|_| Reply::Broken);
        songs.keep(section("A"));
        settle().await;
        songs.desk.api.delete::<Song>("music", NAME);
        if is_made_again {
            songs.desk.api.put::<Song>(new_song());
        }
        songs.desk.api.recover();
        wait(Span::seconds(1)).await;
        let want = SongAnswer {
            id: 3,
            song: None,
            gone: true,
            complaint: GONE.into(),
        };
        assert_eq!(songs.writer.take(), [want]);
        assert_eq!(songs.desk.writes().len(), 2, "again: {is_made_again}");
    }
}

#[tokio::test(start_paused = true)]
async fn the_watch_shows_the_end_of_a_song() {
    let songs = with_song().await;
    songs.edit(tempo(120.0));
    settle().await;
    songs.writer.see(Vec::new());
    assert_eq!(songs.both(), pair("nothing", " 120 "));
}

#[tokio::test(start_paused = true)]
async fn a_name_that_another_song_has() {
    let songs = songs();
    songs.desk.api.put::<Song>(new_song());
    songs.create();
    songs.edit(tempo(120.0));
    settle().await;
    let taken = format!(
        "That didn't work: the API server refused the Song {NAME}: another Song has that name"
    );
    assert_eq!(songs.complaints(), [taken.clone(), taken]);
    assert_eq!(songs.both(), pair("nothing", " 96 "));
}

/// A write that is on its way when the pod ends still arrives, and `control` ends also when the
/// API server is away.
#[tokio::test(start_paused = true)]
async fn control_ends_during_an_edit() {
    for (reply, held) in [
        (Reply::Late(std::time::Duration::from_secs(2)), " 96 A"),
        (Reply::Broken, " 96 "),
        (Reply::Never, " 96 "),
    ] {
        let songs = with_song().await;
        let given = reply.clone();
        songs.desk.api.answer(move |_| given.clone());
        songs.keep(section("A"));
        settle().await;
        let began = songs.desk.clock.now();
        songs.desk.underway.end().await;
        assert!(
            songs.desk.clock.now() - began <= Span::seconds(5),
            "{reply:?}"
        );
        assert_eq!(songs.both(), pair(" 96 A", held), "{reply:?}");
    }
}

/// Somebody else changed the list, and the watch is late.
#[tokio::test(start_paused = true)]
async fn a_section_goes_into_the_list_of_the_moment() {
    let songs = with_song().await;
    songs.meddle(|song| song["spec"]["sections"] = json!([{"letter": "A", "at": 0}]));
    songs.keep(section("B"));
    settle().await;
    assert_eq!(songs.both(), pair(" 96 A B", " 96 A B"));
    let late = std::time::Duration::from_secs(2);
    songs.desk.api.answer(move |asked| match asked.is_write() {
        true => Reply::Late(late),
        false => Reply::Usual,
    });
    songs.keep(section("C"));
    settle().await;
    songs.watch();
    settle().await;
    songs.watch();
    wait(Span::seconds(3)).await;
    assert_eq!(songs.both(), pair(" 96 A B C", " 96 A B C"));
}
