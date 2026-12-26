use super::Row;
use crate::catalog::local::clock::Manual;

#[test]
fn a_pause_lasts_its_backoff() {
    let shared = super::Shared::default();
    let mut clock = Manual::new();
    super::pause(&shared, super::BACKOFF_FLOOR, &mut clock);
    assert_eq!(clock.elapsed(), super::BACKOFF_FLOOR);
}

#[test]
fn a_change_of_the_other_store_does_not_cut_a_pause_short() {
    let shared = super::Shared::default();
    let mut clock = Manual::changing_after(super::BACKOFF_FLOOR / 2);
    super::pause(&shared, super::BACKOFF_FLOOR, &mut clock);
    assert_eq!(clock.elapsed(), super::BACKOFF_FLOOR);
}

#[test]
fn a_halt_ends_a_pause_at_once() {
    let shared = super::Shared::default();
    let mut clock = Manual::stopping_after(super::BACKOFF_FLOOR / 2);
    super::pause(&shared, super::BACKOFF_FLOOR, &mut clock);
    assert_eq!(clock.elapsed(), super::BACKOFF_FLOOR / 2);
}

// The row a key names, and the person a delete took off its play.
type Named<'a> = (&'a str, Option<&'a str>);

#[test]
fn a_change_names_its_play_and_the_person_a_delete_took_off() {
    let cases: [(&str, bool, &[&str], Named); 5] = [
        ("plays", false, &["den-1"], ("den-1", None)),
        ("plays", true, &["den-1"], ("den-1", None)),
        ("play_people", false, &["den-1", "first"], ("den-1", None)),
        (
            "play_people",
            true,
            &["den-1", "first"],
            ("den-1", Some("first")),
        ),
        ("play_aliases", true, &["den-1", "tmdb"], ("den-1", None)),
    ];
    for (table, deleted, key, (play, removed)) in cases {
        let expected = Row::Play {
            play: play.to_string(),
            removed: removed.map(str::to_string),
        };
        assert_eq!(row(table, deleted, key), Some(expected), "{table} {key:?}");
    }
    assert_eq!(row("plays", false, &[]), None);
}

// A row of recommendation_people names both people in its key, so a row
// that a forget deletes still says whose screens change.
#[test]
fn a_change_of_a_recommendation_names_its_press_and_the_people_of_its_row() {
    let press = "recommend-den-1";
    let cases: [(&str, bool, &[&str]); 3] = [
        ("recommendations", false, &[]),
        ("recommendation_people", false, &["ada", "bo"]),
        ("recommendation_people", true, &["ada", "bo"]),
    ];
    for (table, deleted, people) in cases {
        let key = [&[press], people].concat();
        let expected = Row::Press {
            press: press.to_string(),
            people: people.iter().map(|name| (*name).to_string()).collect(),
        };
        assert_eq!(row(table, deleted, &key), Some(expected), "{table}");
    }
}

fn row(table: &str, deleted: bool, key: &[&str]) -> Option<Row> {
    let key = key.iter().map(|column| (*column).to_string()).collect();
    Row::of(table, deleted, key)
}
