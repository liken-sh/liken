use std::collections::BTreeMap;

use serde::Deserialize;

use super::*;
use crate::dialogue::evidence::Spread;
use crate::recorded;

#[derive(Debug, Deserialize)]
struct Case {
    kind: String,
    title: String,
    plot: String,
    tagline: String,
    released: String,
    genres: Vec<String>,
    tags: Vec<RecordedTag>,
    votes: i64,
    dialogue: Vec<RecordedSpread>,
    seconds: i64,
    stated: i64,
    measured: i64,
    pictures: Vec<(i64, i64, i64)>,
    themes: Vec<Theme>,
}

#[derive(Debug, Deserialize)]
struct RecordedTag {
    name: String,
    class: bool,
}

#[derive(Debug, Deserialize)]
struct RecordedSpread {
    theme: String,
    lines: i64,
    tenths: i64,
}

#[derive(Debug, Deserialize, PartialEq)]
struct Theme {
    theme: String,
    name: String,
    season: bool,
    score: i64,
    evidence: Vec<(String, i64, String)>,
}

fn household() -> Vec<Subgenre> {
    let named = |theme: &str, name: &str| Subgenre {
        theme: theme.to_owned(),
        name: name.to_owned(),
        ..Subgenre::default()
    };
    let black_and_white = "BlackAndWhite".to_owned();
    vec![
        Subgenre {
            keywords: vec![" Heist ".to_owned(), "robbery film".to_owned()],
            ..named("heist", "Heists")
        },
        Subgenre {
            max_minutes: 40,
            ..named("short", "Short Films")
        },
        Subgenre {
            picture: black_and_white.clone(),
            ..named("black-and-white", "Black and White")
        },
        Subgenre {
            keywords: vec!["film noir".to_owned()],
            picture: black_and_white,
            max_minutes: 30,
            ..named("noir", "Noir")
        },
    ]
}

#[test]
fn every_recorded_title_has_the_same_themes() {
    recorded::each("themes/scores.jsonl", |case: Case| {
        let said = format!("{case:?}");
        let subject = Subject {
            item: "movie:tmdb:1001".to_owned(),
            kind: ["movies", "series", "episodes"]
                .into_iter()
                .find(|kind| *kind == case.kind)
                .unwrap(),
            title: case.title,
            plot: case.plot,
            tagline: case.tagline,
            released: case.released,
            genres: case.genres,
            tags: case
                .tags
                .into_iter()
                .map(|tag| Tag {
                    name: tag.name,
                    class: tag.class,
                })
                .collect(),
            imdb_votes: case.votes,
            dialogue: case
                .dialogue
                .into_iter()
                .map(|spread| Evidence {
                    vocabulary: crate::themes::vocabulary::VERSION,
                    themes: BTreeMap::from([(
                        spread.theme,
                        Spread {
                            lines: spread.lines,
                            tenths: spread.tenths,
                        },
                    )]),
                })
                .collect(),
            seconds: case.seconds,
            stated: case.stated,
            measured: case.measured,
            pictures: case
                .pictures
                .into_iter()
                .map(|(lit, colorless, seconds)| Pictures {
                    lit,
                    colorless,
                    seconds,
                })
                .collect(),
        };
        let themes: Vec<Theme> = themes_of(&subject, &household())
            .into_iter()
            .map(|row| Theme {
                theme: row.theme,
                name: row.name,
                season: row.season,
                score: row.score,
                evidence: row
                    .evidence
                    .into_iter()
                    .map(|point| (point.signal.to_owned(), point.points, point.detail))
                    .collect(),
            })
            .collect();
        assert_eq!(themes, case.themes, "{said}");
    });
}
