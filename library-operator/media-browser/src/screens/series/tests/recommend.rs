// What a series page says about recommendations: the line that names who
// recommended it, which the header makes room for only where there is one,
// and the mark at the end of the series' own row.

use super::*;
use crate::views::screen::FRAME;

use super::super::layout::{self, GAP};
use super::super::page::{placed, row_at, telling_at};
use crate::views::byline;
use crate::views::watch::MARK_HEIGHT;

// A page that these people recommended, with somebody away to recommend it
// to, and with a trailer or none.
fn told(by: &[&str], trailer: bool) -> Series {
    let (mut page, _) = page(Serials::default());
    page.trailer = trailer;
    page.told = Told {
        by: by.iter().map(|name| (*name).to_string()).collect(),
        to: Vec::new(),
        offered: true,
    };
    page
}

#[test]
fn the_header_has_a_line_more_only_where_somebody_recommended_the_series() {
    let plain = told(&[], true);
    let line = byline::height() + GAP;
    for by in [&["ada"][..], &["ada", "bo", "cy"]] {
        let named = told(by, true);
        assert_eq!(named.head(), layout::head(false) + line, "{by:?}");
        assert_eq!(
            placed(&named, FRAME).region.y,
            placed(&plain, FRAME).region.y + line,
            "{by:?}"
        );
        assert_eq!(row_at(&named, FRAME).y, row_at(&plain, FRAME).y + line);
    }
    assert_eq!(plain.head(), layout::head(false));
}

#[test]
fn the_mark_follows_the_trailer_and_starts_the_row_of_a_series_without_one() {
    let with = told(&[], true);
    let without = told(&[], false);
    let row = row_at(&with, FRAME);

    let after = telling_at(&with, FRAME).expect("somebody is away");
    let alone = telling_at(&without, FRAME).expect("somebody is away");

    assert!(after.x > row.x + 100.0);
    assert_eq!(alone.x, row.x);
    assert_eq!(after.height, MARK_HEIGHT);
    assert_eq!(after.y, alone.y);
}

#[test]
fn a_page_with_nobody_away_has_no_mark() {
    let mut page = told(&[], true);
    page.told.offered = false;
    assert_eq!(telling_at(&page, FRAME), None);
}

// A press up from the first row of stills reaches the series' own row, which
// is the mark alone on a series with no trailer.
#[test]
fn up_from_the_first_stills_reaches_the_row_and_right_reaches_the_mark() {
    let cases = [(true, "Trailer"), (false, "Recommend")];
    for (trailer, first) in cases {
        let mut page = told(&[], trailer);
        page.key("up", &mut Serials::default());
        assert_eq!(page.focus, Focus::Buttons(0));
        let mark = page.telling() == Some(0);
        assert_eq!(mark, first == "Recommend");
        page.key("right", &mut Serials::default());
        assert_eq!(page.focus, Focus::Buttons(usize::from(trailer)));
    }
}

#[test]
fn enter_on_the_mark_asks_who_would_like_the_series() {
    let mut page = told(&[], false);
    page.key("up", &mut Serials::default());
    let Step::Recommend(subject) = page.key("enter", &mut Serials::default()) else {
        panic!("the mark asks for no picker");
    };
    assert_eq!(
        (subject.id.as_str(), subject.title.as_str()),
        (SERIES, "Serial One")
    );
}
