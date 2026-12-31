//! What holds for the keys of every page. The pages are the ones at the end of the packed cases.

use super::*;
use crate::clock::Going;
use crate::keys::NAMES;

/// Returns the keys that a hint shows, such as "b g v", "shift ← →", or "1 – 9".
fn keys_of(shown: &str) -> Vec<KeyPress> {
    let shown = shown.to_lowercase().replace("shift ", "shift+");
    let shift = shown.contains("shift+");
    let mut names: Vec<_> = shown.trim_start_matches("shift+").split(' ').collect();
    if names.contains(&"–") {
        // It is a range of digits.
        names.drain(..names.len() - 1);
    }
    names
        .iter()
        .map(|name| KeyPress {
            code: code_of(name.trim_start_matches("shift+")),
            shift,
            ..KeyPress::default()
        })
        .collect()
}

fn code_of(name: &str) -> u16 {
    let name = match name {
        "↑" => "up",
        "↓" => "down",
        "←" => "left",
        "→" => "right",
        "−" => "-",
        name => name,
    };
    let types = |code: &u16| {
        let press = KeyPress {
            code: *code,
            ..KeyPress::default()
        };
        press
            .letter()
            .is_some_and(|letter| letter.to_string() == name)
    };
    let named = NAMES.iter().find(|(_, known)| *known == name);
    named
        .map(|(code, _)| *code)
        .or_else(|| (1..=57).find(types))
        .unwrap_or_else(|| panic!("no key has the name {name:?}"))
}

impl Replay {
    /// Returns what the page asks for and shows after a key.
    fn after(&self, mut press: KeyPress) -> (String, Object) {
        let mut copy = self.clone();
        press.page = copy.pages.id();
        let effects = copy.pages.press(&copy.facts, &press);
        (format!("{effects:?}"), copy.seen())
    }

    /// Somebody types a name or a chord, and every key is a letter.
    fn is_typing(&self) -> bool {
        self.pages.field.is_some() || self.pages.chords.is_some()
    }

    /// Finds the keys that a page names although they do nothing there. The program in Go did the
    /// same, so the cases have it.
    fn does_nothing_in_go(&self, keys: &str) -> bool {
        let (pages, f) = (&self.pages, &self.facts);
        let (heard, learn) = (f.clock.heard(), pages.loop_now(f).learn);
        match keys {
            // The loop ends with this bar already, and the page shows the new bars at its end.
            "l" | "backspace" if learn.is_some() => learn.is_some_and(|learn| learn.length > 0),
            // Nobody can teach a loop while the clock stops, but the key is there for shift L.
            "l" => heard.state == Going::Stopping || pages.clock.waits() && pages.clock.stops,
            // While a song plays, there is a section already where somebody hears it.
            "f" => pages
                .song
                .as_ref()
                .is_some_and(|song| song.run.is_some() && !song.view().spec.sections.is_empty()),
            // The only layer is the one that somebody just deleted.
            "1" => pages.digits(f).is_empty(),
            _ => false,
        }
    }

    /// Returns the keys that the page shows, also the ones of its help.
    fn shown(&self) -> BTreeSet<String> {
        let mut copy = self.clone();
        let (page, _) = copy.pages.draw(&copy.facts);
        let mut shown = BTreeSet::new();
        for row in page.iter().flat_map(|page| &page.rows) {
            let cap = row
                .cap
                .as_deref()
                .unwrap_or_default()
                .replace('⇧', "shift+");
            shown.extend(cap.split_whitespace().map(str::to_owned));
            shown.extend(row.caps.iter().cloned());
        }
        shown.extend(
            page.iter()
                .flat_map(|page| &page.foot)
                .map(|hint| hint.keys.clone()),
        );
        copy.pages.help = true;
        let (page, _) = copy.pages.draw(&copy.facts);
        shown.extend(
            page.iter()
                .flat_map(|page| page.help.iter().flatten())
                .map(|hint| hint.keys.clone()),
        );
        shown
    }
}

/// Returns the pages at the ends of the cases, each kind of page once and with the name of its
/// case. Two pages are of one kind when they show the same keys and the same keys work.
fn last_pages() -> Vec<(String, Replay)> {
    let text = kept();
    let mut kinds = BTreeSet::new();
    let mut pages = Vec::new();
    for (name, lines) in packed(&text) {
        let (_, mut page) = played(lines).unwrap();
        // Some keys are deaf for a moment after the one before.
        page.pages.deaf_until = Time::NEVER;
        page.pages.numb_until = Time::NEVER;
        page.pages.teaches_at = Time::NEVER;
        page.pages.clock.deaf_until = Time::NEVER;
        page.pages.complaint.clear();
        let works = (
            page.pages.keys(&page.facts),
            page.pages.action_names(&page.facts),
        );
        if kinds.insert(format!("{} {works:?} {:?}", page.pages.id(), page.shown())) {
            pages.push((name.to_owned(), page));
        }
    }
    assert!(
        pages.len() > 30,
        "only {} kinds of pages were there",
        pages.len()
    );
    pages
}

#[test]
fn every_key_that_a_page_shows_does_something() {
    let mut idle = Vec::new();
    for (name, page) in last_pages() {
        let before = ("[]".to_owned(), page.clone().seen());
        for keys in page.shown() {
            // The other keys of a hint can be at their end.
            if keys_of(&keys)
                .into_iter()
                .all(|key| page.after(key) == before)
                && !page.does_nothing_in_go(&keys)
            {
                idle.push(format!("{name}: {keys}"));
            }
        }
    }
    assert!(idle.is_empty(), "{} do nothing: {idle:#?}", idle.len());
}

#[test]
fn a_pad_does_what_its_key_does() {
    let mut others = Vec::new();
    for (name, page) in last_pages() {
        if page.is_typing() {
            continue;
        }
        for (code, key) in NAMES.iter().filter(|(_, key)| *key != "digit") {
            // While the clock goes, a pad opens no bar of the loop.
            if ["left", "right"].contains(key) && page.pages.pad_opens_no_bar(&page.facts) {
                continue;
            }
            let press = KeyPress {
                code: *code,
                ..KeyPress::default()
            };
            let pad = KeyPress {
                pad: true,
                at: page.facts.now,
                ..press.clone()
            };
            if page.after(pad) != page.after(press) {
                others.push(format!("{name}: {key}"));
            }
        }
    }
    assert!(others.is_empty(), "{} differ: {others:#?}", others.len());
}
