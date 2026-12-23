use super::*;
use crate::catalog::theme::Theme;

fn season(theme: &str, from: &str, to: &str) -> Season {
    Season {
        theme: theme.into(),
        from: Day::parse(from).unwrap(),
        to: Day::parse(to).unwrap(),
    }
}

fn day(month: u8, day: u8) -> Date {
    on(2026, month, day)
}

fn on(year: i64, month: u8, day: u8) -> Date {
    Date { year, month, day }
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
                   {"theme":"leap","from":"02-29","to":"03-01"},
                   {"theme":"thanksgiving","from":"thanksgiving-7","to":"thanksgiving"},
                   {"theme":"easter","from":"easter-46","to":"easter+1"}]"#;
    assert_eq!(
        parse(json),
        [
            season("christmas", "12-01", "12-26"),
            season("leap", "02-29", "03-01"),
            season("thanksgiving", "thanksgiving-7", "thanksgiving"),
            season("easter", "easter-46", "easter+1")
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
        r#"[{"theme":"christmas","from":"advent","to":"12-26"}]"#,
        r#"[{"theme":"christmas","from":"thanksgiving1","to":"12-26"}]"#,
        r#"[{"theme":"christmas","from":"thanksgiving+","to":"12-26"}]"#,
        r#"[{"theme":"christmas","from":"thanksgiving+-1","to":"12-26"}]"#,
        r#"[{"theme":"christmas","from":"thanksgiving+31","to":"12-26"}]"#,
        r#"[{"theme":"christmas","from":"easter-61","to":"12-26"}]"#,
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

// The dates are from a calendar and not from the code: the fourth Thursday of
// November, and Easter Sunday of the Western churches, with the earliest and
// the latest of each.
#[test]
fn a_holiday_that_moves_is_found_in_each_year() {
    let cases = [
        ("thanksgiving", 2026, "11-26"),
        ("thanksgiving", 2027, "11-25"),
        ("thanksgiving", 2028, "11-23"),
        ("thanksgiving", 2029, "11-22"),
        ("thanksgiving", 2030, "11-28"),
        ("thanksgiving+1", 2027, "11-26"),
        ("thanksgiving-7", 2029, "11-15"),
        ("easter", 2024, "03-31"),
        ("easter", 2026, "04-05"),
        ("easter", 2027, "03-28"),
        ("easter", 2038, "04-25"),
        ("easter", 2285, "03-22"),
        ("easter-46", 2027, "02-10"),
        ("easter+49", 2027, "05-16"),
    ];
    for (text, year, want) in cases {
        assert_eq!(
            Day::parse(text).unwrap().in_year(year),
            want,
            "{text} {year}"
        );
    }
}

#[test]
fn a_season_follows_the_holiday_from_year_to_year() {
    let seasons = [
        season("thanksgiving", "thanksgiving-7", "thanksgiving"),
        season("christmas", "thanksgiving+1", "01-06"),
    ];
    let held = [held("thanksgiving", 9, 0), held("christmas", 9, 0)];
    let cases = [
        (on(2027, 11, 17), vec![]),
        (on(2027, 11, 18), vec!["THANKSGIVING"]),
        (on(2027, 11, 25), vec!["THANKSGIVING"]),
        (on(2027, 11, 26), vec!["CHRISTMAS"]),
        (on(2028, 1, 6), vec!["CHRISTMAS"]),
        (on(2028, 1, 7), vec![]),
        (on(2028, 11, 23), vec!["THANKSGIVING"]),
        (on(2028, 11, 24), vec!["CHRISTMAS"]),
    ];
    for (today, want) in cases {
        assert_eq!(headings(&seasons, &held, today), want, "{today:?}");
    }
}

// Thanksgiving is on November 26 in 2026 and on the 23rd in 2028. A season
// from the 25th to the holiday would otherwise last a year in 2028.
#[test]
fn a_season_that_the_holiday_ends_before_it_starts_has_no_day_that_year() {
    let season = season("thanksgiving", "11-25", "thanksgiving");
    assert!(season.holds(on(2026, 11, 25)));
    for today in [on(2028, 11, 22), on(2028, 11, 25), on(2028, 6, 1)] {
        assert!(!season.holds(today), "{today:?}");
    }
}

#[test]
fn a_long_season_from_or_to_a_holiday_keeps_all_its_days() {
    let warm = season("summer", "easter+1", "10-31");
    let cold = season("summer", "10-01", "easter");
    let cases = [
        (&warm, on(2027, 3, 28), false),
        (&warm, on(2027, 3, 29), true),
        (&warm, on(2027, 10, 31), true),
        (&cold, on(2027, 3, 28), true),
        (&cold, on(2027, 3, 29), false),
        (&cold, on(2027, 10, 1), true),
        (&cold, on(2027, 12, 31), true),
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
