// Where the cards stand and what is on them, read from the frame's own
// pixels. These frames are 1920 by 1080, so a pixel is a canvas unit.
use super::*;
use crate::scrim::testing::trickplay;

const FULL: Size = Size::new(1920.0, 1080.0);
/// The outer edges of every card, and the least room around one.
const EDGES: (u32, u32) = (72, 1848);
const ROOM: u32 = 24;

/// The relative luminance of a colour, and the contrast of two of them, as
/// WCAG defines them.
fn luminance([red, green, blue]: [f32; 3]) -> f32 {
    let linear = |channel: f32| match channel <= 0.04045 {
        true => channel / 12.92,
        false => ((channel + 0.055) / 1.055).powf(2.4),
    };
    0.2126 * linear(red) + 0.7152 * linear(green) + 0.0722 * linear(blue)
}

fn contrast(one: [f32; 3], other: [f32; 3]) -> f32 {
    let (one, other) = (luminance(one), luminance(other));
    (one.max(other) + 0.05) / (one.min(other) + 0.05)
}

fn channels(color: Color) -> [f32; 3] {
    [color.r, color.g, color.b]
}

impl Frame {
    /// Whether the card's own fill is at this pixel.
    fn on_card(&self, x: u32, y: u32) -> bool {
        self.0.get_pixel(x, y).0 == [0x0D, 0x0E, 0x11, 0xFF]
    }

    /// The first and the last column of card on row `y`.
    fn columns(&self, y: u32) -> (u32, u32) {
        let mut on = (0..self.0.width()).filter(|x| self.on_card(*x, y));
        let first = on.next().unwrap_or_else(|| panic!("no card on row {y}"));
        (first, on.next_back().unwrap_or(first))
    }

    /// The first and the last row, inside `rows`, of card in column `x`.
    fn rows(&self, x: u32, rows: std::ops::Range<u32>) -> (u32, u32) {
        let mut on = rows.clone().filter(|y| self.on_card(x, *y));
        let first = on.next().unwrap_or_else(|| panic!("no card in {rows:?}"));
        (first, on.next_back().unwrap_or(first))
    }

    /// The first and the last row, inside the box, with ink on it.
    fn ink(&self, x: std::ops::Range<u32>, y: std::ops::Range<u32>) -> (u32, u32) {
        let inked = |y: &u32| x.clone().any(|x| self.0.get_pixel(x, *y)[1] > 120);
        let mut rows = y.filter(inked);
        let first = rows.next().expect("ink in the box");
        (first, rows.next_back().unwrap_or(first))
    }
}

const ITEM: &str = r#"{"title":"The Harbor Bell","appearances":"spans.json",
    "contributors":"people","marks":[{"kind":"intro","start":1190,"end":1290}]}"#;

fn cast(people: &[&str]) -> Message {
    let named: serde_json::Map<String, serde_json::Value> = people
        .iter()
        .map(|name| {
            let person = json!({"name": name, "character": "The Keeper", "born": "1895-10-04"});
            (name.to_string(), person)
        })
        .collect();
    let spans = json!({"format": "liken.sh/appearances/spans/v1", "released": "1926-12-31",
        "people": named, "spans": [{"start": 1190, "end": 1210, "people": people}]});
    Message::Cast(1, Spans::parse(&spans.to_string()))
}

fn summoned(messages: Vec<Message>) -> Overlay {
    let mut overlay = Overlay::on(FULL);
    overlay.send(present(ITEM));
    overlay.press(&["summon"]);
    for message in messages {
        overlay.send(message);
    }
    overlay
}

fn volume() -> Message {
    words(&["volume-changed", "0.4", "no", "yes"])
}

/// Every card sticks out by the same amount past the margin that the words
/// line up on. A card of the cast row sticks out less, because its portrait
/// is on that margin.
#[tokio::test]
async fn every_card_ends_on_the_same_two_columns() {
    let risen = || vec![block("next", OFFER), property("time-pos", json!(5940.0))];
    let cases: [(&str, Vec<Message>, u32, bool); 4] = [
        ("the skip button", vec![], 833, true),
        ("the volume", vec![volume()], 223, false),
        ("the up-next chip", vec![block("next", OFFER)], 833, false),
        ("the up-next card", risen(), 700, false),
    ];
    for (name, messages, row, left) in cases {
        let columns = summoned(messages).frame().columns(row);
        let (at, want) = match left {
            true => (columns.0, EDGES.0),
            false => (columns.1 + 1, EDGES.1),
        };
        // A round end is a few pixels short of its edge on most rows.
        assert!(at.abs_diff(want) <= 2, "{name}: {at}, want {want}");
    }
}

/// A row through the portraits of the cast row.
const PEOPLE: u32 = 750;

/// Each person is on a card of their own, and the film shows between two of
/// them.
#[tokio::test]
async fn each_person_in_the_cast_row_has_a_card_of_their_own() {
    let frame = summoned(vec![cast(&["Jules Hart", "Lee Reed", "Ira Cole"])]).frame();
    let gaps = (88..1300)
        .map(|x| frame.0.get_pixel(x, PEOPLE)[3] < 255)
        .collect::<Vec<_>>();
    let cards = gaps.chunk_by(|one, other| one == other);
    let cards = cards.filter(|run| !run[0]).count();
    assert_eq!(cards, 3);
}

/// The card that the screen's edge cuts off hides the film under it as the
/// others do, and what is on it is dim.
#[tokio::test]
async fn the_cast_card_at_the_edge_is_solid() {
    let people = ["Jules Hart", "Lee Reed", "Ira Cole", "Max Dune", "Kit Lowe"];
    let frame = summoned(vec![cast(&people)]).frame();
    assert!(frame.on_card(1900, PEOPLE), "the film shows through");
    let portrait = |x| frame.0.get_pixel(x, PEOPLE)[1];
    assert!(portrait(1620) < portrait(1244), "the portrait is as bright");
}

/// The cards are all that the cast row draws, and they stay inside the
/// bottom band, so the film's subtitles, which rise above the band, are
/// clear of them.
#[tokio::test]
async fn the_cast_row_draws_nothing_above_its_cards() {
    let above = |messages| {
        let band = crate::scrim::BOTTOM_START as u32;
        let frame = summoned(messages).frame();
        let (top, _) = frame.rows(140, band..880);
        (top, frame.crop(0, 450, 1920, top - 450))
    };
    let (top, with) = above(vec![cast(&["Jules Hart"])]);
    let without = summoned(vec![]).frame().crop(0, 450, 1920, top - 450);
    assert!(with == without, "something is above the cards at {top}");
}

/// The room between two cards, and between a card and a line of text.
#[tokio::test]
async fn no_card_crowds_its_neighbour() {
    let frame = summoned(vec![cast(&["Jules Hart"]), volume()]).frame();
    let (_, people) = frame.rows(92, 560..800);
    let (skip, skip_ends) = frame.rows(110, people + 4..880);
    assert!(skip - people > ROOM, "cast {people}, skip {skip}");
    let time = frame.ink(420..520, skip_ends + 4..914).0;
    assert!(time - skip_ends > ROOM, "skip {skip_ends}, time {time}");
    let ends = frame.ink(1700..1824, 130..182).1;
    let (volume, _) = frame.rows(1750, 170..300);
    assert!(volume - ends > ROOM, "end time {ends}, volume {volume}");
}

/// The cast row stops short of the up-next card, however many are in it.
#[tokio::test]
async fn a_full_cast_row_keeps_clear_of_the_up_next_card() {
    let people = ["Jules Hart", "Lee Reed", "Ira Cole", "Max Dune", "Kit Lowe"];
    let mut overlay = summoned(vec![block("next", OFFER), cast(&people)]);
    overlay.send(property("time-pos", json!(5940.0)));
    overlay.send(property("time-pos", json!(1200.0)));
    let limit = overlay.display.upnext.left(&overlay.display.canvas) as u32;
    let frame = overlay.frame();
    let ends = (0..limit)
        .rev()
        .find(|x| frame.on_card(*x, PEOPLE))
        .unwrap();
    assert!(limit - ends > ROOM, "cast {ends}, up next {limit}");
}

/// A person who has just left the scene is dimmed in the picture alone, so
/// each line of words reads as it did.
#[tokio::test]
async fn a_person_who_has_left_keeps_their_words() {
    let mut overlay = summoned(vec![cast(&["Jules Hart"])]);
    let words = |frame: &Frame| frame.crop(165, 660, 250, 110);
    let portrait = |frame: &Frame| frame.0.get_pixel(120, 730)[1];
    let present = overlay.frame();
    overlay.send(property("time-pos", json!(1217.0)));
    let left = overlay.frame();
    assert!(present.has_text(165, 660, 250, 110));
    assert!(words(&left) == words(&present), "the words changed");
    assert!(
        portrait(&left) < portrait(&present),
        "the portrait is as bright"
    );
}

/// The words and the quiet words on a card.
#[test]
fn every_ink_reads_on_a_card() {
    let card = channels(theme::color::card());
    for (name, ink) in [
        ("text", theme::color::text()),
        ("muted", theme::color::muted()),
        ("quiet", theme::color::QUIET),
    ] {
        let ratio = contrast(channels(ink), card);
        assert!(ratio >= 7.0, "{name}: {ratio}");
    }
}

/// Over a white scene whose thumbnail is read, the quiet words still have
/// the contrast that small text needs.
#[tokio::test]
async fn quiet_words_read_over_a_white_scene() {
    let dir = trickplay("white-words");
    dir.fill(255);
    let mut overlay = Overlay::on(FULL);
    overlay.play(&dir);
    overlay.press(&["summon"]);
    overlay.read_thumbnails();
    let frame = overlay.frame();
    for (name, row) in [
        ("the clock", 110),
        ("the end time", 155),
        ("the chapter and the time left", 950),
        ("the strip", 1014),
    ] {
        let ground = 1.0 - f32::from(frame.0.get_pixel(40, row)[3]) / 255.0;
        let ratio = contrast(channels(theme::color::QUIET), [ground; 3]);
        assert!(ratio >= 4.5, "{name}: {ratio}");
    }
}

/// With the focus elsewhere the playhead is one solid colour, though the
/// filled bar ends under its middle.
#[tokio::test]
async fn the_playhead_is_solid_wherever_the_focus_is() {
    let mut overlay = summoned(vec![]);
    let head = 96 + 1728 / 5;
    for keys in [&[][..], &["down"], &["down"]] {
        overlay.press(keys);
        let frame = overlay.frame();
        let at = |x: u32| frame.0.get_pixel(x, 928).0;
        assert_eq!(at(head - 7), at(head + 7), "after {keys:?}");
        assert_eq!(at(head)[3], 255, "after {keys:?}");
    }
}

/// The unplayed bar has a dark edge, which shows it on a white scene.
#[tokio::test]
async fn the_unplayed_bar_stands_on_a_dark_edge() {
    let frame = summoned(vec![]).frame();
    let column: Vec<[u8; 4]> = (900..956).map(|y| frame.0.get_pixel(1700, y).0).collect();
    let edges = column.iter().filter(|pixel| **pixel == [0, 0, 0, 255]);
    assert!(edges.count() >= 4, "{column:?}");
    let track = frame.0.get_pixel(1700, 928).0;
    assert!(track[1] > 80 && track[3] == 255, "{track:?}");
    // The bar ends where the words above and below it end.
    assert_eq!(frame.0.get_pixel(1822, 928).0, track);
}

/// The next work's picture is cut to the card's round corners.
#[tokio::test]
async fn the_up_next_picture_has_the_cards_corners() {
    let dir = trickplay("next-art");
    let picture = std::path::Path::new(dir.path()).join("art.png");
    image::RgbImage::from_pixel(880, 496, image::Rgb([200; 3]))
        .save(&picture)
        .unwrap();
    let mut overlay = Overlay::on(FULL);
    overlay.send(message("summon"));
    let offer = json!({"title": "The Long Tide", "art": picture}).to_string();
    overlay.display.upnext.receive(&offer);
    for job in overlay.display.sync_art() {
        overlay.send(Message::Art(job.run()));
    }
    overlay.send(property("time-pos", json!(5940.0)));
    let frame = overlay.frame();
    let grey = |x: u32, y: u32| frame.0.get_pixel(x, y)[0] > 150;
    let left = EDGES.1 - 440;
    let top = crate::upnext::CARD_TOP as u32;
    assert!(grey(left + 40, top + 4), "no picture");
    for x in [left + 1, EDGES.1 - 2] {
        assert!(!grey(x, top + 2), "a square corner at {x}");
        assert!(grey(x, top + 62), "the picture stops short at {x}");
    }
}
