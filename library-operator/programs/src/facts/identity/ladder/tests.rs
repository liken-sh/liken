use serde_json::{Value, json};

use super::*;
use crate::facts::testing::Rig;

fn film(id: i64, title: &str, date: &str) -> Value {
    json!({"id": id, "title": title, "original_title": title, "release_date": date})
}

fn show(id: i64, name: &str, date: &str, country: &str) -> Value {
    json!({"id": id, "name": name, "original_name": name, "first_air_date": date, "origin_country": [country]})
}

fn search_for(kind: Kind, title: &str, year: i64) -> Search {
    Search {
        kind,
        title: title.to_owned(),
        year,
        length: Duration::ZERO,
        episodes: Vec::new(),
    }
}

fn film_of(title: &str, year: i64, minutes: u64) -> Search {
    Search {
        length: Duration::from_secs(minutes * 60),
        ..search_for(Kind::Movies, title, year)
    }
}

fn rig(answers: &[(&str, Value)]) -> (Rig, Tmdb) {
    let rig = Rig::new(Kind::Movies).with("TMDB_TOKEN", "k");
    for path in ["/3/search/movie", "/3/search/tv"] {
        rig.answer(path, &json!({"results": []}));
    }
    for (path, answer) in answers {
        rig.answer(path, answer);
    }
    let work = rig.work();
    let account = work
        .account(crate::catalog::fact::Fact::Identity, &tmdb::BLOCK)
        .unwrap();
    (rig, Tmdb::new(&work.access, &account))
}

fn found(id: i64, reason: &str) -> Found {
    Found::One {
        id,
        reason: reason.to_owned(),
    }
}

/// The ids and the receipts of several titles.
fn several(found: Found) -> Vec<(String, Vec<(String, String)>)> {
    let Found::Several(candidates) = found else {
        return vec![("one".to_owned(), Vec::new())];
    };
    let of_one = |one: Candidate| {
        (
            one.id.get("tmdb").cloned().unwrap_or_default(),
            one.receipt.into_iter().collect(),
        )
    };
    candidates.into_iter().map(of_one).collect()
}

fn receipt(id: i64, rest: &[(&str, &str)]) -> (String, Vec<(String, String)>) {
    let lines = rest
        .iter()
        .map(|(test, said)| ((*test).to_owned(), (*said).to_owned()));
    (id.to_string(), lines.collect())
}

/// What the provider answers by path, what is searched, and what is found.
type Case<'a> = (&'a [(&'a str, Value)], Search, Found);

#[test]
fn a_title_that_is_alone_after_a_test_gets_the_id() {
    let original = json!({"id": 1102, "title": "Céline", "original_title": "La Longue Route", "release_date": "2001-04-01"});
    let two = json!({"results": [film(1101, "The Long Survey", "1982-06-01"), film(9999, "The Long Survey", "1982-01-05")]});
    let cases: [Case; 9] = [
        (
            &[(
                "/3/search/movie?query=The+Long+Survey&year=1982",
                json!({"results": [
                    film(1, "Another Film Entirely", "1982-06-01"),
                    film(2, "The Long Survey", "1951-04-03"),
                    film(1101, "The Long Survey", "1982-06-01"),
                ]}),
            )],
            film_of("The Long Survey", 1982, 0),
            found(1101, "title and year"),
        ),
        (
            &[(
                "/3/search/movie?query=Celine&year=2001",
                json!({"results": [original]}),
            )],
            film_of("Celine", 2001, 0),
            found(1102, "title and year"),
        ),
        (
            &[(
                "/3/search/movie?query=Lowland&year=1984",
                json!({"results": [film(1104, "Lowland", "1984-12-22")]}),
            )],
            film_of("Lowland", 1985, 0),
            found(1104, "title and a year on either side"),
        ),
        (
            &[
                (
                    "/3/search/movie?query=Lowland&year=1984",
                    json!({"results": [film(1104, "Lowland", "1984-02-26")]}),
                ),
                (
                    "/3/search/movie?query=Lowland&year=1986",
                    json!({"results": [film(1104, "Lowland", "1986-02-26")]}),
                ),
            ],
            film_of("Lowland", 1985, 0),
            found(1104, "title and a year on either side"),
        ),
        (
            &[
                ("/3/search/movie", two),
                ("/3/movie/1101", json!({"runtime": 109})),
                ("/3/movie/9999", json!({"runtime": 42})),
            ],
            film_of("The Long Survey", 1982, 108),
            found(1101, "title, year, and runtime"),
        ),
        (
            &[(
                "/3/search/movie?query=Veltrano",
                json!({"results": [film(1105, "Veltrano", "1982-09-05")]}),
            )],
            film_of("Veltrano", 0, 0),
            found(1105, "title"),
        ),
        (
            &[(
                "/3/search/movie?query=Night+Visit&year=2011",
                json!({"results": [film(1131, "Night Visit", "2011-08-23")]}),
            )],
            film_of("Night Visit (2011)", 0, 0),
            found(1131, "title and year"),
        ),
        (
            &[(
                "/3/search/tv?query=Ruckus",
                json!({"results": [show(2101, "Ruckus", "2004-01-21", "GB"), show(2102, "Ruckus", "2011-01-17", "US")]}),
            )],
            search_for(Kind::Series, "Ruckus (us)", 0),
            found(2102, "title and country"),
        ),
        (
            &[(
                "/3/search/tv?first_air_date_year=1990&query=Pine+Hollow",
                json!({"results": [show(2103, "Pine Hollow", "1990-04-16", "FR")]}),
            )],
            search_for(Kind::Series, "Pine Hollow", 1990),
            found(2103, "title and year"),
        ),
    ];
    for (answers, search, want) in cases {
        let (_rig, tmdb) = rig(answers);
        assert_eq!(climb(&tmdb, search), Ok(want));
    }
}

#[test]
fn titles_that_no_test_tells_apart_wait_for_a_person() {
    let two = |one: &str, other: &str| json!({"results": [film(1111, "Deep Orbit", one), film(1112, "Deep Orbit", other)]});
    let in_1977 = two("1977-05-01", "1977-06-05");
    let lengths = |one: i64, other: i64| {
        vec![
            ("/3/search/movie", in_1977.clone()),
            ("/3/movie/1111", json!({"runtime": one})),
            ("/3/movie/1112", json!({"runtime": other})),
        ]
    };
    let same = [("title", "match"), ("year", "match")];
    let with_length = |said| [("runtime", said), ("title", "match"), ("year", "match")];
    let cases = [
        (
            lengths(121, 122),
            film_of("Deep Orbit", 1977, 121),
            vec![
                receipt(1111, &with_length("match")),
                receipt(1112, &with_length("1 minutes off")),
            ],
        ),
        (
            lengths(100, 140),
            film_of("Deep Orbit", 1977, 121),
            vec![
                receipt(1111, &with_length("21 minutes off")),
                receipt(1112, &with_length("19 minutes off")),
            ],
        ),
        (
            vec![("/3/search/movie", in_1977.clone())],
            film_of("Deep Orbit", 1977, 0),
            vec![receipt(1111, &same), receipt(1112, &same)],
        ),
        (
            vec![("/3/search/movie", two("1976-05-01", "1978-05-01"))],
            film_of("Deep Orbit", 1977, 0),
            vec![
                receipt(1111, &[("title", "match"), ("year", "no match")]),
                receipt(1112, &[("title", "match"), ("year", "no match")]),
            ],
        ),
        (
            vec![("/3/search/movie", two("1972-05-01", "2002-05-01"))],
            film_of("Deep Orbit", 0, 0),
            vec![
                receipt(
                    1111,
                    &[("title", "match"), ("year", "the name carries no year")],
                ),
                receipt(
                    1112,
                    &[("title", "match"), ("year", "the name carries no year")],
                ),
            ],
        ),
        (vec![], film_of("A Film Nobody Filmed", 2030, 0), vec![]),
    ];
    for (answers, search, want) in cases {
        let (_rig, tmdb) = rig(&answers);
        assert_eq!(several(climb(&tmdb, search).unwrap()), want);
    }
}

#[test]
fn the_names_of_the_episodes_tell_two_series_apart() {
    let season = |names: [&str; 3]| {
        let episode =
            |(number, name): (i64, &&str)| json!({"episode_number": number, "name": name});
        json!({"episodes": (1..).zip(&names).map(episode).collect::<Vec<_>>()})
    };
    let (rig, tmdb) = rig(&[
        (
            "/3/search/tv",
            json!({"results": [show(2101, "Ruckus", "2004-01-21", "GB"), show(2102, "Ruckus", "2011-01-17", "US")]}),
        ),
        (
            "/3/tv/2101/season/1",
            season(["Pilot", "The Fog", "The Keeper"]),
        ),
        (
            "/3/tv/2102/season/1",
            season(["Pilot", "Low Water", "High Water"]),
        ),
    ]);
    let clue = |episode, title: &str| Clue {
        season: 1,
        episode,
        title: title.to_owned(),
    };
    let search = Search {
        episodes: vec![clue(1, "Pilot"), clue(2, "Fog"), clue(3, "The Keeper")],
        ..search_for(Kind::Series, "Ruckus", 0)
    };
    assert_eq!(
        climb(&tmdb, search),
        Ok(found(2101, "title and episode names"))
    );
    assert_eq!(
        rig.requests(),
        [
            "/3/search/tv?query=Ruckus",
            "/3/tv/2101/season/1",
            "/3/tv/2102/season/1"
        ]
    );
}

#[test]
fn a_provider_that_fails_ends_the_search() {
    let two = json!({"results": [film(1111, "Deep Orbit", "1977-05-01"), film(1112, "Deep Orbit", "1977-06-05")]});
    for (refused, answers) in [
        ("/3/search/movie?query=Deep+Orbit&year=1977", vec![]),
        ("/3/search/movie?query=Deep+Orbit&year=1976", vec![]),
        ("/3/movie/1111", vec![("/3/search/movie", two)]),
    ] {
        let (rig, tmdb) = rig(&answers);
        rig.answer_with(refused, 500, b"down");
        let failed = climb(&tmdb, film_of("Deep Orbit", 1977, 121)).unwrap_err();
        assert!(failed.answered_with(500), "{refused}");
    }
}

#[test]
fn every_recorded_title_has_the_same_year_and_country() {
    for recorded in crate::facts::recorded::names().titles {
        let (search, country) = without_qualifier(search_for(Kind::Series, &recorded.text, 0));
        let want = (recorded.title, recorded.year, recorded.country);
        assert_eq!(
            (search.title, search.year, country),
            want,
            "{:?}",
            recorded.text
        );
    }
}
