// The picker of who would like a title: what it offers, what each press does,
// and where it draws.

use super::*;
use crate::catalog::recommend::Kind;

const FRAME: Rectangle = Rectangle {
    x: 0.0,
    y: 0.0,
    width: 1920.0,
    height: 1080.0,
};

fn names(people: &[&str]) -> Vec<String> {
    people.iter().map(|name| (*name).to_string()).collect()
}

fn subject(title: &str) -> Subject {
    Subject {
        library: "screening/features".into(),
        id: "film-1".into(),
        kind: Kind::Movie,
        title: title.into(),
    }
}

// The picker Ada raises, over these people who are away.
fn picker(away: &[(&str, Got)], chosen: &[&str]) -> Picker {
    let got: Vec<(String, Got)> = away
        .iter()
        .map(|(name, got)| ((*name).to_string(), *got))
        .collect();
    let mut known = names(&["ada"]);
    known.extend(got.iter().map(|(name, _)| name.clone()));
    let room = Room {
        here: names(&["ada"]),
        known,
    };
    Picker::open(subject("Safety Last!"), room, got, &names(chosen))
}

fn three(chosen: &[&str]) -> Picker {
    let away = [
        ("bo", Got::Finished),
        ("cy", Got::Share(0.68)),
        ("di", Got::Nothing),
    ];
    picker(&away, chosen)
}

#[test]
fn it_asks_about_the_title_and_says_how_far_each_person_got() {
    let picker = three(&[]);
    let got: Vec<&str> = picker
        .offers
        .iter()
        .map(|offer| offer.got.as_str())
        .collect();

    assert_eq!(picker.question(), "Who would like Safety Last!?");
    assert_eq!(got, ["watched", "68%", ""]);
}

// Each case: who has the recommendation already, the presses, the word on the
// link after them, and what the last one ended with.
#[test]
fn the_link_sends_the_people_who_are_chosen_and_back_changes_nothing() {
    let chose = |people: &[&str]| Some(Answer::Chose(names(people)));
    let cases: [(&[&str], &str, &str, Option<Answer>); 8] = [
        (&[], "enter", SEND, None),
        (&[], "enter enter", NOBODY, None),
        (&[], "enter down enter", SEND, chose(&["bo"])),
        (
            &[],
            "right right enter left enter down enter",
            SEND,
            chose(&["cy", "di"]),
        ),
        (&["cy"], "down enter", SEND, chose(&["cy"])),
        (&["cy"], "right enter down enter", NOBODY, chose(&[])),
        (&[], "enter escape", SEND, Some(Answer::Left)),
        (&["cy"], "down backspace", SEND, Some(Answer::Left)),
    ];
    for (had, presses, word, ended) in cases {
        let mut picker = three(had);
        let last = presses.split(' ').map(|key| picker.key(key, 1920.0)).last();

        assert_eq!(picker.word(), word, "{presses}");
        assert_eq!(last.flatten(), ended, "{presses}");
    }
}

#[test]
fn a_key_that_means_something_elsewhere_changes_nothing_here() {
    for key in ["people", "home", "q"] {
        let mut picker = three(&["cy"]);
        assert_eq!(picker.key(key, 1920.0), None);
        assert_eq!(picker, three(&["cy"]));
    }
}

#[test]
fn a_changed_list_keeps_who_was_chosen_and_who_has_focus() {
    let mut before = three(&[]);
    for key in ["enter", "right", "enter"] {
        before.key(key, 1920.0);
    }
    let after = [
        ("al", Got::Nothing),
        ("cy", Got::Share(0.7)),
        ("di", Got::Nothing),
    ];
    let after = picker(&after, &[]).resumed(&before);

    assert_eq!(after.chosen(), ["cy"]);
    assert_eq!(after.tile, 1);
}

// The parts stand under one another in the middle of the frame, with one row
// of people and with the most rows the picker shows.
#[test]
fn the_picker_fits_the_frame_with_any_number_of_people() {
    for count in [1, 5, 8, 9, 24, 40] {
        let people: Vec<String> = (0..count).map(|index| format!("person-{index}")).collect();
        let away: Vec<(&str, Got)> = people
            .iter()
            .map(|name| (name.as_str(), Got::Nothing))
            .collect();
        let picker = picker(&away, &[]);
        let tiles = picker.tiles(1920.0);
        let placed = placed(FRAME, &tiles);
        let foot = placed.link + link_height();

        assert!(placed.question.y >= 24.0, "{count}: {}", placed.question.y);
        assert!(
            (placed.question.y - (FRAME.height - foot)).abs() < 0.01,
            "{count}"
        );
        assert!(placed.question.y + placed.question.height < placed.from.y);
        assert!(placed.from.y + placed.from.height < placed.tiles);
        assert!(placed.tiles + tiles.height() < placed.link, "{count}");
    }
}

#[test]
fn the_outline_goes_around_the_focused_tile_and_then_the_link() {
    let mut picker = three(&[]);
    let faces = Faces::default();
    let around = |picker: &Picker| {
        Layer {
            picker,
            people: &[],
            faces: &faces,
        }
        .focused(FRAME)
    };
    let tile = around(&picker);
    picker.key("down", 1920.0);
    let link = around(&picker);

    assert_eq!((tile.width, tile.height), (tiles::CIRCLE, tiles::CIRCLE));
    assert!(link.y > tile.y + tile.height);
    assert_eq!(link.center_x(), FRAME.center_x());
}

#[test]
fn a_long_title_is_cut_and_the_question_keeps_its_mark() {
    let long = format!("Who would like {}?", "The Long Voyage ".repeat(8));
    let cut = question(&long, 1536.0);

    assert!(cut.ends_with("\u{2026}?"), "{cut}");
    assert!(text::measured(&cut, crate::look::Typeface::regular(look::TITLE)) <= 1536.0);
    assert_eq!(
        question("Who would like Nosferatu?", 1536.0),
        "Who would like Nosferatu?"
    );
}
