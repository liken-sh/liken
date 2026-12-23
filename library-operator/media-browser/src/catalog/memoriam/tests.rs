use super::*;
use crate::catalog::{GenreSort, Order};

const TODAY: Date = Date {
    year: 2026,
    month: 12,
    day: 23,
};

fn film(id: &str) -> Slot {
    Slot {
        library: "screening/films".into(),
        kind: "movies".into(),
        id: id.into(),
        ..Slot::default()
    }
}

// One person who led these films.
fn person(name: &str, died: &str, led: &[&str]) -> Mourned {
    Mourned {
        entries: vec![
            ("screening/films".into(), format!(".contributors/{name}")),
            ("screening/shows".into(), format!(".contributors/{name}")),
        ],
        name: name.into(),
        born: "1930-04-02".into(),
        died: died.into(),
        led: led.iter().map(|id| film(id)).collect(),
        small: Vec::new(),
    }
}

// The shared strip as pairs of a title and the person it stands for.
fn cards(memorial: &Memorial) -> Vec<(&str, &str)> {
    memorial
        .shared
        .iter()
        .map(|slot| {
            let life = slot.remembers.as_ref().expect("a person");
            (slot.id.as_str(), life.name.as_str())
        })
        .collect()
}

#[test]
fn a_person_is_shown_for_seven_days_from_the_death_or_the_day_it_was_found() {
    let cases = [
        ("2026-12-09", "", Some("2026-12-16")),
        ("2026-12-09", "2026-12-14", Some("2026-12-21")),
        ("2026-12-09", "2026-12-09", Some("2026-12-16")),
        // Found on the thirtieth day, and on the day after it.
        ("2026-12-01", "2026-12-31", Some("2027-01-07")),
        ("2026-12-01", "2027-01-01", Some("2026-12-08")),
        ("1999-05-06", "2026-12-20", Some("1999-05-13")),
        // A provider can date a death after the day the first date was found.
        ("2026-12-09", "2026-12-07", Some("2026-12-16")),
        ("2026-12-09", "not a day", Some("2026-12-16")),
        ("2026-12", "2026-12-14", None),
        ("2026", "2026-12-14", None),
        ("", "2026-12-14", None),
    ];
    for (died, found, want) in cases {
        let last = until(died, found).map(|day| Date::from_seconds(day).iso());
        assert_eq!(last.as_deref(), want, "{died} found {found}");
    }
    assert_eq!(since(TODAY).iso(), "2026-11-16");
}

#[test]
fn the_years_of_a_life_need_no_year_of_birth() {
    assert_eq!(years("1930-04-02", "2026-12-09"), "1930\u{2013}2026");
    assert_eq!(years("1930", "2026-12-09"), "1930\u{2013}2026");
    assert_eq!(years("", "2026-12-09"), "died 2026");
}

#[test]
fn the_shared_strip_has_three_titles_of_each_person_and_the_latest_death_first() {
    let memorial = Memorial::of(vec![
        person("Ada Example", "2026-12-18", &["a1", "a2"]),
        person("Bo Sample", "2026-12-20", &["b1"]),
        Mourned {
            small: ["c1", "c2", "c3", "c4", "c5"].map(film).to_vec(),
            ..person("Cy Specimen", "2026-12-19", &[])
        },
        // Somebody whose part was off the screen.
        person("Dee Writer", "2026-12-21", &[]),
    ]);

    assert_eq!(memorial.own, []);
    assert_eq!(
        cards(&memorial),
        [
            ("b1", "Bo Sample"),
            ("c1", "Cy Specimen"),
            ("c2", "Cy Specimen"),
            ("c3", "Cy Specimen"),
            ("a1", "Ada Example"),
            ("a2", "Ada Example"),
        ]
    );
    let life = Life {
        name: "Bo Sample".into(),
        years: "1930\u{2013}2026".into(),
    };
    assert_eq!(memorial.shared[0].remembers, Some(life));
    assert_eq!(memorial.strips(TODAY), [Query::InMemoriam { today: TODAY }]);
}

#[test]
fn a_small_part_stands_for_nobody_who_led_a_title() {
    let memorial = Memorial::of(vec![Mourned {
        small: vec![film("a2")],
        ..person("Ada Example", "2026-12-18", &["a1"])
    }]);

    assert_eq!(cards(&memorial), [("a1", "Ada Example")]);
}

#[test]
fn a_title_two_people_share_is_one_card_unless_it_is_all_that_one_of_them_has() {
    let memorial = Memorial::of(vec![
        person("Ada Example", "2026-12-20", &["both", "a1"]),
        person("Bo Sample", "2026-12-19", &["both", "b1"]),
        person("Cy Specimen", "2026-12-18", &["both"]),
    ]);

    assert_eq!(
        cards(&memorial),
        [
            ("both", "Ada Example"),
            ("a1", "Ada Example"),
            ("b1", "Bo Sample"),
            ("both", "Cy Specimen"),
        ]
    );
}

#[test]
fn two_people_who_led_four_titles_have_strips_and_a_third_shares() {
    let memorial = Memorial::of(vec![
        person("Ada Example", "2026-12-17", &["a1", "a2", "a3", "a4"]),
        person("Bo Sample", "2026-12-20", &["b1", "b2", "b3", "b4"]),
        person("Cy Specimen", "2026-12-18", &["c1", "c2", "c3", "c4"]),
        person("Dee Player", "2026-12-21", &["d1", "d2", "d3"]),
    ]);

    let own: Vec<&str> = memorial.own.iter().map(|one| one.name.as_str()).collect();
    assert_eq!(own, ["Bo Sample", "Cy Specimen"]);
    let sharing: Vec<&str> = cards(&memorial).iter().map(|(_, name)| *name).collect();
    assert_eq!(
        sharing,
        ["Dee Player"; 3]
            .into_iter()
            .chain(["Ada Example"; 3])
            .collect::<Vec<_>>()
    );
    let strip = |name: &str| Query::Remembered {
        library: "screening/films".into(),
        path: format!(".contributors/{name}"),
    };
    assert_eq!(
        memorial.strips(TODAY),
        [
            Query::InMemoriam { today: TODAY },
            strip("Bo Sample"),
            strip("Cy Specimen")
        ]
    );
}

#[test]
fn a_day_with_nobody_has_no_strip() {
    assert_eq!(Memorial::of(Vec::new()).strips(TODAY), []);
}

#[test]
fn the_draw_leaves_out_a_person_with_a_strip_of_their_own() {
    let memorial = Memorial::of(vec![
        person("Ada Example", "2026-12-17", &["a1", "a2", "a3", "a4"]),
        person("Bo Sample", "2026-12-20", &["b1"]),
    ]);
    let candidate = |query: Query| Candidate {
        query,
        name: String::new(),
        weight: 1,
    };
    let drawn = |library: &str, name: &str| {
        memorial.leaves(&candidate(Query::Person {
            library: library.into(),
            path: format!(".contributors/{name}"),
        }))
    };

    assert!(!drawn("screening/films", "Ada Example"));
    assert!(!drawn("screening/shows", "Ada Example"));
    assert!(drawn("screening/films", "Bo Sample"));
    assert!(memorial.leaves(&candidate(Query::Genre {
        name: "Western".into(),
        order: Order::Released,
        sort: GenreSort::default(),
    })));
}
