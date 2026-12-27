use super::*;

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
