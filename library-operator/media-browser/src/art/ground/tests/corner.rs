use super::*;

// The strip's parts, and the picture beside them that no part of the change
// reaches, at logical places on a page 1920 wide.
const STRIP: (std::ops::Range<u32>, std::ops::Range<u32>) = (1532..1828, 90..124);
const FAR: (u32, u32) = (1100, 330);

impl Page {
    // The lowest contrast of the strip's words with what is behind them, less
    // the few pixels that may miss.
    fn under_the_strip(&self) -> f32 {
        let ink = luminance(Ink::over(&self.color(), self.strip_is_dark()).text.color);
        let mut all: Vec<f32> = STRIP
            .0
            .step_by(2)
            .flat_map(|x| STRIP.1.step_by(2).map(move |y| (x, y)))
            .map(|(x, y)| {
                let [red, green, blue, _] = self.pixel(x, y);
                contrast(ink, luminance(Color::from_rgb8(red, green, blue)))
            })
            .collect();
        all.sort_by(f32::total_cmp);
        all[all.len() / 50]
    }

    fn strip_is_dark(&self) -> bool {
        super::super::corner::pale(&self.rgba, self.width, self.height)
    }
}

// Art of one color at the left and another at the right, where the strip is.
fn split(left: Rgb<u8>, right: Rgb<u8>) -> RgbImage {
    RgbImage::from_fn(640, 360, |x, _| if x < 320 { left } else { right })
}

// Small squares of black and white, the hardest art to read words on.
fn checked() -> RgbImage {
    RgbImage::from_fn(640, 360, |x, y| match (x / 8 + y / 8) % 2 {
        0 => WHITE,
        _ => BLACK,
    })
}

#[test]
fn the_strips_words_read_on_the_art_of_every_page() {
    let arts = [
        plain(WHITE),
        plain(MIDDLE),
        plain(YELLOW),
        plain(BLACK),
        split(BLACK, WHITE),
        split(WHITE, NAVY),
        checked(),
    ];
    for (index, art) in arts.iter().enumerate() {
        for shape in [SHAPES[0], SHAPES[1]] {
            let worst = Page::of(art, shape).under_the_strip();
            assert!(worst >= 2.9, "art {index} {shape:?}: {worst}");
        }
    }
}

// The words go by the art behind them and not by the page.
#[test]
fn the_strips_words_are_dark_on_light_art_and_light_on_dark_art() {
    let cases = [
        (split(BLACK, WHITE), false, true),
        (split(WHITE, BLACK), true, false),
        (plain(WHITE), true, true),
        (plain(BLACK), false, false),
    ];
    for (art, pale, dark) in &cases {
        let page = Page::of(art, SHAPES[0]);
        assert_eq!(page.color().pale, *pale);
        assert_eq!(page.strip_is_dark(), *dark);
    }
}

// White art with black specks behind the clock. Dark words need the specks a
// little lighter. Light words would need a grey cloud on the white.
#[test]
fn a_light_picture_with_dark_marks_behind_the_clock_stays_light() {
    let art = RgbImage::from_fn(640, 360, |x, y| {
        match (500..590).contains(&x) && (40..62).contains(&y) && x % 12 < 7 {
            true => BLACK,
            false => WHITE,
        }
    });
    let page = Page::of(&art, SHAPES[0]);
    assert!(page.strip_is_dark());
    let beside = page.pixel(1700, 170)[0];
    assert!(beside > 225, "{beside}");
}

#[test]
fn art_that_the_words_read_on_is_not_changed() {
    let bright = Page::of(&split(BLACK, WHITE), SHAPES[0]);
    let deep = Page::of(&split(WHITE, NAVY), SHAPES[0]);
    for (x, y) in [(1540, 100), (1700, 107), (1820, 120), (1880, 20)] {
        assert_eq!(bright.pixel(x, y), [255; 4]);
        let Rgb([red, green, blue]) = NAVY;
        assert_eq!(deep.pixel(x, y), [red, green, blue, 255]);
    }
}

// Blue art with white stripes behind the clock. Light words read on the blue,
// so the stripes are all that changes, and the blue beside them has no cloud.
#[test]
fn only_what_the_words_do_not_read_on_is_changed() {
    let blue = Rgb([0, 90, 150]);
    let art = RgbImage::from_fn(640, 360, |x, _| {
        match (500..590).contains(&x) && x % 12 < 4 {
            true => WHITE,
            false => blue,
        }
    });
    let page = Page::of(&art, SHAPES[0]);
    assert!(!page.strip_is_dark());
    for (x, y) in [(1560, 107), (1880, 107), (1880, 40), (1700, 300)] {
        let [red, green, blue, _] = page.pixel(x, y);
        let apart = [(red, 0), (green, 90), (blue, 150)].map(|(a, b): (u8, u8)| a.abs_diff(b));
        assert!(apart.iter().all(|apart| *apart <= 2), "{x},{y}: {apart:?}");
    }
}

// White art to the middle of the clock's place and black art past it, so one
// of the two has to change whichever color the words take.
fn halved() -> RgbImage {
    RgbImage::from_fn(640, 360, |x, _| if x < 520 { WHITE } else { BLACK })
}

// The lines of pixels here stay in one half, so every step on them is a step
// of the change. It runs out with no line around it.
#[test]
fn the_change_runs_out_softly_and_leaves_the_rest_of_the_picture() {
    let page = Page::of(&halved(), (Shape::Film, 1920, 1080));
    let level = |x: u32, y: u32| i32::from(page.stored(x, y)[0]);
    let lines: [Vec<i32>; 4] = [
        (1100..1650).map(|x| level(x, 107)).collect(),
        (1690..1919).map(|x| level(x, 107)).collect(),
        (0..330).map(|y| level(1620, y)).collect(),
        (0..330).map(|y| level(1720, y)).collect(),
    ];
    let moved = |line: &Vec<i32>| line.iter().max().unwrap() - line.iter().min().unwrap();
    assert!(
        lines.iter().map(moved).max() > Some(40),
        "the art has a change"
    );
    assert_eq!(level(FAR.0, FAR.1), 255);
    for line in &lines {
        let steepest = line.windows(2).map(|pair| (pair[1] - pair[0]).abs()).max();
        assert!(steepest <= Some(3), "{steepest:?}");
    }
}
