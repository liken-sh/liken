// The picker's layout and the presses it folds, over numbers alone.

use super::*;
use crate::views::REACH;
use crate::views::tiles::{CIRCLE, FACE, GAP, NAME_GAP, picture};

// The frame the picker draws in.
const WIDTH: f32 = 1920.0;

fn bounds() -> Rectangle {
    area(0.0, 0.0, WIDTH, 1080.0)
}

#[test]
fn a_picker_offers_one_tile_per_person() {
    let picker = Picker::open(3, &[]);

    assert_eq!(picker.people(), 3);
    assert_eq!(picker.focus(), Focus::Tile(0));
    assert!(!picker.holds(0));
}

#[test]
fn a_picker_opens_with_the_people_it_was_given_chosen() {
    let picker = Picker::open(3, &[0, 2]);

    assert!(picker.holds(0));
    assert!(!picker.holds(1));
    assert!(picker.holds(2));
    assert_eq!(picker.focus(), Focus::Tile(0));
}

#[test]
fn the_row_of_tiles_centres_across_the_frame() {
    let first = tile(bounds(), &tiles(4, 0, WIDTH), 0);
    let last = tile(bounds(), &tiles(4, 0, WIDTH), 3);

    assert_eq!(first.width, CIRCLE);
    assert_eq!(first.height, CIRCLE);
    assert_eq!(
        last.x + last.width - first.x,
        3.0 * tiles(4, 0, WIDTH).apart() + CIRCLE
    );
    assert_eq!(
        first.x - bounds().x,
        bounds().x + bounds().width - (last.x + last.width)
    );
}

#[test]
fn the_tiles_sit_beside_each_other_by_the_pitch() {
    assert_eq!(
        tile(bounds(), &tiles(4, 0, WIDTH), 1).x,
        tile(bounds(), &tiles(4, 0, WIDTH), 0).x + tiles(4, 0, WIDTH).apart()
    );
    assert_eq!(
        tile(bounds(), &tiles(4, 0, WIDTH), 1).y,
        tile(bounds(), &tiles(4, 0, WIDTH), 0).y
    );
}

#[test]
fn a_tile_has_room_beside_it_for_the_mark() {
    const { assert!(GAP / 2.0 >= REACH) };
    for people in 1..=30 {
        let between = tiles(people, 0, WIDTH).apart() - CIRCLE;
        assert!(between >= GAP, "{people}: {between}");
    }
}

#[test]
fn the_heading_stands_over_the_tiles_and_the_name_under_them() {
    let heading = heading(bounds(), &tiles(4, 0, WIDTH));
    let tile = tile(bounds(), &tiles(4, 0, WIDTH), 0);
    let name = tiles(4, 0, WIDTH).name(tile);

    assert_eq!(heading.width, bounds().width);
    assert!(heading.y + heading.height < tile.y);
    assert_eq!(tile.y, heading.y + heading.height + HEADING_GAP);
    assert_eq!(name.y, tile.y + tile.height + NAME_GAP);
    assert!(name.width < tiles(4, 0, WIDTH).apart());
    assert_eq!(name.center_x(), tile.center_x());
}

#[test]
fn the_block_centres_in_the_frame() {
    let heading = heading(bounds(), &tiles(4, 0, WIDTH));
    let link = link(bounds(), &tiles(4, 0, WIDTH), NOBODY);
    let over = heading.y - bounds().y;
    let under = bounds().y + bounds().height - (link.y + link.height);

    assert!((over - under).abs() < 1e-3, "{over} against {under}");
}

#[test]
fn the_link_stands_under_the_names_and_centres_across_the_frame() {
    let name = tiles(4, 0, WIDTH).name(tile(bounds(), &tiles(4, 0, WIDTH), 0));
    let link = link(bounds(), &tiles(4, 0, WIDTH), START);

    let gap = link.y - (name.y + name.height);
    assert!((gap - LINK_GAP).abs() < 1e-3, "{gap}");
    assert_eq!(link.center_x(), bounds().center_x());
    assert!(link.width > text::measured(START, crate::look::Typeface::regular(look::CAPTION)));
    assert_eq!(word_at(link).center_x(), link.center_x());
    assert!(word_at(link).y > link.y);
    assert!(word_at(link).y + word_at(link).height < link.y + link.height);
}

#[test]
fn a_longer_word_takes_a_wider_link() {
    assert!(
        link(bounds(), &tiles(4, 0, WIDTH), NOBODY).width
            > link(bounds(), &tiles(4, 0, WIDTH), START).width
    );
}

#[test]
fn focus_moves_across_the_tiles_and_stops_at_both_ends() {
    let mut picker = Picker::open(3, &[]);

    assert_eq!(picker.key("left", WIDTH), None);
    assert_eq!(picker.focus(), Focus::Tile(0));
    picker.key("right", WIDTH);
    picker.key("right", WIDTH);
    assert_eq!(picker.focus(), Focus::Tile(2));
    picker.key("right", WIDTH);
    assert_eq!(picker.focus(), Focus::Tile(2));
    picker.key("left", WIDTH);
    assert_eq!(picker.focus(), Focus::Tile(1));
}

// Twelve people stand in two rows of six.
#[test]
fn down_goes_through_every_row_before_the_link() {
    let mut picker = Picker::open(12, &[]);

    picker.key("down", WIDTH);
    assert_eq!(picker.focus(), Focus::Tile(6));
    picker.key("down", WIDTH);
    assert_eq!(picker.focus(), Focus::Link);
    picker.key("up", WIDTH);
    picker.key("up", WIDTH);
    assert_eq!(picker.focus(), Focus::Tile(0));
}

#[test]
fn down_reaches_the_link_and_up_returns_to_the_tile_focus_left() {
    let mut picker = Picker::open(3, &[]);
    picker.key("right", WIDTH);

    assert_eq!(picker.key("down", WIDTH), None);
    assert_eq!(picker.focus(), Focus::Link);
    assert_eq!(picker.key("down", WIDTH), None);
    assert_eq!(picker.focus(), Focus::Link);

    assert_eq!(picker.key("up", WIDTH), None);
    assert_eq!(picker.focus(), Focus::Tile(1));
}

#[test]
fn the_link_reads_nobody_until_a_person_is_chosen_and_start_after() {
    let mut picker = Picker::open(2, &[]);

    assert_eq!(picker.word(), NOBODY);
    picker.key("enter", WIDTH);
    assert_eq!(picker.word(), START);
    picker.key("enter", WIDTH);
    assert_eq!(picker.word(), NOBODY);
}

#[test]
fn enter_on_the_link_with_nobody_chosen_answers_the_empty_set() {
    let mut picker = Picker::open(2, &[]);
    picker.key("down", WIDTH);

    assert_eq!(picker.key("enter", WIDTH), Some(Vec::new()));
}

#[test]
fn enter_on_the_link_answers_the_people_that_are_chosen() {
    let mut picker = Picker::open(3, &[]);
    picker.key("enter", WIDTH);
    picker.key("right", WIDTH);
    picker.key("right", WIDTH);
    picker.key("enter", WIDTH);
    picker.key("down", WIDTH);

    assert_eq!(picker.key("enter", WIDTH), Some(vec![0, 2]));
}

#[test]
fn enter_on_a_person_toggles_them_and_answers_nothing() {
    let mut picker = Picker::open(2, &[]);

    assert_eq!(picker.key("enter", WIDTH), None);
    assert!(picker.holds(0));
    assert_eq!(picker.key("enter", WIDTH), None);
    assert!(!picker.holds(0));
}

#[test]
fn back_answers_the_people_that_are_chosen() {
    let mut picker = Picker::open(3, &[]);
    picker.key("right", WIDTH);
    picker.key("enter", WIDTH);
    picker.key("right", WIDTH);
    picker.key("enter", WIDTH);

    assert_eq!(picker.key("escape", WIDTH), Some(vec![1, 2]));
}

#[test]
fn back_with_nobody_chosen_answers_the_empty_set() {
    assert_eq!(
        Picker::open(3, &[]).key("backspace", WIDTH),
        Some(Vec::new())
    );
}

// The people key raises the picker, so the same button closes it: a
// person who chose from the row never has to walk down to the link.
#[test]
fn the_people_key_answers_the_people_that_are_chosen() {
    let mut picker = Picker::open(3, &[]);
    picker.key("right", WIDTH);
    picker.key("enter", WIDTH);

    assert_eq!(picker.key("people", WIDTH), Some(vec![1]));
}

#[test]
fn a_press_the_picker_binds_nothing_for_changes_nothing() {
    let mut picker = Picker::open(2, &[]);

    assert_eq!(picker.key("up", WIDTH), None);
    assert_eq!(picker.key("q", WIDTH), None);
    assert_eq!(picker.focus(), Focus::Tile(0));
    assert!(!picker.holds(0));
}

// People by `Person` name alone.
fn named(names: &[&str]) -> Vec<Person> {
    names
        .iter()
        .map(|name| Person {
            name: (*name).to_string(),
            display_name: (*name).to_string(),
            thumbnail: None,
        })
        .collect()
}

// Each case: the list before, the tile focus stood on, the list after,
// and the tile focus stands on over the new list.
const REFOCUS: [(&[&str], usize, &[&str], usize); 4] = [
    (&["a", "b", "c"], 1, &["c", "b"], 1),
    (&["a", "b", "c"], 0, &["b", "c", "a"], 2),
    (&["a", "b", "c"], 1, &["a", "c", "d"], 1),
    (&["a", "b", "c"], 2, &["a"], 0),
];

#[test]
fn focus_follows_its_person_to_a_new_list_or_stays_inside_the_row() {
    for (before, tile, after, expected) in REFOCUS {
        let mut picker = Picker::open(before.len(), &[]);
        for _ in 0..tile {
            picker.key("right", WIDTH);
        }

        let relisted = picker.relisted(&named(before), &named(after));

        assert_eq!(
            relisted.focus(),
            Focus::Tile(expected),
            "{before:?} at {tile} to {after:?}"
        );
    }
}

#[test]
fn a_new_list_keeps_the_people_chosen_by_name_and_drops_the_ones_it_lost() {
    let picker = Picker::open(3, &[0, 2]);

    let relisted = picker.relisted(&named(&["a", "b", "c"]), &named(&["c", "b", "d"]));

    assert_eq!(relisted.people(), 3);
    assert!(relisted.holds(0), "c stays chosen at its new index");
    assert!(!relisted.holds(1));
    assert!(!relisted.holds(2));
}

#[test]
fn a_picker_on_the_link_stays_on_the_link_over_a_new_list() {
    let mut picker = Picker::open(2, &[]);
    picker.key("down", WIDTH);

    let relisted = picker.relisted(&named(&["a", "b"]), &named(&["b"]));

    assert_eq!(relisted.focus(), Focus::Link);
}

// A person with this `Person` name, the display name First, and this
// picture or none.
fn first(name: &str, thumbnail: Option<crate::audience::Thumbnail>) -> Person {
    Person {
        name: name.into(),
        display_name: "First".into(),
        thumbnail,
    }
}

#[test]
fn a_tile_carries_the_display_name_of_its_person() {
    let people = vec![first("first", None)];
    let picker = Picker::open(1, &[]);
    let unit = identity::Unit::default();
    let layer = Layer {
        people: &people,
        faces: &Faces::default(),
        picker: &picker,
        unit: &unit,
    };

    assert_eq!(layer.caption(0), "First");
}

// The picker draws the face of a person with a picture, and the first
// letter of the name of a person with none or one that did not decode.
#[test]
fn a_tile_draws_the_face_of_a_person_with_a_picture_and_the_letter_without() {
    let people = vec![
        first(
            "pictured",
            Some(crate::audience::thumbnail::solid(32, [200, 40, 40])),
        ),
        first("bare", None),
        first(
            "broken",
            crate::audience::Thumbnail::from_uri("data:image/jpeg;base64,aGVsbG8="),
        ),
    ];
    let mut faces = Faces::default();
    faces.refresh(&people, &[FACE], 1.0);
    let picker = Picker::open(3, &[]);
    let unit = identity::Unit::default();
    let layer = Layer {
        people: &people,
        faces: &faces,
        picker: &picker,
        unit: &unit,
    };

    assert!(matches!(layer.face(0), Face::Picture(_)));
    assert_eq!(layer.face(1), Face::Letter("F".into()));
    assert_eq!(layer.face(2), Face::Letter("F".into()));
}

// The face draws inside the chosen ring, which strokes the rim of the
// circle, so the ring shows whole around a picture.
#[test]
fn a_face_draws_inside_the_ring() {
    let at = tile(bounds(), &tiles(3, 0, WIDTH), 1);
    let inside = picture(at);

    assert_eq!(inside.center_x(), at.center_x());
    assert_eq!(inside.center_y(), at.center_y());
    assert_eq!(inside.width, CIRCLE - 2.0 * look::MARK);
    assert_eq!(inside.height, inside.width);
}
