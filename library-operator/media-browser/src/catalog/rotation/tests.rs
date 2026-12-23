use std::collections::HashSet;

use super::*;
use crate::catalog::theme::Theme;

fn held(slug: &str, seasonal: bool, titles: u64) -> Held {
    Held {
        theme: Theme {
            slug: slug.into(),
            name: slug.to_uppercase().into(),
        },
        seasonal,
        titles,
        episodes: 9,
    }
}

// This many subgenres, each with enough titles for a strip, and the first
// with far more than the others.
fn library(count: usize) -> Vec<Held> {
    (0..count)
        .map(|number| {
            let titles = if number == 0 { 900 } else { FLOOR as u64 };
            held(&format!("subgenre-{number:02}"), false, titles)
        })
        .collect()
}

const DAYS: i64 = 400;

// The day that is this many days from December 23, 2026.
fn day(number: i64) -> Date {
    let first = Date {
        year: 2026,
        month: 12,
        day: 23,
    };
    Date::from_seconds(first.seconds() + number * 86_400)
}

fn slugs(held: &[Held], today: Date) -> Vec<String> {
    strips(held, today)
        .into_iter()
        .map(|query| match query {
            Query::Subgenre { theme, .. } => theme.slug.into(),
            other => panic!("{other:?} is no subgenre"),
        })
        .collect()
}

fn shared(one: &[String], other: &[String]) -> usize {
    one.iter().filter(|slug| other.contains(slug)).count()
}

#[test]
fn a_day_shows_four_subgenres_and_none_twice() {
    for (count, want) in [(0, 0), (1, 1), (3, 3), (4, 4), (5, 4), (8, 4), (34, 4)] {
        for number in 0..DAYS {
            let shown = slugs(&library(count), day(number));
            let distinct: HashSet<&String> = shown.iter().collect();
            assert_eq!(
                (shown.len(), distinct.len()),
                (want, want),
                "{count} subgenres on day {number}: {shown:?}"
            );
        }
    }
}

// The strips of these days from the first day of the first cycle, one day
// after another.
fn from_the_start(held: &[Held], days: std::ops::Range<i64>) -> Vec<String> {
    days.flat_map(|number| slugs(held, Date::from_seconds(START.seconds() + number * 86_400)))
        .collect()
}

#[test]
fn every_subgenre_has_its_turn_before_one_repeats() {
    for count in [4, 5, 6, 7, 8, 9, 12, 33, 34, 35] {
        for cycle in from_the_start(&library(count), 0..DAYS).chunks_exact(count) {
            let distinct: HashSet<&String> = cycle.iter().collect();
            assert_eq!(distinct.len(), count, "{count} subgenres: {cycle:?}");
        }
    }
}

// The last day of the first cycle also starts the next one, where the count
// does not divide by four.
#[test]
fn a_cycle_takes_a_day_for_every_four_subgenres() {
    for (count, days) in [(4, 1), (5, 2), (8, 2), (33, 9), (34, 9), (36, 9)] {
        let held = library(count);
        let shown = |days| {
            let shown: HashSet<String> = from_the_start(&held, 0..days).into_iter().collect();
            shown.len()
        };
        assert_eq!(shown(days), count, "{count} subgenres");
        assert!(shown(days - 1) < count, "{count} subgenres");
    }
}

// Two days have eight places, so five subgenres must share three of them.
#[test]
fn no_subgenre_shows_on_two_days_in_a_row_where_there_are_eight() {
    for (count, want) in [
        (5, 3),
        (6, 2),
        (7, 1),
        (8, 0),
        (9, 0),
        (10, 0),
        (11, 0),
        (15, 0),
        (33, 0),
        (34, 0),
        (35, 0),
    ] {
        let held = library(count);
        for number in 0..DAYS {
            let (one, other) = (slugs(&held, day(number)), slugs(&held, day(number + 1)));
            assert_eq!(
                shared(&one, &other),
                want,
                "{count} subgenres on day {number}: {one:?} {other:?}"
            );
        }
    }
}

// Without this, the last strip of a cycle could come back two days later.
#[test]
fn a_subgenre_waits_for_half_of_the_others() {
    for count in [16, 17, 33, 34, 64] {
        let line = from_the_start(&library(count), 0..DAYS);
        for near in line.windows(count / 2) {
            let distinct: HashSet<&String> = near.iter().collect();
            assert_eq!(distinct.len(), count / 2, "{count} subgenres: {near:?}");
        }
    }
}

#[test]
fn each_cycle_has_an_order_of_its_own() {
    let held = library(32);
    let distinct: HashSet<Vec<String>> = (0..20)
        .map(|cycle| from_the_start(&held, cycle * 8..(cycle + 1) * 8))
        .collect();
    assert_eq!(distinct.len(), 20);
}

// Two screens can read the rows in different orders, and show one page.
#[test]
fn the_same_day_and_the_same_subgenres_give_the_same_strips() {
    let mut turned = library(34);
    turned.reverse();
    for number in 0..DAYS {
        let today = day(number);
        let shown = slugs(&library(34), today);
        assert_eq!(shown, slugs(&library(34), today));
        assert_eq!(shown, slugs(&turned, today));
    }
}

// A clock that was never set reads a day of 1970, and a test may name any day.
#[test]
fn a_day_before_the_first_cycle_has_its_strips_too() {
    let held = library(34);
    for number in 0..40 {
        let day = |number: i64| Date::from_seconds(number * 86_400);
        let (one, other) = (slugs(&held, day(number)), slugs(&held, day(number + 1)));
        assert_eq!((one.len(), shared(&one, &other)), (DAILY, 0));
    }
}

// The strips of one day written down here, so a build for another machine
// that came to others would fail.
#[test]
fn a_day_has_the_same_strips_on_every_machine() {
    assert_eq!(
        slugs(&library(34), day(0)),
        ["subgenre-06", "subgenre-21", "subgenre-02", "subgenre-22"]
    );
}

// A season has its own days, and a subgenre with a few titles fills no strip.
#[test]
fn a_season_and_a_small_subgenre_have_no_turn() {
    let held = [
        held("christmas", true, 51),
        held("heists", false, 18),
        held("road-movies", false, FLOOR as u64 - 1),
        held("spies", false, FLOOR as u64),
    ];
    for number in 0..DAYS {
        let mut shown = slugs(&held, day(number));
        shown.sort_unstable();
        assert_eq!(shown, ["heists", "spies"]);
    }
}

#[test]
fn a_strip_opens_newest_first() {
    let shown = strips(&library(34), day(0));
    assert!(shown.iter().all(|query| matches!(
        query,
        Query::Subgenre {
            sort: Sort::Newest,
            ..
        }
    )));
}
