// What a series page says about recommendations: the line that names who
// recommended it, which the header makes room for only where there is one,
// and the mark at the end of the playback row.

use super::*;
use crate::views::screen::FRAME;

use super::super::page::{placed, row_at};
use crate::views::byline;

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
    let line = plain.head().episode - plain.head().by;
    for by in [&["ada"][..], &["ada", "bo", "cy"]] {
        let named = told(by, true);
        let more = named.head().foot - plain.head().foot;
        assert!(more > byline::height(), "{by:?}");
        assert!(named.head().episode >= named.head().by + byline::height());
        assert!(line < byline::height(), "the plain header keeps no room");
        assert_eq!(
            placed(&named, FRAME).region.y,
            placed(&plain, FRAME).region.y + more,
            "{by:?}"
        );
        assert_eq!(row_at(&named, FRAME).y, row_at(&plain, FRAME).y + more);
    }
}

// Every place on the row, from its first button to its last mark, and each
// one stands to the right of the one before it on the row's middle line.
#[test]
fn right_reaches_every_place_on_the_row_and_the_mark_is_the_last() {
    for trailer in [true, false] {
        let mut page = told(&[], trailer);
        page.key("up", &mut Serials::default());
        let mut around = page.marked(FRAME).expect("the first button");
        let places = page.row().len();
        assert_eq!(page.focus, page.row()[0]);
        for _ in 1..places {
            page.key("right", &mut Serials::default());
            let next = page.marked(FRAME).expect("a button or a mark");
            assert!(next.x > around.x, "{:?}", page.focus);
            assert!((next.center_y() - around.center_y()).abs() < 1e-3);
            around = next;
        }
        assert_eq!(page.focus, Focus::Buttons(usize::from(trailer)));
        assert_eq!(page.telling(), Some(usize::from(trailer)));
        assert!(around.x + around.width <= FRAME.width);
    }
}

#[test]
fn a_page_with_nobody_away_has_no_mark() {
    let mut page = told(&[], true);
    page.told.offered = false;
    assert_eq!(page.telling(), None);
    assert_eq!(page.row().last(), Some(&Focus::Buttons(0)));
}

#[test]
fn enter_on_the_mark_asks_who_would_like_the_series() {
    let mut page = told(&[], false);
    page.focus = Focus::Buttons(0);
    let Step::Recommend(subject) = page.key("enter", &mut Serials::default()) else {
        panic!("the mark asks for no picker");
    };
    assert_eq!(
        (subject.id.as_str(), subject.title.as_str()),
        (SERIES, "Serial One")
    );
}
