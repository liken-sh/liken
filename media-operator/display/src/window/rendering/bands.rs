// What the scrims put on the screen, read from the frame's own pixels.
// The film is under this window, so a pixel's alpha is how much of the film
// it hides, and the column at `FREE` has no text, bar, or card at any
// state, so it shows the bands alone.
use super::*;
use crate::scrim::testing::{Trickplay, trickplay};

const FREE: u32 = 24;
/// The most of the film that a band hides, in 255ths.
const CAP: u8 = 158;

impl Frame {
    fn shade(&self) -> Vec<u8> {
        (0..HEIGHT).map(|y| self.0.get_pixel(FREE, y)[3]).collect()
    }

    fn alpha(&self, x: u32, y: u32) -> u8 {
        self.0.get_pixel(x, y)[3]
    }
}

impl Overlay {
    /// Runs the readings of the thumbnails that the display asked for, and
    /// gives it their answers.
    pub(super) fn read_thumbnails(&mut self) {
        while let Some(reading) = self.display.readings.pop() {
            let message = reading.run();
            let _ = self.display.update(message);
        }
        settle(&mut self.display);
    }

    /// A summoned overlay over a film whose thumbnails are all `grey`.
    async fn over(grey: u8, dir: &Trickplay) -> Self {
        let mut overlay = Self::new().await;
        dir.fill(grey);
        overlay.play(dir);
        let _ = overlay.display.update(message("summon"));
        overlay.read_thumbnails();
        overlay
    }

    pub(super) fn play(&mut self, dir: &Trickplay) {
        self.send(present(&format!(
            r#"{{"title":"The Harbor Bell","trickplay":"{}"}}"#,
            dir.path()
        )));
    }
}

/// Each band is black, darkest at its own edge of the screen, and falls to
/// nothing with no step, and the middle of the film is clear.
#[tokio::test]
async fn two_black_bands_leave_the_middle_of_the_film_clear() {
    let mut overlay = Overlay::new().await;
    overlay.press(&["summon"]);
    let frame = overlay.frame();
    let shade = frame.shade();
    let (top, bottom) = (&shade[..270], &shade[270..]);
    assert!(top[0] > 100 && bottom[269] > 100, "{shade:?}");
    assert!(shade[215..320].iter().all(|alpha| *alpha == 0), "{shade:?}");
    // The dither moves a pixel by a level either way.
    assert!(top.windows(2).all(|pair| pair[1] <= pair[0] + 2));
    assert!(bottom.windows(2).all(|pair| pair[1] + 2 >= pair[0]));
    assert!(shade.windows(2).all(|pair| pair[0].abs_diff(pair[1]) <= 4));
    assert!((0..HEIGHT).all(|y| frame.0.get_pixel(FREE, y).0[..3] == [0, 0, 0]));
}

/// Whatever else is open, the bands are the same bands.
#[tokio::test]
async fn nothing_that_opens_adds_a_second_shade() {
    let cases: [(&str, Vec<Message>); 4] = [
        ("the cast row", vec![cast()]),
        (
            "the volume",
            vec![words(&["volume-changed", "0.4", "no", "yes"])],
        ),
        ("the up-next chip", vec![block("next", OFFER)]),
        (
            "the up-next card",
            vec![block("next", OFFER), property("time-pos", json!(5940.0))],
        ),
    ];
    let mut plain = Overlay::new().await;
    plain.press(&["summon"]);
    let want = plain.frame().shade();
    for (name, messages) in cases {
        let mut overlay = Overlay::new().await;
        overlay.send(present(
            r#"{"title":"The Harbor Bell","appearances":"spans.json","contributors":"people"}"#,
        ));
        overlay.press(&["summon"]);
        for message in messages {
            overlay.send(message);
        }
        assert_eq!(overlay.frame().shade(), want, "with {name}");
    }
}

fn cast() -> Message {
    Message::Cast(
        1,
        Spans::parse(
            r#"{"format":"liken.sh/appearances/spans/v1",
                "people":{"a":{"name":"Jules Hart"}},
                "spans":[{"start":1190,"end":1210,"people":["a"]}]}"#,
        ),
    )
}

/// Every card hides the film under it whole, so no shade shows through it.
#[tokio::test]
async fn a_card_is_solid() {
    type Case = (&'static str, Vec<Message>, (u32, u32));
    let cases: [Case; 4] = [
        ("the cast row", vec![message("summon"), cast()], (190, 390)),
        (
            "the cast row after its last person has gone",
            vec![
                message("summon"),
                cast(),
                property("time-pos", json!(1215.0)),
            ],
            (190, 390),
        ),
        (
            "the volume",
            vec![words(&["volume-changed", "0.4", "no", "yes"])],
            (730, 111),
        ),
        (
            "the up-next card",
            vec![block("next", OFFER), property("time-pos", json!(5940.0))],
            (900, 390),
        ),
    ];
    for (name, messages, (x, y)) in cases {
        let mut overlay = Overlay::new().await;
        overlay.send(present(
            r#"{"title":"The Harbor Bell","appearances":"spans.json","contributors":"people"}"#,
        ));
        for message in messages {
            overlay.send(message);
        }
        assert_eq!(overlay.frame().alpha(x, y), 255, "{name}");
    }
}

/// The track panel is one solid card, and the film around it is clear: no
/// band, no title line, and no clock.
#[tokio::test]
async fn an_open_track_panel_stands_alone_on_a_clear_film() {
    let mut overlay = Overlay::new().await;
    overlay.send(present(r#"{"title":"The Harbor Bell","year":1926}"#));
    overlay.press(&["summon", "down", "down", "select"]);
    let frame = overlay.frame();
    assert_eq!(frame.alpha(480, 500), 255);
    let outside: Vec<u32> = (0..HEIGHT).filter(|y| frame.alpha(200, *y) > 0).collect();
    assert!(outside.is_empty(), "the film is shaded at rows {outside:?}");
    assert!((0..WIDTH).all(|x| (0..250).all(|y| frame.alpha(x, y) == 0)));

    overlay.press(&["back"]);
    assert!(overlay.frame().shade()[0] > 100, "the band did not return");
}

/// The bands are as strong as the scene needs: none over a dark one, and at
/// most the cap over white.
#[tokio::test]
async fn the_bands_follow_the_scenes_brightness() {
    let cases = [
        ("black", 0, 0..=0),
        ("dark", 60, 0..=0),
        ("bright", 170, 100..=125),
        ("white", 255, 155..=CAP + 1),
    ];
    let dir = trickplay("brightness");
    for (name, grey, want) in cases {
        let shade = Overlay::over(grey, &dir).await.frame().shade();
        for edge in [shade[0], shade[HEIGHT as usize - 1]] {
            assert!(want.contains(&edge), "{name}: {edge}, want {want:?}");
        }
    }
}

/// While the overlay is up the bands never lighten, and they darken slowly.
#[tokio::test]
async fn the_bands_hold_and_only_darken_slowly() {
    let dir = trickplay("hold");
    let mut overlay = Overlay::over(170, &dir).await;
    let held = overlay.frame().shade()[0];

    dir.fill(0);
    overlay.play_on(1300.0);
    overlay.read_thumbnails();
    assert_eq!(overlay.frame().shade()[0], held, "over a dark scene");

    dir.fill(255);
    overlay.play_on(1400.0);
    let reading = overlay.display.readings.pop().expect("a reading");
    let _ = overlay.display.update(reading.run());
    let _ = overlay.display.update(Message::Tick);
    let next = overlay.frame().shade()[0];
    assert!(next.abs_diff(held) <= 1, "{held} to {next} in one frame");
    settle(&mut overlay.display);
    assert!(overlay.frame().shade()[0] > held + 20);
}

impl Overlay {
    /// Moves the film to `at`, which is on another sheet.
    fn play_on(&mut self, at: f64) {
        let _ = self.display.update(property("time-pos", json!(at)));
    }
}

/// The sheet is read before the summon, so the bands reach the scene's
/// strength with the overlay's own fade.
#[tokio::test]
async fn a_summon_has_its_answer_at_once() {
    let dir = trickplay("ahead");
    dir.fill(170);
    let mut overlay = Overlay::new().await;
    overlay.play(&dir);
    overlay.read_thumbnails();
    let _ = overlay.display.update(message("summon"));
    assert!(
        overlay.display.readings.is_empty(),
        "the summon reads a sheet"
    );
    for _ in 0..15 {
        let _ = overlay.display.update(Message::Tick);
    }
    let shade = overlay.frame().shade()[0];
    assert!((100..=125).contains(&shade), "{shade} after 250 ms");
}

/// A summon after the overlay has gone reads the scene afresh.
#[tokio::test]
async fn the_next_summon_starts_from_the_new_scene() {
    let dir = trickplay("afresh");
    let mut overlay = Overlay::over(255, &dir).await;
    overlay.send(Message::Hide(overlay.display.idle.armed.unwrap()));
    assert!(overlay.frame().clear());

    dir.fill(0);
    overlay.play_on(1300.0);
    let _ = overlay.display.update(message("summon"));
    overlay.read_thumbnails();
    assert_eq!(overlay.frame().shade()[0], 0);
}
