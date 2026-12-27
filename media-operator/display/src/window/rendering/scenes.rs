// How the bands and the words follow a film whose scenes, thumbnails, item,
// and window change under them.
use super::*;
use crate::scrim::testing::{Trickplay, trickplay};

/// The darkest that a band is over white, and over a scene that is not read.
const WHITE: u8 = 158;
const GUESS: u8 = 127;

impl Overlay {
    fn at(&mut self, second: f64) {
        let _ = self.display.update(property("time-pos", json!(second)));
    }

    /// Answers the readings that are waiting, and those that an answer asks
    /// for, and returns how many.
    fn answer(&mut self) -> usize {
        let mut count = 0;
        while let Some(reading) = self.display.readings.pop() {
            let _ = self.display.update(reading.run());
            count += 1;
            assert!(count < 50, "endless reading");
        }
        count
    }

    /// The alpha of the top band once everything is still.
    fn band(&mut self) -> u8 {
        settle(&mut self.display);
        self.frame().0.get_pixel(24, 0)[3]
    }
}

fn near(alpha: u8, want: u8) -> bool {
    alpha.abs_diff(want) <= 1
}

fn full(grey: u8, name: &str) -> Trickplay {
    let dir = trickplay(name);
    dir.fill(grey);
    dir
}

fn has_title(frame: &Frame) -> bool {
    frame.has_text(40, 40, 400, 60)
}

async fn with_a_panel_open(keys: &[&str]) -> Overlay {
    let mut overlay = Overlay::new().await;
    overlay.send(present(r#"{"title":"The Harbor Bell","year":1926}"#));
    overlay.send(property("pause", json!(false)));
    overlay.send(property("pause", json!(true)));
    overlay.press(keys);
    assert!(overlay.display.strip.capturing().is_some());
    overlay
}

/// The words come back with the band they read over, not before it.
#[tokio::test]
async fn the_words_return_with_their_band_when_a_panel_closes() {
    let mut overlay = with_a_panel_open(&["down", "down", "select"]).await;
    let _ = overlay.display.update(message("back"));
    for tick in 0..15 {
        let frame = overlay.frame();
        let band = frame.0.get_pixel(24, 0)[3];
        assert!(
            !has_title(&frame) || band > GUESS / 2,
            "words over a band of {band} at tick {tick}"
        );
        let _ = overlay.display.update(Message::Tick);
    }
    settle(&mut overlay.display);
    assert!(has_title(&overlay.frame()), "the words did not return");
}

/// A film that resumes with a panel open takes the panel away and shows
/// nothing else.
#[tokio::test]
async fn a_resume_with_a_panel_open_shows_no_words() {
    let mut overlay = with_a_panel_open(&["down", "down", "select"]).await;
    let _ = overlay.display.update(property("pause", json!(false)));
    for tick in 0..40 {
        assert!(!has_title(&overlay.frame()), "words at tick {tick}");
        let _ = overlay.display.update(Message::Tick);
    }
    assert!(overlay.frame().clear());
}

/// A sheet that is not there is asked for once, not at each thumbnail. The
/// counts are of the reads after the film's first: past the end for the
/// short film, none with no directory, and for the broken sheet that one,
/// the one after it, and the end.
#[tokio::test]
async fn what_cannot_be_read_is_asked_for_once() {
    let short = full(100, "past-the-last");
    let broken = full(100, "broken");
    broken.spoil(33);
    for (name, path, at, sheets) in [
        ("a film longer than its sheets", short.path(), 1500, 1),
        ("no directory", "/nowhere", 1500, 0),
        ("one broken sheet", broken.path(), 1320, 3),
    ] {
        let mut overlay = Overlay::new().await;
        overlay.send(present(&format!(
            r#"{{"title":"The Harbor Bell","trickplay":"{path}"}}"#
        )));
        overlay.answer();
        let mut reads = 0;
        for second in at..at + 39 {
            overlay.at(f64::from(second));
            reads += overlay.answer();
        }
        for second in 1500..2100 {
            overlay.at(f64::from(second));
            reads += overlay.answer();
        }
        assert_eq!(reads, sheets, "{name}");
    }
}

/// A broken sheet hides the scenes on it and no others.
#[tokio::test]
async fn the_sheet_after_a_broken_one_is_read() {
    let dir = full(255, "after-broken");
    dir.spoil(33);
    let mut overlay = Overlay::new().await;
    overlay.play(&dir);
    for second in [1330.0, 1370.0] {
        overlay.at(second);
        overlay.answer();
    }
    overlay.press(&["summon"]);
    let band = overlay.band();
    assert!(near(band, WHITE), "{band}");
}

/// One read runs at a time for a film, and a read that never ends does not
/// hold up the next film.
#[tokio::test]
async fn a_read_that_hangs_holds_up_only_its_own_film() {
    let dir = full(0, "after-a-hang");
    let mut overlay = Overlay::new().await;
    overlay.send(present(
        r#"{"title":"The Harbor Bell","trickplay":"/hung/a.trickplay"}"#,
    ));
    for second in 1201..1300 {
        overlay.at(f64::from(second));
    }
    assert_eq!(overlay.display.readings.len(), 1, "reads of one film");
    let hung = overlay.display.readings.pop().expect("the hung read");

    overlay.play(&dir);
    assert_eq!(overlay.answer(), 1, "reads of the next film");
    overlay.press(&["summon"]);
    assert_eq!(overlay.band(), 0);

    // The first film's answer comes at last, and changes nothing.
    let _ = overlay.display.update(hung.run());
    overlay.at(1301.0);
    assert_eq!(overlay.answer(), 0, "the next film was read again");
    assert_eq!(overlay.band(), 0);
}

/// A sheet of the last film that arrives late says nothing of the next one.
#[tokio::test]
async fn a_late_sheet_of_the_last_film_is_dropped() {
    let (bright, dark) = (full(255, "late"), full(0, "after-the-late-one"));
    let mut overlay = Overlay::new().await;
    overlay.play(&bright);
    let late = overlay
        .display
        .readings
        .pop()
        .expect("the first film's read");
    overlay.play(&dark);
    overlay.press(&["summon"]);
    let _ = overlay.display.update(late.run());
    let band = overlay.band();
    assert!(near(band, GUESS), "{band}");
    overlay.answer();
    assert_eq!(overlay.band(), 0);
}

/// The next film starts from its own scene, though the overlay stays up.
#[tokio::test]
async fn the_next_film_does_not_keep_the_last_ones_strength() {
    let (bright, dark) = (full(255, "first-film"), full(0, "second-film"));
    let mut overlay = Overlay::new().await;
    overlay.play(&bright);
    overlay.answer();
    overlay.press(&["summon"]);
    let band = overlay.band();
    assert!(near(band, WHITE), "{band}");
    overlay.play(&dark);
    overlay.answer();
    assert_eq!(overlay.band(), 0);
}

/// The strength for a scene that cannot be read is a guess, and the first
/// scene that can be read replaces it.
#[tokio::test]
async fn a_scene_that_is_read_replaces_the_guess() {
    let dir = full(0, "after-a-guess");
    let mut overlay = Overlay::new().await;
    overlay.at(1500.0);
    overlay.play(&dir);
    overlay.answer();
    overlay.press(&["summon"]);
    let band = overlay.band();
    assert!(near(band, GUESS), "{band}");
    overlay.at(1300.0);
    overlay.answer();
    assert_eq!(overlay.band(), 0);
}

/// The last seconds of a film are nearest a thumbnail that no sheet has, so
/// they take the last one that there is.
#[tokio::test]
async fn the_end_of_the_film_has_its_last_thumbnail() {
    let dir = full(255, "the-end");
    let mut overlay = Overlay::new().await;
    overlay.send(property("duration", json!(1440.0)));
    overlay.at(1438.0);
    overlay.play(&dir);
    overlay.answer();
    overlay.press(&["summon"]);
    let band = overlay.band();
    assert!(near(band, WHITE), "{band}");
}

/// The column of the next work waits until an open panel closes.
#[tokio::test]
async fn the_next_works_column_stays_off_an_open_panel() {
    let mut overlay = with_a_panel_open(&["down", "down", "select"]).await;
    overlay.send(block("next", OFFER));
    let panel = overlay.frame();
    overlay.display.upnext.step_back();
    overlay.display.upnext.column_mut().to(1.0);
    settle(&mut overlay.display);
    overlay.display.redraw();
    assert!(overlay.frame().0 == panel.0, "the column is over the panel");
    overlay.press(&["back"]);
    let column = overlay.frame();
    assert!(column.has_text(700, 200, 240, 200), "no column");
}

/// The bands cross the whole of a window that has become wider.
#[tokio::test]
async fn the_bands_fit_a_window_that_changes_size() {
    let wide = Size::new(2560.0, 1080.0);
    let mut overlay = Overlay::new().await;
    overlay.output = wide;
    overlay.send(Message::Resized(wide));
    overlay.press(&["summon"]);
    let frame = overlay.frame();
    let row = |y: u32| [24, 1280, 2559].map(|x| frame.0.get_pixel(x, y)[3]);
    for y in [0, 1079] {
        assert!(
            row(y).iter().all(|alpha| near(*alpha, GUESS)),
            "{:?}",
            row(y)
        );
    }
}

/// At a scale factor of two the bands have a row of their own for each
/// output row, and not one row drawn twice.
#[tokio::test]
async fn the_bands_are_as_fine_as_the_output() {
    let mut overlay = Overlay::new().await;
    overlay.density = 2.0;
    overlay.send(Message::Rescaled(2.0));
    overlay.press(&["summon"]);
    let frame = overlay.frame();
    let differs = |y: u32| {
        (0..64).any(|x| frame.0.get_pixel(x, 2 * y)[3] != frame.0.get_pixel(x, 2 * y + 1)[3])
    };
    let rows = (100..190).filter(|y| differs(*y)).count();
    assert!(rows > 45, "{rows} of 90 pairs of rows differ");
}
