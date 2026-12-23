use super::*;
use crate::catalog::theme::Theme;

fn season(theme: &str, from: &str, to: &str) -> Season {
    Season {
        theme: theme.into(),
        from: from.into(),
        to: to.into(),
    }
}

fn day(month: u8, day: u8) -> Date {
    Date {
        year: 2026,
        month,
        day,
    }
}

fn held(slug: &str, titles: u64, episodes: u64) -> Held {
    Held {
        theme: Theme {
            slug: slug.into(),
            name: slug.to_uppercase().into(),
        },
        seasonal: true,
        titles,
        episodes,
    }
}

// The headings of the strips a day shows.
fn headings(seasons: &[Season], held: &[Held], today: Date) -> Vec<String> {
    strips(seasons, held, today)
        .iter()
        .map(|query| query.name(""))
        .collect()
}

#[test]
fn the_list_reads_as_the_operator_writes_it() {
    let json = r#"[{"theme":"christmas","name":"Christmas","from":"12-01","to":"12-26","new":1},
                   {"theme":"leap","from":"02-29","to":"03-01"}]"#;
    assert_eq!(
        parse(json),
        [
            season("christmas", "12-01", "12-26"),
            season("leap", "02-29", "03-01")
        ]
    );
}

#[test]
fn text_that_names_no_season_reads_as_none() {
    let cases = [
        "",
        " ",
        "[]",
        "null",
        "christmas",
        r#"{"theme":"christmas","from":"12-01","to":"12-26"}"#,
        r#"["christmas"]"#,
        r#"[{"from":"12-01","to":"12-26"}]"#,
        r#"[{"theme":"christmas","from":"12-01"}]"#,
        r#"[{"theme":"christmas","from":"12-01","to":"13-01"}]"#,
        r#"[{"theme":"christmas","from":"12-1","to":"12-26"}]"#,
        r#"[{"theme":"christmas","from":"02-30","to":"12-26"}]"#,
        r#"[{"theme":"christmas","from":1201,"to":1226}]"#,
    ];
    for json in cases {
        assert_eq!(parse(json), [], "{json}");
    }
}

#[test]
fn a_bad_entry_leaves_the_others() {
    let json = r#"[{"theme":"easter"},{"theme":"summer","from":"06-15","to":"08-31"}]"#;
    assert_eq!(parse(json), [season("summer", "06-15", "08-31")]);
}

#[test]
fn a_season_holds_both_its_ends_and_may_cross_the_new_year() {
    let christmas = season("christmas", "12-01", "12-26");
    let winter = season("summer", "12-01", "02-29");
    let cases = [
        (&christmas, day(11, 30), false),
        (&christmas, day(12, 1), true),
        (&christmas, day(12, 26), true),
        (&christmas, day(12, 27), false),
        (&winter, day(11, 30), false),
        (&winter, day(12, 31), true),
        (&winter, day(1, 1), true),
        (&winter, day(2, 28), true),
        (&winter, day(3, 1), false),
    ];
    for (season, today, holds) in cases {
        assert_eq!(season.holds(today), holds, "{season:?} {today:?}");
    }
}

#[test]
fn each_strip_shows_only_where_enough_titles_fill_it() {
    let seasons = [season("thanksgiving", "11-15", "11-30")];
    let cases = [
        ((4, 4), vec!["THANKSGIVING", "THANKSGIVING episodes"]),
        ((2, 23), vec!["THANKSGIVING episodes"]),
        ((51, 0), vec!["THANKSGIVING"]),
        ((3, 3), vec![]),
    ];
    for ((titles, episodes), want) in cases {
        let held = [held("thanksgiving", titles, episodes)];
        assert_eq!(headings(&seasons, &held, day(11, 20)), want);
    }
    let held = [held("thanksgiving", 9, 9)];
    assert!(headings(&seasons, &held, day(12, 1)).is_empty());
    assert!(headings(&seasons, &[], day(11, 20)).is_empty());
    assert!(headings(&[], &held, day(11, 20)).is_empty());
}

#[test]
fn the_shorter_of_two_seasons_shows_and_gives_way_where_it_has_no_strip() {
    let seasons = [
        season("summer", "12-01", "02-28"),
        season("valentine", "02-07", "02-14"),
    ];
    let both = [held("summer", 9, 0), held("valentine", 9, 0)];
    assert_eq!(headings(&seasons, &both, day(2, 10)), ["VALENTINE"]);
    assert_eq!(headings(&seasons, &both, day(2, 15)), ["SUMMER"]);
    let bare = [held("summer", 9, 0), held("valentine", 1, 0)];
    assert_eq!(headings(&seasons, &bare, day(2, 10)), ["SUMMER"]);
}
