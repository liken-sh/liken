use std::sync::Arc;
use std::thread;

use iced_winit::core::Color;
use image::{Rgb, RgbImage};

use super::compose::compose;
use super::layout::layout;
use super::readable::contrast;
use super::{PageColor, Shape, tone};
use crate::look::Ink;

// The corner of the page under the clock.
mod corner;
// What each part of the layout and of the page color gives the picture.
mod parts;
// The pages of this version of the composition, as files.
mod stored;

const WHITE: Rgb<u8> = Rgb([255, 255, 255]);
const BLACK: Rgb<u8> = Rgb([0, 0, 0]);
const YELLOW: Rgb<u8> = Rgb([240, 200, 20]);
const NAVY: Rgb<u8> = Rgb([20, 30, 90]);
const MIDDLE: Rgb<u8> = Rgb([110, 110, 110]);

// Every page here is at half the logical size, so a test composes a quarter
// of the pixels. The places in the tests are logical.
const SHAPES: [(Shape, u32, u32); 3] = [
    (Shape::Film, 960, 540),
    (Shape::Series, 960, 540),
    (Shape::Card, 864, 216),
];
const HALF: u32 = 2;

struct Page {
    rgba: Arc<[u8]>,
    width: u32,
    height: u32,
}

impl Page {
    fn of(art: &RgbImage, (shape, width, height): (Shape, u32, u32)) -> Self {
        Self {
            rgba: shape.compose(art, width, height),
            width,
            height,
        }
    }

    fn stored(&self, x: u32, y: u32) -> [u8; 4] {
        self.rgba.as_chunks::<4>().0[(y * self.width + x) as usize]
    }

    // The pixel at a logical place.
    fn pixel(&self, x: u32, y: u32) -> [u8; 4] {
        self.stored(x / HALF, y / HALF)
    }

    fn color(&self) -> PageColor {
        PageColor::read(&self.rgba, self.width, self.height)
    }

    // The lowest contrast of this color with any pixel of these columns.
    fn worst(&self, ink: Color, columns: std::ops::Range<u32>) -> f32 {
        let ink = luminance(ink);
        (columns.start / HALF..columns.end / HALF)
            .flat_map(|x| (0..self.height).map(move |y| (x, y)))
            .map(|(x, y)| {
                let [red, green, blue, _] = self.stored(x, y);
                contrast(ink, luminance(Color::from_rgb8(red, green, blue)))
            })
            .fold(f32::MAX, f32::min)
    }
}

fn luminance(color: Color) -> f32 {
    tone::luminance([color.r, color.g, color.b].map(tone::decoded))
}

fn plain(color: Rgb<u8>) -> RgbImage {
    RgbImage::from_pixel(640, 360, color)
}

// The left tenth in one color, and the rest in another.
fn edged(edge: Rgb<u8>, rest: Rgb<u8>) -> RgbImage {
    RgbImage::from_fn(640, 360, |x, _| if x < 64 { edge } else { rest })
}

#[test]
fn a_page_is_light_or_dark_by_the_left_edge_of_its_art() {
    let cases = [
        (edged(WHITE, BLACK), true),
        (edged(YELLOW, NAVY), true),
        (edged(BLACK, WHITE), false),
        (edged(NAVY, YELLOW), false),
        (edged(MIDDLE, WHITE), false),
    ];
    for (art, pale) in &cases {
        for shape in SHAPES {
            assert_eq!(Page::of(art, shape).color().pale, *pale, "{shape:?}");
        }
    }
}

#[test]
fn every_pixel_of_a_page_is_opaque() {
    for shape in SHAPES {
        let page = Page::of(&edged(YELLOW, NAVY), shape);
        assert!(page.rgba.as_chunks::<4>().0.iter().all(|p| p[3] == 255));
    }
}

// The colors the browser draws a page of this shape in.
fn ink_of(page: &PageColor, shape: Shape) -> Ink {
    match shape {
        Shape::Card => Ink::card(page),
        Shape::Film | Shape::Series => Ink::on(page),
    }
}

// The art of a card starts at x 860, past the end of its text at 764.
#[test]
fn both_inks_read_across_the_page_color_of_every_kind_of_page() {
    let arts = [WHITE, YELLOW, Rgb([0, 200, 255]), MIDDLE, NAVY, BLACK].map(plain);
    for art in &arts {
        for (shape, clear) in SHAPES.into_iter().zip([596, 596, 860]) {
            let page = Page::of(art, shape);
            let ink = ink_of(&page.color(), shape.0);
            assert!(page.worst(ink.text.color, 0..clear) >= 4.5, "{shape:?}");
            assert!(page.worst(ink.muted.color, 0..clear) >= 4.5, "{shape:?}");
            assert!(page.worst(ink.faint.color, 0..clear) >= 4.5, "{shape:?}");
            assert!(page.worst(ink.mark, 0..clear) >= 3.0, "{shape:?}");
        }
    }
}

// Black and white bars under the end of the text, in art with a plain edge.
fn barred(edge: Rgb<u8>, bars: Rgb<u8>) -> RgbImage {
    RgbImage::from_fn(640, 360, |x, y| match x > 41 && y / 12 % 2 == 0 {
        true => bars,
        false => edge,
    })
}

#[test]
fn both_inks_read_to_the_end_of_the_text_over_a_hard_shape() {
    let arts = [
        barred(WHITE, BLACK),
        barred(YELLOW, BLACK),
        barred(MIDDLE, WHITE),
    ];
    for art in &arts {
        for shape in [SHAPES[0], SHAPES[1]] {
            let page = Page::of(art, shape);
            let ink = ink_of(&page.color(), shape.0);
            assert!(page.worst(ink.text.color, 96..796) >= 4.5, "{shape:?}");
            assert!(page.worst(ink.muted.color, 96..796) >= 4.5, "{shape:?}");
        }
    }
}

// The later start changes the fade alone: the art past it is the same.
#[test]
fn a_later_start_leaves_the_picture_past_the_fade_as_it_was() {
    let hard = Page::of(&barred(YELLOW, BLACK), SHAPES[0]);
    assert_eq!(hard.pixel(1160, 40), [240, 200, 20, 255]);
    assert_eq!(hard.pixel(1160, 10), [0, 0, 0, 255]);
}

// The mean of black and white stripes is a light grey in linear light and a
// middle grey in 8-bit codes, and only the first is what the eye sees.
#[test]
fn the_edge_is_averaged_in_linear_light() {
    let striped = RgbImage::from_fn(1920, 1080, |x, _| if x % 2 == 0 { WHITE } else { BLACK });
    assert!(Page::of(&striped, SHAPES[0]).color().pale);
}

#[test]
fn every_color_on_a_page_is_opaque() {
    for art in [WHITE, YELLOW, NAVY, BLACK].map(plain) {
        let ink = Ink::on(&Page::of(&art, SHAPES[0]).color());
        for color in [
            ink.text.color,
            ink.muted.color,
            ink.faint.color,
            ink.named.color,
            ink.accent,
            ink.mark,
            ink.breath,
            ink.rule,
            ink.track,
            ink.held,
            ink.slot,
        ] {
            assert_eq!(color.a, 1.0);
        }
    }
}

// A light page's empty slot is a light tint of the page, so a row of them
// does not flash as its faces land. A dark page keeps the dark slot.
#[test]
fn an_empty_slot_is_a_tint_of_a_light_page_and_its_name_reads() {
    let light = [WHITE, YELLOW, Rgb([0, 200, 255])].map(|color| (color, true));
    let dark = [NAVY, BLACK].map(|color| (color, false));
    for (art, tinted) in light.into_iter().chain(dark) {
        let page = Page::of(&plain(art), SHAPES[0]).color();
        let ink = Ink::on(&page);
        let slot = luminance(ink.slot);
        assert!(contrast(luminance(ink.named.color), slot) >= 4.5, "{art:?}");
        assert_eq!(ink.slot != Ink::black().slot, tinted, "{art:?}");
        assert_eq!(
            contrast(slot, luminance(page.foot)) < 1.6,
            tinted || slot < 0.02,
            "{art:?}"
        );
    }
}

// The art shows in its own colors at the top right, and the page color is
// all there is at the left and under the picture.
#[test]
fn the_art_keeps_its_colors_and_leaves_the_text_and_the_rows_clear() {
    let art = edged(BLACK, WHITE);
    let white = [255, 255, 255, 255];
    let black = [0, 0, 0, 255];
    for (shape, clear) in [(SHAPES[0], 750), (SHAPES[1], 566)] {
        let page = Page::of(&art, shape);
        assert_eq!(page.pixel(1900, 10), white);
        assert_eq!(page.pixel(1900, 280), white);
        assert_eq!(page.pixel(590, 10), black);
        assert_eq!(page.pixel(1900, clear), black);
        assert_eq!(page.pixel(1900, 1079), black);
    }
    let card = Page::of(&art, SHAPES[2]);
    assert_eq!(card.pixel(1700, 431), white);
    assert_eq!(card.pixel(855, 431), black);
}

// A white card on the black home page would be by far the brightest thing on
// the screen. The limit is even over the whole card, so the art's white and
// the page's white stay one white.
#[test]
fn a_white_card_is_limited_and_a_white_page_is_not() {
    let art = plain(WHITE);
    let card = Page::of(&art, SHAPES[2]);
    let page = Page::of(&art, SHAPES[0]);
    let limited = luminance(card.color().top);
    assert!((limited - 0.60).abs() < 0.01, "{limited}");
    assert!(card.pixel(1700, 200)[0].abs_diff(card.pixel(4, 200)[0]) <= 1);
    assert_eq!(page.pixel(4, 200), [255; 4]);
}

// A page color of 0.7 of a code draws as seven pixels in ten at the upper
// code, so the mean of a block is the color and no band shows.
#[test]
fn a_slow_change_down_the_page_is_dithered_and_has_no_bands() {
    let art = RgbImage::from_fn(640, 360, |_, y| Rgb([20 + (y / 12) as u8; 3]));
    let page = Page::of(&art, SHAPES[0]);
    let means: Vec<f32> = (0..540 / 4)
        .map(|block| {
            let sum: u32 = (0..16)
                .map(|at| u32::from(page.stored(at % 4, block * 4 + at / 4)[0]))
                .sum();
            sum as f32 / 16.0
        })
        .collect();
    assert!(means[134] - means[0] > 1.0, "the page has a change to draw");
    let steepest = means
        .windows(2)
        .map(|pair| (pair[1] - pair[0]).abs())
        .fold(0.0, f32::max);
    assert!(steepest <= 0.3, "a step of {steepest} codes");
}

// A picture of a strong color keeps its hue on a light page, and gives up
// chroma where the panel cannot show it.
#[test]
fn a_page_takes_the_hue_of_its_edge() {
    let page = Page::of(&plain(YELLOW), SHAPES[0]).color();
    assert!(page.top.r > page.top.b + 0.3);
    assert!((1.2..1.9).contains(&page.hue), "{}", page.hue);
    assert!((0.10..=0.17).contains(&page.chroma), "{}", page.chroma);
    let ink = Ink::on(&page);
    let text = ink.text.color;
    assert!(text.r > text.b, "dark text is in the page's hue");
}

#[test]
fn the_page_color_is_the_same_at_every_size() {
    let art = edged(YELLOW, NAVY);
    let small = Page::of(&art, (Shape::Film, 683, 384)).color();
    let large = Page::of(&art, (Shape::Film, 1920, 1080)).color();
    assert!((small.top.r - large.top.r).abs() < 0.004);
    assert!((small.foot.b - large.foot.b).abs() < 0.004);
}

// Every width is one of a frame 1080 logical rows high, or of the same frame
// at another scale.
#[test]
fn the_art_stays_out_of_the_text_column_on_every_panel() {
    let panels = [
        (1920, 1080),
        (3840, 2160),
        (1366, 768),
        (1280, 720),
        (1920, 1200),
        (1440, 1080),
        (2560, 1080),
        (3840, 1080),
    ];
    for (width, height) in panels {
        let unit = height as f32 / 1080.0;
        for shape in [Shape::Film, Shape::Series] {
            let layout = layout(width, height, shape);
            let starts = layout.columns.start as f32 + layout.left.0;
            assert!(starts >= 594.0 * unit, "{width}x{height}: {starts}");
            assert_eq!(layout.columns.end, width as usize);
            assert!(layout.rows as f32 <= 757.0 * unit, "{width}x{height}");
        }
    }
}

// The art is cut to the page's shape and never stretched, so a square in the
// art is a square on the page.
#[test]
fn art_of_any_shape_is_cut_and_not_stretched() {
    for (width, height) in [(1920, 800), (1000, 1000), (1000, 1500), (640, 360)] {
        let art = RgbImage::from_fn(width, height, |x, y| {
            let away = |at: u32, of: u32| at.abs_diff(of / 2);
            match away(x, width) < 40 && away(y, height) < 40 {
                true => WHITE,
                false => BLACK,
            }
        });
        let page = Page::of(&art, SHAPES[0]);
        let lit = |x, y| page.pixel(x, y)[0] > 128;
        let across = (0..1920).step_by(2).filter(|x| lit(*x, 378)).count();
        let down = (0..1080).step_by(2).filter(|y| lit(1248, *y)).count();
        assert!(across >= 20, "{width}x{height}: {across}");
        assert!(
            across.abs_diff(down) <= 3,
            "{width}x{height}: {across} by {down}"
        );
    }
}

#[test]
fn a_picture_of_a_few_pixels_still_makes_a_page() {
    for (width, height) in [(1, 1), (3, 200), (200, 3)] {
        let art = RgbImage::from_pixel(width, height, WHITE);
        assert!(Page::of(&art, SHAPES[0]).color().pale);
        assert!(Page::of(&art, SHAPES[2]).color().pale);
    }
}

// Black takes no other path to its pixels than any other color, and it is
// black on the page in every part of the fade.
#[test]
fn black_art_makes_a_black_page() {
    for shape in SHAPES {
        let page = Page::of(&plain(BLACK), shape);
        let mut pixels = page.rgba.as_chunks::<4>().0.iter();
        assert!(pixels.all(|pixel| *pixel == [0, 0, 0, 255]), "{shape:?}");
    }
}

// No system gives a thread this much stack, so the start of it fails as it
// does at the limit of threads.
#[test]
fn a_page_is_whole_where_the_system_refuses_the_second_thread() {
    let refused = || thread::Builder::new().stack_size(1 << 50);
    assert!(refused().spawn(|| ()).is_err());
    let art = edged(YELLOW, NAVY);
    for (shape, width, height) in SHAPES {
        let page = compose(&art, width, height, shape, refused());
        assert!(page == shape.compose(&art, width, height), "{shape:?}");
    }
}
