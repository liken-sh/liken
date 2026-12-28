use iced_winit::core::font::Weight;

use super::*;
use crate::screens::foot::Foot;
use crate::screens::series::tests::serials::{Serials, page};
use crate::views::screen::FRAME;

// A row wholly under the region's top keeps its text, and a row the
// region's top cuts draws none of it, so no caption hangs under pictures
// that are cut away.
#[test]
fn a_row_cut_at_the_top_of_the_region_draws_no_text() {
    let top = 154.0;
    let cases = [
        (area(96.0, 200.0, 1728.0, 380.0), top),
        (area(96.0, 154.0, 1728.0, 380.0), top),
        (area(96.0, 150.0, 1728.0, 380.0), 530.0),
        (area(96.0, -100.0, 1728.0, 380.0), 280.0),
    ];
    for (row, line) in cases {
        assert_eq!(captions_line(row, top), line, "{row:?}");
    }
}

// Fifteen names fill one line in the regular face and start a second one in
// semibold, so the page is a line longer there.
#[test]
fn the_last_studio_stands_inside_the_page_in_the_weight_of_the_page() {
    let (mut page, _) = page(Serials::default());
    page.foot = Foot::of(&vec!["A Studio".to_string(); 15], &[]);
    page.focus = Focus::Studio(14);
    page.weight = Weight::Semibold;
    let placed = placed(&page, FRAME);
    let last = studio_box(&page, &placed, 14).expect("the last studio");
    let top = placed.region.y - placed.offset;
    assert!(last.y > top + placed.layout.foot);
    assert!(last.y + last.height <= top + placed.layout.content);
}
