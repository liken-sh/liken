use super::*;
use crate::contract::Line;

const WIDE: Size = Size::new(1920., 1080.);

fn pads_of(name: &str) -> Pads {
    let path = format!("{}/testdata/{name}.json", env!("CARGO_MANIFEST_DIR"));
    let line: Line = serde_json::from_str(&std::fs::read_to_string(path).unwrap()).unwrap();
    line.page.unwrap().pads.unwrap()
}

fn warning(text: &str) -> Vec<Sentence> {
    let (text, tone) = (text.into(), Tone::Warning);
    vec![Sentence { text, tone }]
}

/// Every word that `control` can put on a square. Its own tests keep this list complete.
#[test]
fn every_word_fits_its_square_at_its_usual_size() {
    liken_iced::font::load();
    let words = include_str!("../../../../testdata/words-of-pads.txt");
    assert!(words.lines().count() > 30);
    for line in words.lines() {
        let (key, does) = line.split_once('\t').unwrap();
        let room = SQUARE.width - 2. * INSET;
        let (size, has_key) = fit(does, WORDS, room, caps::bare(key, KEY) + INSET);
        let has_key = has_key && !key.is_empty();
        assert_eq!(size, WORDS[0], "{does}");
        // These two need the place of the key, which the corner or the list of all keys has.
        let is_long = does.ends_with(", stop drums");
        assert_eq!(has_key, !key.is_empty() && !is_long, "{does}");
    }
}

/// The names of the keys beside the squares, for a page of this width.
fn places(pads: &Pads, width: f32) -> Vec<(String, usize, f32)> {
    let layout = Layout::new(Size::new(width, width * 9. / 16.));
    let shown = share(&[], pads, &layout, None).0;
    let place = |(line, hint): (usize, Placed)| (hint.keys, line, hint.x.round());
    shown.others.into_iter().map(place).collect()
}

#[test]
fn the_keys_without_a_pad_have_their_places_beside_the_squares() {
    liken_iced::font::load();
    let mut found = places(&pads_of("page-main-pads"), 1920.);
    found.sort_by_key(|(_, line, x)| (*line, *x as i32));
    let expected = [
        ("− =", 0, 1412.),
        ("r", 0, 1671.),
        ("s", 1, 1412.),
        ("/", 1, 1671.),
    ];
    assert_eq!(
        found,
        expected.map(|(keys, line, x)| (keys.to_owned(), line, x))
    );
}

#[test]
fn no_key_beside_the_squares_touches_another_one() {
    liken_iced::font::load();
    for name in [
        "page-main-pads",
        "page-song-pads",
        "page-song-pads-take",
        "page-songs-pads",
    ] {
        for size in [WIDE, Size::new(1280., 720.), Size::new(1280., 400.)] {
            let layout = Layout::new(size);
            let shown = share(&[], &pads_of(name), &layout, None).0;
            for (line, hint) in &shown.others {
                assert!(hint.x > shown.board.right() && hint.end() <= layout.right() + 1.);
                let mut same = shown.others.iter().filter(|(other, _)| other == line);
                assert!(
                    same.all(|(_, other)| other.x <= hint.x || other.x > hint.end()),
                    "{name}: {hint:?}"
                );
            }
        }
    }
}

/// A person who can't read the list of keys can't find out what the others are.
#[test]
fn more_keys_than_places_leave_the_list_of_all_keys() {
    liken_iced::font::load();
    let hint = |keys: &str| Hint {
        keys: keys.into(),
        does: "a very long name of a layer that nobody can read".into(),
        pad: None,
    };
    let others = ["− =", "m", "s", "c", "f", "esc", LIST].map(hint);
    let pads = Pads {
        others: others.into(),
        ..pads_of("page-main-pads")
    };
    let found = places(&pads, 1920.);
    assert_eq!(found.len(), 4);
    for keys in ["esc", LIST] {
        assert!(found.iter().any(|(found, ..)| found == keys), "{found:?}");
    }
}

/// What the page keeps when something is wrong: the number of lines of squares, and of keys.
fn kept(name: &str, text: &str) -> (usize, usize, Vec<Written>) {
    let layout = Layout::new(WIDE);
    let sentences = warning(text);
    let (shown, written) = share(&sentences, &pads_of(name), &layout, None);
    assert!(foot::whole(&written, &sentences), "{name}: {written:?}");
    let rows = shown.rows.iter().flatten().count();
    (rows, shown.others.len(), written)
}

const LONG: &str = "The clock can't start: the computer can't play to the mixer. Check that the mixer \
    is on and that its USB cable is in";

#[test]
fn a_warning_has_the_place_of_the_keys_and_a_long_one_the_lower_line() {
    liken_iced::font::load();
    for name in [
        "page-main-pads",
        "page-main-pads-recording",
        "page-song-pads-take",
    ] {
        let (rows, keys, written) = kept(name, "The mixer is off");
        assert_eq!((rows, keys), (2, 1), "{name}");
        assert!(written[0].at.x > 1400.);
        let (rows, keys, written) = kept(name, LONG);
        assert_eq!((rows, keys), (1, 1), "{name}");
        assert!(written[0].at.y > WIDE.height - TOP + SQUARE.height);
    }
}

/// A hit of it ends the recording, so a person has to see it.
#[test]
fn no_warning_hides_the_pad_that_ends_a_recording() {
    liken_iced::font::load();
    let layout = Layout::new(WIDE);
    let has_ends = |shown: &Shown| {
        let mut squares = shown.rows.iter().flatten().flatten();
        squares.any(|square| square.ends)
    };
    for name in [
        "page-main-pads-recording",
        "page-song-pads-take",
        "page-song-pads-between-takes",
    ] {
        let (shown, _) = share(&warning(LONG), &pads_of(name), &layout, None);
        assert!(has_ends(&shown), "{name}");
    }
}

/// A Recorder can give its pads in any order.
#[test]
fn only_two_rows_of_four_are_at_the_foot() {
    for (rows, columns, fits) in [
        (1, 4, true),
        (2, 4, true),
        (2, 3, true),
        (3, 4, false),
        (2, 8, false),
    ] {
        let pads = Pads {
            rows: vec![vec![Square::default(); columns]; rows],
            others: Vec::new(),
        };
        assert_eq!(at_the_foot(&pads), fits, "{rows} of {columns}");
    }
}

/// The picture under the list of all keys never leaves the page, or touches the list.
#[test]
fn the_larger_picture_has_room_below_the_list() {
    let layout = Layout::new(WIDE);
    for (rows, columns) in [(1, 4), (2, 4), (4, 4), (8, 8), (8, 16)] {
        let pads = Pads {
            rows: vec![vec![Square::default(); columns]; rows],
            others: Vec::new(),
        };
        for above in [
            Above {
                least: 480.,
                usual: 640.,
            },
            Above {
                least: 620.,
                usual: 800.,
            },
        ] {
            let board = map(&pads, &layout, above);
            let last = board.place(rows - 1, columns - 1);
            assert!(
                board.top >= above.least - 0.1,
                "{rows} of {columns}: {board:?}"
            );
            assert!(last.x + last.width <= layout.right());
            assert!(last.y + last.height <= layout.height() - TOP + 84.1);
        }
    }
}

#[test]
fn the_square_of_the_space_bar_says_what_the_corner_says() {
    for (action, status, ends) in [
        (Some("record"), Status::Ready, false),
        (Some("stop"), Status::Recording, true),
        (None, Status::Stopping, false),
    ] {
        let mut pads = pads_of("page-main-pads");
        agree(&mut pads, action, status);
        let square = &pads.rows[0][0];
        assert_eq!(
            (&*square.does, square.ends),
            (action.unwrap_or_default(), ends)
        );
    }
}
