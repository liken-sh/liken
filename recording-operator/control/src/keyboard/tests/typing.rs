//! Somebody who types fast: the key that opens a field and the first letters come before control
//! has it open.

use recording::{Layer, Recorder, Song};
use serde_json::{from_value, json};

use super::*;
use crate::chords::{HeardChords, SongChords};
use crate::clock::Going;
use crate::effects::Effect;
use crate::facts::Facts;
use crate::keys::{ESC, LEFT, N, RIGHT};
use crate::pages::Pages;

const A: u16 = 30;
const B: u16 = 48;
const L: u16 = 38;
const M: u16 = 50;
const UP: u16 = 103;

/// The pages and the keyboard.
struct Typist {
    rig: Rig,
    pages: Pages,
    facts: Facts,
}

/// Has an open song with one layer.
async fn typist() -> Typist {
    let recorder: Recorder = from_value(json!({
        "metadata": {"name": "practice"},
        "spec": {"screen": {}, "layers": {"playback": "song"}},
    }))
    .unwrap();
    let mut song = Song::default();
    song.metadata.name = "practice-2026-12-28-200100".into();
    song.metadata.uid = "5b0e".into();
    song.spec.sample_rate = 48000;
    song.spec.layers = vec![Layer {
        id: "l1".into(),
        name: "guitar ".into(),
        ..Layer::default()
    }];
    let song = Arc::new(song);
    let facts = Facts {
        now: Time::from_nanoseconds(1_797_898_502_000_000_000),
        recorder: Some(Arc::new(recorder)),
        songs: vec![Arc::clone(&song)],
        sample_rate: 48000,
        ..Facts::default()
    };
    let mut pages = Pages::default();
    pages.open_song(&facts, song);
    let typist = Typist {
        rig: rig().await,
        pages,
        facts,
    };
    typist.want();
    settle().await;
    typist
}

impl Typist {
    /// Ends a turn of control's loop.
    fn want(&self) {
        let (pages, f) = (&self.pages, &self.facts);
        let keys = &self.rig.keys;
        keys.want(&pages.id(), pages.keys(f), pages.next_field(f));
    }

    /// Lets the loop take the keys that wait.
    fn turn(&mut self) -> Vec<Effect> {
        let mut effects = vec![];
        while let Some(key) = self.rig.keys.next() {
            effects.extend(self.pages.press(&self.facts, &key));
            self.want();
        }
        effects
    }

    /// The keys that the kernel sends.
    fn mask(&self) -> Vec<u16> {
        self.rig.fake.plugged().mask.clone()
    }

    fn name(&self) -> String {
        let layers = &self.pages.song.as_ref().unwrap().view().spec.layers;
        layers[0].name.clone()
    }
}

#[tokio::test(start_paused = true)]
async fn the_letters_right_after_n_are_in_the_name() {
    let mut typist = typist().await;
    for code in [N, A, N, SPACE_BAR, B, ENTER] {
        typist.rig.fake.hit(code).await;
    }
    typist.turn();
    assert_eq!(typist.name(), "guitar an b");
}

/// Esc comes first here, so N comes too late for the song, and nobody typed for the live view.
#[tokio::test(start_paused = true)]
async fn letters_for_a_field_that_does_not_open_do_nothing() {
    let mut typist = typist().await;
    for code in [ESC, N, A, SPACE_BAR, ENTER] {
        typist.rig.fake.hit(code).await;
    }
    assert_eq!(typist.turn(), [Effect::UnloadPlayer]);
    assert_eq!(typist.pages.id(), "main");
    settle().await;
    assert_eq!(typist.mask(), typist.pages.keys(&typist.facts));
}

/// The loop hasn't seen the arrow when somebody presses N, so the field is for another row.
#[tokio::test(start_paused = true)]
async fn the_letters_right_after_an_arrow_and_n_are_in_the_name_of_that_row() {
    let mut typist = typist().await;
    let mut song = Song::clone(&typist.facts.songs[0]);
    song.spec.layers.push(Layer {
        id: "l2".into(),
        name: "bass".into(),
        ..Layer::default()
    });
    typist.pages.open_song(&typist.facts, Arc::new(song));
    typist.want();
    settle().await;
    for code in [UP, N, A, ENTER] {
        typist.rig.fake.hit(code).await;
    }
    typist.turn();
    assert_eq!(typist.name(), "guitar a");
}

#[tokio::test(start_paused = true)]
async fn the_letters_right_after_n_are_in_the_name_of_a_song_in_the_list() {
    let mut typist = typist().await;
    typist.pages = Pages::default();
    typist.want();
    settle().await;
    // The first row is for a new song.
    for code in [ENTER, DOWN] {
        typist.rig.fake.hit(code).await;
        typist.turn();
        settle().await;
    }
    for code in [N, B, A, ENTER] {
        typist.rig.fake.hit(code).await;
    }
    let effects = format!("{:?}", typist.turn());
    assert!(effects.contains(r#"Title("ba")"#), "{effects}");
}

/// The live view of a Recorder with a clock and no loop yet.
async fn typist_of_chords() -> Typist {
    let mut typist = typist().await;
    let recorder = from_value(json!({
        "metadata": {"name": "practice"},
        "spec": {"screen": {}, "clock": {"name": "desk", "beatsPerMinute": 100}},
    }));
    let recorder: Recorder = recorder.unwrap();
    typist.pages = Pages::default();
    typist.facts.clock.wanted.clone_from(&recorder.spec.clock);
    typist.facts.recorder = Some(Arc::new(recorder));
    typist.want();
    settle().await;
    typist
}

#[tokio::test(start_paused = true)]
async fn the_letters_right_after_an_arrow_are_in_the_chord() {
    for arrow in [LEFT, RIGHT] {
        let mut typist = typist_of_chords().await;
        for code in [arrow, A, M, ENTER] {
            typist.rig.fake.hit(code).await;
        }
        let effects = format!("{:?}", typist.turn());
        assert!(
            effects.contains(r#""bars": Array [String("Am")]"#),
            "{effects}"
        );
    }
}

/// Otherwise the letters wouldn't get here.
#[tokio::test(start_paused = true)]
async fn the_kernel_sends_the_keys_of_a_field_before_the_loop_opens_it() {
    for (mut typist, code) in [
        (typist().await, N),
        (typist_of_chords().await, LEFT),
        (typist_of_chords().await, RIGHT),
    ] {
        let before = typist.mask();
        typist.rig.fake.hit(code).await;
        settle().await;
        let ahead = typist.mask();
        typist.turn();
        settle().await;
        assert_ne!(ahead, before, "{code}");
        assert_eq!(ahead, typist.mask(), "{code}");
    }
}

/// The kernel sends the letters only where somebody can type them.
#[tokio::test(start_paused = true)]
async fn the_arrows_open_a_bar_only_where_there_is_one() {
    let opens = |typist: &Typist| {
        let field = typist.pages.next_field(&typist.facts);
        field.is_some_and(|field| field.by.contains(&RIGHT))
    };
    let mut typist = typist_of_chords().await;
    assert!(opens(&typist));
    typist.facts.keyboard_lost = true;
    assert!(!opens(&typist));
    typist.facts.keyboard_lost = false;
    let clock = typist.facts.clock.wanted.take();
    assert!(!opens(&typist));
    typist.facts.clock.wanted = clock;
    typist.pages.open_songs(&typist.facts);
    typist.pages.choice.clear();
    assert!(!opens(&typist));
}

/// Somebody can still be typing then, and N does nothing for a moment.
#[tokio::test(start_paused = true)]
async fn n_opens_nothing_right_after_a_field_closed_by_itself() {
    let mut typist = typist().await;
    typist.rig.fake.hit(N).await;
    typist.turn();
    typist.facts.keyboard += 1;
    typist.pages.tick(&typist.facts);
    typist.want();
    settle().await;
    let before = typist.mask();
    typist.rig.fake.hit(N).await;
    settle().await;
    assert_eq!(typist.mask(), before);
}

/// The arrows do nothing then, and a letter is for the live view.
#[tokio::test(start_paused = true)]
async fn an_arrow_opens_no_bar_while_somebody_teaches_the_loop() {
    let mut typist = typist_of_chords().await;
    typist.facts.clock.ready.status = "True".into();
    typist.facts.clock.conductor.state = Going::Stopped;
    typist.facts.chords = Some(HeardChords(vec![SongChords {
        heard_at: typist.facts.now,
        ..SongChords::default()
    }]));
    typist.rig.fake.hit(L).await;
    let effects = format!("{:?}", typist.turn());
    assert!(effects.contains("listen"), "{effects}");
    typist.want();
    settle().await;
    let before = typist.mask();
    typist.rig.fake.hit(RIGHT).await;
    settle().await;
    assert_eq!(typist.mask(), before);
}
