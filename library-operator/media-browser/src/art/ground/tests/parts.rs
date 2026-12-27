use image::{Rgb, RgbImage};

use super::{BLACK, HALF, Page, SHAPES, WHITE, edged, plain};

// The left edge changes from one color to the other at the middle row.
fn split(top: Rgb<u8>, foot: Rgb<u8>) -> RgbImage {
    RgbImage::from_fn(640, 360, |_, y| if y < 180 { top } else { foot })
}

// The mean of the red of one block of the dither.
fn red(page: &Page, x: u32, y: u32) -> f32 {
    let sum: u32 = (0..16)
        .map(|at| u32::from(page.stored(x + at % 4, y + at / 4)[0]))
        .sum();
    sum as f32 / 16.0
}

// The largest change from one of these readings to the next.
fn steepest(readings: impl Iterator<Item = f32>) -> f32 {
    let readings: Vec<f32> = readings.collect();
    readings
        .windows(2)
        .map(|pair| (pair[1] - pair[0]).abs())
        .fold(0.0, f32::max)
}

// White art past a black edge goes from 0 to 255 over some 360 pixels
// across and 300 down, so eight pixels are a few codes of it.
#[test]
fn the_fade_of_the_art_has_no_jump_across_or_down() {
    let art = RgbImage::from_fn(640, 360, |x, _| if x < 41 { BLACK } else { WHITE });
    for shape in SHAPES {
        let page = Page::of(&art, shape);
        let across = steepest((0..page.width / 4).map(|x| red(&page, x * 4, 40)));
        assert!(across > 1.0, "{shape:?}: the art shows");
        assert!(across < 18.0, "{shape:?}: {across} codes across");
    }
    for shape in [SHAPES[0], SHAPES[1]] {
        let page = Page::of(&art, shape);
        let down = steepest((0..page.height / 4).map(|y| red(&page, 900, y * 4)));
        assert!(down > 1.0, "{shape:?}: the art ends");
        assert!(down < 20.0, "{shape:?}: {down} codes down");
    }
}

// The art of a film still shows at row 600, which is under the first row of
// stills on the page of a series.
#[test]
fn the_art_of_a_film_reaches_further_down_than_the_art_of_a_series() {
    let art = edged(BLACK, WHITE);
    let [film, series] = [SHAPES[0], SHAPES[1]].map(|shape| Page::of(&art, shape).pixel(1900, 600));
    assert!(film[0] > 60, "{film:?}");
    assert_eq!(series, [0, 0, 0, 255]);
}

// The art of a card is 495 rows high on a card of 432, and 9 of the 63 it
// loses come off the top. Its middle row is then at 238, and not at 247
// or 216.
#[test]
fn a_card_cuts_more_off_the_foot_of_the_art_than_off_its_top() {
    let card = Page::of(&split(BLACK, WHITE), SHAPES[2]);
    assert!(card.pixel(1700, 232)[0] < 20);
    assert!(card.pixel(1700, 244)[0] > 180);
}

// Both of these are more vivid than a page may be.
#[test]
fn a_vivid_edge_makes_a_page_of_limited_chroma() {
    for vivid in [Rgb([0, 0, 255]), Rgb([255, 0, 255])] {
        let color = Page::of(&plain(vivid), SHAPES[0]).color();
        assert!((0.10..0.165).contains(&color.chroma), "{}", color.chroma);
    }
}

// A light page of this blue is past what a panel can show. It gives up some
// chroma and stays blue.
#[test]
fn a_color_a_panel_cannot_show_gets_paler_and_keeps_its_hue() {
    let color = Page::of(&plain(Rgb([100, 140, 255])), SHAPES[0]).color();
    assert!(color.pale);
    assert!((0.05..0.15).contains(&color.chroma), "{}", color.chroma);
    assert!((-1.8..-1.4).contains(&color.hue), "{}", color.hue);
}

// The edge changes color at one row, and the page takes most of its height
// for the same change.
#[test]
fn a_hard_change_down_the_edge_is_a_slow_change_down_the_page() {
    let page = Page::of(&split(Rgb([120, 20, 20]), Rgb([20, 20, 120])), SHAPES[0]);
    let down = || (0..page.height / 4).map(|y| red(&page, 0, y * 4));
    let whole = down().next().unwrap() - down().next_back().unwrap();
    assert!(whole > 20.0, "{whole} codes in all");
    let step = steepest(down());
    assert!(step < whole / 20.0, "{step} of {whole} codes at once");
}

#[test]
fn the_colors_of_a_page_are_the_colors_at_its_two_ends() {
    let page = Page::of(&split(Rgb([120, 20, 20]), Rgb([20, 20, 120])), SHAPES[0]);
    let color = page.color();
    for (end, y) in [(color.top, 0), (color.foot, 1080 / HALF - 4)] {
        assert!((end.r * 255.0 - red(&page, 0, y)).abs() < 0.01);
    }
    assert!(color.top.r > color.foot.r + 0.05);
}
