// The ground under a title's page, from a store that answers a fixed pale or
// dark one: when the browser asks for it, what it draws on before it lands,
// and when it needs a frame to rise out of black.

use iced_winit::core::font::Weight;

use super::*;
use crate::art::PageColor;
use crate::look::{Ink, RISE, WORDS_AFTER};
use crate::views::footing::Footing;

// A ground of one flat color.
pub(super) fn flat(pale: bool, level: u8) -> Ground {
    let color = iced_winit::core::Color::from_rgb8(level, level, level);
    Ground {
        image: Image::new(1, 1, vec![level, level, level, 255].into()),
        page: PageColor {
            pale,
            top: color,
            foot: color,
            hue: 0.0,
            chroma: 0.0,
        },
        strip_dark: pale,
    }
}

fn pale() -> Shown<Ground> {
    Shown::Ready(flat(true, 0xe0))
}

fn dark() -> Shown<Ground> {
    Shown::Ready(flat(false, 0x14))
}

// The browser on a film's page at second 0, over a store that answers this for
// every ground and has no logo.
fn on_a_page(ground: Shown<Ground>) -> Browser<Fake, NoArt> {
    on_a_named_page(ground, Shown::Missing)
}

// The same, over a store that answers this for the film's logo.
fn on_a_named_page(ground: Shown<Ground>, logo: Shown) -> Browser<Fake, NoArt> {
    let mut browser = browser(3);
    browser.tick(0.0);
    browser.key("enter");
    browser.key("enter");
    let Some(screens::Screen::Movie(page)) = browser.stack.last_mut() else {
        panic!("a film's page is on top");
    };
    page.logo = "movies:1.clearlogo.png".into();
    browser.store.get_mut().ground = Some(ground);
    browser.store.get_mut().logo = Some(logo);
    browser.store.get_mut().asked.clear();
    browser.store.get_mut().grounds.clear();
    browser.tick(0.0);
    browser
}

fn footing(browser: &Browser<Fake, NoArt>) -> &Footing {
    browser.grounding.footing()
}

#[test]
fn the_ground_is_the_first_art_a_page_asks_for() {
    let mut browser = on_a_page(Shown::Waiting);
    let _ = browser.view();

    let store = browser.store.get_mut();
    assert_eq!(store.asked[0].1, "movies:1.backdrop.jpg");
    assert_eq!(store.grounds[0].shape, Shape::Film);
}

// A person moves through titles faster than their grounds are composed. The
// page they stop on must not wait for the ones they left.
#[test]
fn a_page_that_opens_or_closes_forgets_the_art_the_last_one_waits_for() {
    let mut browser = browser(3);
    browser.tick(0.0);
    for key in ["enter", "enter", "escape", "home"] {
        let before = browser.store.get_mut().cleared;
        browser.key(key);
        assert_eq!(browser.store.get_mut().cleared, before + 1, "{key}");
    }
}

// The ground a wall asks for at rest waits its turn. The page asks for the
// same one as its own, and that ask goes first.
#[test]
fn only_a_page_that_is_open_asks_for_its_ground_first() {
    let mut browser = browser(3);
    browser.tick(0.0);
    browser.key("enter");
    browser.key("right");
    browser.tick(1.0);
    assert_eq!(browser.store.get_mut().ahead, ["movies:2.backdrop.jpg"]);

    browser.store.get_mut().grounds.clear();
    browser.key("enter");
    browser.tick(1.0);

    let store = browser.store.get_mut();
    assert_eq!(store.grounds[0].art, "movies:2.backdrop.jpg");
    assert_eq!(store.ahead.len(), 1);
}

#[test]
fn a_page_takes_the_ink_of_its_ground() {
    let cases = [(pale(), true), (dark(), false), (Shown::Missing, false)];
    for (ground, is_pale) in cases {
        let browser = on_a_page(ground);
        assert_eq!(footing(&browser).pale(), is_pale);
        assert!(footing(&browser).words);
    }
}

// The page places its words by the weight it holds and draws them in the ink of
// its footing, so the two are one weight, from the first frame of a ground that
// lands late too.
#[test]
fn a_page_places_its_words_for_the_weight_it_draws_them_in() {
    type Opened = fn(Shown<Ground>) -> Browser<Fake, NoArt>;
    let cases: [(Opened, Shown<Ground>, Weight); 5] = [
        (on_a_page, pale(), Weight::Semibold),
        (on_a_page, dark(), Weight::Normal),
        (on_a_page, Shown::Missing, Weight::Normal),
        (on_a_series_page, pale(), Weight::Semibold),
        (on_a_series_page, dark(), Weight::Normal),
    ];
    for (open, ground, weight) in cases {
        let mut browser = open(Shown::Waiting);
        assert_eq!(placed_for(&browser), Weight::Normal);
        browser.store.get_mut().ground = Some(ground);
        browser.tick(1.0);
        assert_eq!(placed_for(&browser), weight);
        assert_eq!(footing(&browser).ink.text.weight, weight);
    }
}

// The browser on a series' page at second 0, over a store that answers this for
// every ground.
fn on_a_series_page(ground: Shown<Ground>) -> Browser<Fake, NoArt> {
    let mut browser = browser(3);
    browser.tick(0.0);
    for key in ["right", "enter", "enter"] {
        browser.key(key);
    }
    browser.store.get_mut().ground = Some(ground);
    browser.tick(0.0);
    browser
}

fn placed_for(browser: &Browser<Fake, NoArt>) -> Weight {
    match browser.top() {
        screens::Screen::Movie(page) => page.weight,
        screens::Screen::Series(page) => page.weight,
        _ => panic!("a title's page is on top"),
    }
}

// The banner of the home page is a pale card of regular words.
#[test]
fn a_pale_ground_is_semibold_on_a_title_s_page_and_regular_on_the_banner() {
    let cases = [
        (Shape::Film, Weight::Semibold),
        (Shape::Series, Weight::Semibold),
        (Shape::Card, Weight::Normal),
    ];
    for (shape, weight) in cases {
        let footing = Footing::on(flat(true, 0xe0), shape);
        assert_eq!(footing.ink.text.weight, weight, "{shape:?}");
        assert_eq!(footing.strip.text.weight, Weight::Normal, "{shape:?}");
    }
}

#[test]
fn a_page_with_no_ground_draws_at_once_on_black() {
    let browser = on_a_page(Shown::Missing);
    assert_eq!(footing(&browser).ink, Ink::black());
    assert!(footing(&browser).words);
    assert_eq!(browser.grounding.next_frame(0.0), None);
}

#[test]
fn a_page_that_waits_for_its_ground_draws_its_words_after_the_wait() {
    let mut browser = on_a_page(Shown::Waiting);
    assert!(!footing(&browser).words);
    assert_eq!(browser.grounding.next_frame(0.0), Some(WORDS_AFTER));

    browser.tick(WORDS_AFTER);

    assert!(footing(&browser).words);
    assert_eq!(footing(&browser).ink, Ink::black());
}

#[test]
fn a_ground_that_lands_late_asks_for_every_frame_until_it_has_risen() {
    let mut browser = on_a_page(Shown::Waiting);
    browser.store.get_mut().ground = Some(pale());

    browser.tick(1.0);
    assert_eq!(footing(&browser).risen, 0.0);
    assert_eq!(browser.next_frame(1.0), Some(1.0));

    browser.tick(1.0 + RISE / 2.0);
    let half = footing(&browser).risen;
    assert!(half > 0.0 && half < 1.0, "{half}");

    browser.tick(1.0 + RISE);
    assert_eq!(footing(&browser).risen, 1.0);
    assert_eq!(browser.grounding.next_frame(1.0 + RISE), None);
}

#[test]
fn a_ground_that_is_ready_on_the_first_ask_does_not_fade() {
    let browser = on_a_page(pale());
    assert_eq!(footing(&browser).risen, 1.0);
    assert_eq!(browser.grounding.next_frame(0.0), None);
}

// The title is a logo or text, and never one and then the other, so the words
// wait until the store knows which.
#[test]
fn a_page_holds_its_words_until_its_logo_is_known() {
    let logo = Image::new(1, 1, vec![0, 0, 0, 255].into());
    for answer in [Shown::Ready(logo), Shown::Missing] {
        let mut browser = on_a_named_page(pale(), Shown::Waiting);

        browser.tick(0.1);
        assert!(!footing(&browser).words);

        browser.store.get_mut().logo = Some(answer);
        browser.tick(0.2);
        assert!(footing(&browser).words);
    }
}

#[test]
fn a_page_whose_logo_takes_too_long_draws_the_rest_of_its_words() {
    let mut browser = on_a_named_page(Shown::Missing, Shown::Waiting);

    browser.tick(0.1);
    assert_eq!(browser.grounding.next_frame(0.1), Some(WORDS_AFTER));
    browser.tick(WORDS_AFTER);

    assert!(footing(&browser).words);
}

// The store may let a ground go while its page is on the screen.
#[test]
fn a_page_keeps_the_ground_it_has() {
    let mut browser = on_a_page(pale());
    browser.store.get_mut().ground = Some(Shown::Waiting);
    browser.tick(1.0);
    assert!(footing(&browser).pale());
}

#[test]
fn back_from_a_pale_page_draws_on_black_again() {
    let mut browser = on_a_page(pale());
    browser.key("escape");
    browser.tick(1.0);
    assert_eq!(footing(&browser).ink, Ink::black());
}

// A television of 1366 by 768 lays out at 1920 wide and decodes at a scale of
// its own, so the two asks agree only where both round the same way.
#[test]
fn the_rest_on_a_wall_asks_for_the_very_ground_the_page_asks_for() {
    for size in [(1366, 768), (1920, 1080), (1280, 720)] {
        let mut browser = resting(3).with_page(size);
        browser.tick(REST);
        let early = browser.store.get_mut().grounds.clone();
        browser.store.get_mut().grounds.clear();
        browser.key("enter");
        browser.tick(REST);

        assert_eq!(early, browser.store.get_mut().grounds, "{size:?}");
        assert_eq!(early.len(), 1);
    }
}

// How many layers the page on top draws, its ground among them.
fn layers(browser: &Browser<Fake, NoArt>) -> usize {
    use iced_winit::core::widget::Tree;

    let page = &Tree::new(browser.view().as_widget()).children[0];
    page.children.len()
}

#[test]
fn a_page_that_waits_draws_its_ground_alone_and_no_focus_outline() {
    let mut browser = on_a_page(Shown::Waiting);
    assert_eq!(layers(&browser), 1);
    assert!(browser.drawn().is_none());

    browser.tick(WORDS_AFTER);

    assert_eq!(layers(&browser), 2);
    assert!(browser.drawn().is_some());
}

// How light the focus outline is, from 0 to 1.
fn outline(browser: &Browser<Fake, NoArt>) -> f32 {
    let drawn = browser.drawn().expect("an outline is on the screen");
    drawn.color.relative_luminance()
}

#[test]
fn the_outline_is_dark_on_a_pale_page_and_light_on_a_picker_over_it() {
    let mut browser = on_a_page(pale()).with_audience(
        vec![crate::audience::Person {
            name: "first".into(),
            display_name: "Coral".into(),
            thumbnail: None,
        }],
        vec!["first".into()],
    );
    browser.tick(1.0);
    assert!(outline(&browser) < 0.2);

    browser.key("people");
    browser.tick(1.0);

    assert!(browser.picker.is_some());
    assert!(outline(&browser) > 0.4);
}

#[test]
fn a_picker_hides_a_pale_page_and_lets_a_trace_of_a_dark_one_through() {
    for (ground, hidden) in [(pale(), true), (dark(), false)] {
        let mut browser = on_a_page(ground).with_audience(
            vec![crate::audience::Person {
                name: "first".into(),
                display_name: "Coral".into(),
                thumbnail: None,
            }],
            vec!["first".into()],
        );
        browser.tick(1.0);
        assert!(!browser.hidden());

        browser.key("people");
        browser.tick(1.0);

        assert_eq!(browser.hidden(), hidden);
    }
}

// The strip's words go by the art while the art is under them, and by the page
// once it has scrolled away.
#[test]
fn the_strip_takes_the_colors_of_the_art_and_then_of_the_page_as_it_scrolls() {
    let ground = Ground {
        strip_dark: true,
        ..flat(false, 0x14)
    };
    let browser = on_a_page(Shown::Ready(ground.clone()));
    let footing = Footing::on(ground, Shape::Film);
    assert_ne!(footing.strip.text, footing.ink.text);
    assert_eq!(browser.strip().expect("the strip draws").ink, footing.strip);
    for shape in [Shape::Film, Shape::Series] {
        assert_eq!(footing.strip_at(shape, 0.0, 1080.0), footing.strip);
        let gone = footing.strip_at(shape, 750.0, 1080.0);
        assert_eq!(gone, footing.strip.toward(&footing.ink, 1.0));
        assert_eq!(gone.text.color, footing.ink.text.color);
    }
}

// The focus outline on the strip is in the strip's colors, because the page's
// own green can be all but invisible on the art.
#[test]
fn the_outline_on_the_strip_goes_by_the_art_and_not_by_the_page() {
    let ground = Ground {
        strip_dark: true,
        ..flat(false, 0x14)
    };
    let footing = Footing::on(ground.clone(), Shape::Film);
    let mut browser = on_a_page(Shown::Ready(ground));
    let on_the_page = browser.drawn().expect("focus is on the page").color;
    browser.key("up");
    browser.tick(1.0);
    let on_the_strip = browser.drawn().expect("focus is on the strip").color;
    assert_eq!(on_the_page, footing.ink.mark);
    assert_eq!(on_the_strip, footing.strip.mark);
}
