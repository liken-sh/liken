// A person's biography, which is a file on a library volume: it lands on the
// page after the page opens, and a page that was left takes nothing.

use std::sync::mpsc::{self, Receiver};
use std::time::Duration;

use super::*;

// A browser over a volume that holds one biography, on the page of the person
// it is about.
fn on_the_page() -> (Browser<Fake, NoArt>, Receiver<()>, tempfile::TempDir) {
    let dir = tempfile::TempDir::new().expect("a scratch volume");
    let entry = dir.path().join(ENTRY);
    std::fs::create_dir_all(&entry).expect("the entry's directory");
    std::fs::write(entry.join("biography.txt"), "One line of a life.").expect("the file");

    let mut browser = browser(3);
    browser.source.people = true;
    browser.store.get_mut().volume = Some(dir.path().to_path_buf());
    let (sender, wakes) = mpsc::channel();
    browser.wake_by(Arc::new(move || {
        let _ = sender.send(());
    }));
    for key in ["enter", "enter", "down", "down", "enter"] {
        browser.key(key);
    }
    let _ = showing_person(&browser);
    (browser, wakes, dir)
}

fn arrived(wakes: &Receiver<()>) {
    wakes
        .recv_timeout(Duration::from_secs(10))
        .expect("the read wakes the loop");
}

#[test]
fn a_biography_lands_on_the_open_page_after_it_opened() {
    let (mut browser, wakes, _dir) = on_the_page();
    assert_eq!(showing_person(&browser).biography, "");

    arrived(&wakes);

    assert!(browser.pump(1.0), "the page has a frame to draw");
    assert_eq!(showing_person(&browser).biography, "One line of a life.");
}

#[test]
fn a_biography_of_a_page_that_was_left_is_dropped() {
    let (mut browser, wakes, _dir) = on_the_page();
    browser.key("escape");

    arrived(&wakes);

    assert!(!browser.landed_biographies());
}
