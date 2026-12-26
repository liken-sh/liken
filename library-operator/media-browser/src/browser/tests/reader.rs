// The home page's reader at the browser: a page read on a thread of its
// own, what lands on the screen, and how many reads two asks take.

use std::sync::mpsc::{self, Receiver};
use std::time::Duration;

use super::*;

// A browser whose catalog answers a second source, so every home read
// after the first one runs on a thread. The clone the reader holds is
// the catalog as it stood here, and a change to the browser's own source
// after this never reaches it.
fn threaded() -> Browser<Fake, NoArt> {
    let mut browser = Browser::new(
        Fake {
            movies: 3,
            recent: true,
            threaded: true,
            ..Fake::default()
        },
        NoArt::default(),
    );
    browser.source.reads.store(0, Ordering::SeqCst);
    browser.source.calls.clear();
    browser
}

// Register before the first ask. The reader sends the page before waking
// the loop, even if the asking pump already took that page.
fn wakes(browser: &mut Browser<Fake, NoArt>) -> Receiver<()> {
    let (sender, receiver) = mpsc::channel();
    browser.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));
    receiver
}

fn landed(browser: &mut Browser<Fake, NoArt>, wakes: &Receiver<()>) {
    wakes
        .recv_timeout(Duration::from_secs(5))
        .expect("the read wakes the loop");
    browser.pump(2.0);
}

// The headings of the page's strips, in the page's order.
fn headings(browser: &Browser<Fake, NoArt>) -> Vec<String> {
    showing_home(browser)
        .blocks
        .iter()
        .filter_map(|block| block.strip())
        .map(|strip| strip.heading.clone())
        .collect()
}

#[test]
fn a_page_read_on_the_thread_lands_on_a_later_pump() {
    let mut browser = threaded();
    let wakes = wakes(&mut browser);
    browser.source.recent = false;
    browser.source.movies = 0;
    browser.source.changed = true;

    browser.pump(1.0);
    landed(&mut browser, &wakes);
    assert!(!browser.reader.reading());

    assert_eq!(
        headings(&browser),
        [
            "Recently released",
            "Recently added",
            "Libraries",
            "Genres",
            "Subgenres",
            "Franchises · 2"
        ]
    );
    assert_eq!(strip_at(&browser, 1).items.len(), 2);
    assert!(!browser.source.calls.contains(&"pool"));
}

#[test]
fn two_asks_take_two_reads_and_no_more() {
    let mut browser = threaded();
    let wakes = wakes(&mut browser);
    browser.source.changed = true;
    browser.pump(1.0);
    browser.source.changed = true;
    browser.pump(1.1);

    landed(&mut browser, &wakes);
    landed(&mut browser, &wakes);
    assert!(!browser.reader.reading());
    assert_eq!(browser.source.reads.load(Ordering::SeqCst), 2);
}

#[test]
fn a_page_that_lands_wakes_the_loop() {
    let mut browser = threaded();
    let wakes = wakes(&mut browser);
    browser.source.changed = true;

    browser.pump(1.0);
    wakes
        .recv_timeout(Duration::from_secs(5))
        .expect("the page wakes the loop");
}

#[test]
fn a_measured_run_reads_the_home_page_the_same_way() {
    let mut browser = browser(3).with_timing(true);
    browser.source.changed = true;

    assert!(browser.pump(1.0));

    assert!(browser.source.calls.contains(&"pool"));
}

// A play that names everyone in the room asks the thread for the
// continue-watching row alone. The row lands on a later pump, and the
// catalog reads no page for it.
#[test]
fn a_row_read_on_the_thread_lands_with_no_page_read() {
    let mut browser = Browser::new(
        Fake {
            movies: 3,
            threaded: true,
            continues: super::resume::plays(),
            ..Fake::default()
        },
        NoArt::default(),
    )
    .with_audience(
        vec![crate::audience::Person {
            name: "first".into(),
            display_name: "First".into(),
            thumbnail: None,
        }],
        vec!["first".into()],
    );
    let wakes = wakes(&mut browser);
    browser.pump(1.0);
    landed(&mut browser, &wakes);
    assert!(!browser.reader.reading());
    let pages = browser.source.reads.load(Ordering::SeqCst);
    browser.source.touched = vec![crate::catalog::Touched {
        works: vec![("screening/films".into(), "movies:1".into())],
        people: vec!["first".into()],
    }];

    browser.pump(2.0);
    landed(&mut browser, &wakes);
    assert!(!browser.reader.reading());

    assert_eq!(browser.source.reads.load(Ordering::SeqCst), pages);
    assert!(!super::resume::row(&browser).items.is_empty());
}
