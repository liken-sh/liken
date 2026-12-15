// Where the room and each person in it stand in one order, and the bars
// under its members, over a fake store of plays.

use super::*;
use crate::audience::Viewer;
use crate::screens::franchise::tests::{
    CYCLE, FIRST, Night, ORDERS, Orders, RUNTIME, SHOW, viewer,
};

// The room the reads are made for, one person to a letter.
const ROOM: [&str; 3] = ["A", "B", "C"];

fn room() -> Vec<String> {
    ROOM.iter().map(|person| person.to_string()).collect()
}

// The same room as its circles draw it.
fn viewers() -> Vec<Viewer> {
    ROOM.iter().map(|person| viewer(person)).collect()
}

// The page of the split order, read for the room over these plays.
fn page(nights: &[Night]) -> Franchise {
    let mut source = Orders {
        split: true,
        nights: nights.to_vec(),
        ..Orders::default()
    };
    let mut page = Franchise::open(ORDERS, CYCLE, &mut source).expect("the fake holds the order");
    read(&mut page, &mut source, &room(), &viewers());
    page
}

// One play of one work: its aired numbers, the people on it, the second
// it was recorded, and how far it reached.
fn night(
    work: &'static str,
    numbers: (i64, i64),
    people: &'static str,
    recorded: i64,
    position: i64,
) -> Night {
    Night {
        work,
        numbers,
        people,
        recorded,
        position,
    }
}

// The room partway into the second run, one person alone and unfinished
// on the first film, one person alone where the room stands, and one
// person alone and finished with the last leaf.
fn nights() -> Vec<Night> {
    vec![
        night(SHOW, (2, 2), "ABC", 40, RUNTIME / 2),
        night(FIRST, (0, 0), "A", 30, RUNTIME / 4),
        night(SHOW, (2, 2), "B", 20, RUNTIME / 2),
        night(SHOW, (2, 5), "C", 10, RUNTIME),
    ]
}

#[test]
fn the_room_stands_on_the_row_of_the_run_it_is_partway_into() {
    let page = page(&nights());

    assert_eq!(page.marks.room, Some(3));
    assert_eq!(page.marks.viewers, viewers());
}

#[test]
fn a_person_alone_draws_a_circle_only_where_their_own_thread_stands_elsewhere() {
    let page = page(&nights());

    assert_eq!(page.marks.solo, [(viewer("A"), 0)]);
}

#[test]
fn an_order_no_play_names_draws_no_marker_and_earns_no_column() {
    let page = page(&[]);

    assert_eq!(page.marks.room, None);
    assert_eq!(page.marks.viewers, []);
    assert_eq!(page.marks.solo, []);
    assert!(!page.marks.marked());
}

#[test]
fn the_first_read_lands_focus_on_the_rooms_row_and_later_reads_leave_it() {
    let mut source = Orders {
        split: true,
        nights: nights(),
        ..Orders::default()
    };
    let mut page = Franchise::open(ORDERS, CYCLE, &mut source).expect("the fake holds the order");
    assert_eq!(page.focus, 0);

    read(&mut page, &mut source, &room(), &viewers());
    assert_eq!(page.focus, 3);

    page.key("up", &mut source);
    read(&mut page, &mut source, &room(), &viewers());
    assert_eq!(page.focus, 2);
}

#[test]
fn a_reread_holds_the_marks_and_the_row_focus_was_placed_on() {
    let mut source = Orders {
        split: true,
        nights: nights(),
        ..Orders::default()
    };
    let mut page = Franchise::open(ORDERS, CYCLE, &mut source).expect("the fake holds the order");
    read(&mut page, &mut source, &room(), &viewers());
    page.key("up", &mut source);
    page.reread(&mut source);

    assert_eq!(page.focus, 2);
    assert_eq!(page.marks.room, Some(3));
    assert!(page.placed);
}

#[test]
fn every_held_member_draws_the_bar_the_room_reached_and_a_gap_draws_none() {
    let finished = |episode| night(SHOW, (2, episode), "ABC", 10 + episode, RUNTIME);
    let mut nights = vec![
        night(FIRST, (0, 0), "ABC", 10, RUNTIME / 4),
        night(SHOW, (2, 4), "ABC", 20, RUNTIME / 2),
    ];
    nights.extend((1..=3).map(finished));
    let mut source = Orders {
        nights,
        ..Orders::default()
    };
    let mut page = Franchise::open(ORDERS, CYCLE, &mut source).expect("the fake holds the order");
    read(&mut page, &mut source, &room(), &viewers());

    assert_eq!(
        page.marks.bars,
        [Some(0.25), None, None, None, Some(0.7), None]
    );
    assert!(!page.rows[3].cell.held());
}

#[test]
fn a_film_draws_the_least_share_anyone_in_the_room_reached_and_their_faces() {
    let page = page(&[
        night(FIRST, (0, 0), "AB", 10, RUNTIME / 2),
        night(FIRST, (0, 0), "C", 20, RUNTIME / 4),
    ]);

    assert_eq!(page.marks.bar(0), Some(0.25));
    assert_eq!(page.marks.faces(0), viewers());
}

#[test]
fn a_film_one_person_of_the_room_has_not_played_draws_no_bar() {
    let page = page(&[night(FIRST, (0, 0), "AB", 10, RUNTIME / 2)]);

    assert_eq!(page.marks.bar(0), None);
    assert_eq!(page.marks.faces(0), [viewer("A"), viewer("B")]);
}

// A series member draws the least share of its run anyone in the room
// reached, each from their own furthest plays, and the face of everyone
// with a counted play, as a film does.
#[test]
fn a_series_member_draws_the_least_share_anyone_in_the_room_reached_and_their_faces() {
    let page = page(&[
        night(SHOW, (1, 1), "ABC", 10, RUNTIME),
        night(SHOW, (1, 2), "AB", 20, RUNTIME),
        night(SHOW, (1, 2), "A", 30, RUNTIME / 4),
    ]);

    assert_eq!(page.marks.bar(1), Some(0.2));
    assert_eq!(page.marks.faces(1), viewers());
    assert_eq!(page.marks.bar(3), None);
}

// A face on a series member means a counted play of an episode the member
// covers, as its bar counts, so a person who watched only the first
// season draws no face on the member of the second.
#[test]
fn a_series_member_draws_the_faces_of_those_who_played_its_own_run() {
    let page = page(&[
        night(SHOW, (1, 1), "C", 10, RUNTIME),
        night(SHOW, (2, 1), "AB", 20, RUNTIME),
    ]);

    assert_eq!(page.marks.faces(1), [viewer("C")]);
    assert_eq!(page.marks.faces(3), [viewer("A"), viewer("B")]);
    assert_eq!(page.marks.bar(3), None);
}
