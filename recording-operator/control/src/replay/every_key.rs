//! What holds for the keys of every page. The pages are the ones at the end of the packed cases.

use super::*;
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

    /// Some keys are deaf for a moment after the one before.
    fn hear_every_key(&mut self) {
        self.pages.deaf_until = Time::NEVER;
        self.pages.numb_until = Time::NEVER;
        self.pages.teaches_at = Time::NEVER;
        self.pages.clock.deaf_until = Time::NEVER;
        self.pages.complaint.clear();
    }

    /// The keys that the page shows and that do nothing on it. The other keys of a hint can be at
    /// their end.
    fn idle_keys(&self) -> Vec<String> {
        let before = ("[]".to_owned(), self.clone().seen());
        let is_idle = |keys: &String| {
            let mut keys = keys_of(keys).into_iter();
            keys.all(|key| self.after(key) == before)
        };
        self.shown().into_iter().filter(is_idle).collect()
    }

    /// Somebody types a name or a chord, and every key is a letter.
    fn is_typing(&self) -> bool {
        self.pages.field.is_some() || self.pages.chords.is_some()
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

/// The line at which the first half beat is over in the last bar of a loop that somebody teaches.
const MIDDLE_OF_THE_LAST_BAR: (&str, usize) =
    ("TestControlBeginsAgainWhileTheRecorderMissesBars-0010", 3);

/// Moments in the middle of a case at which the program in Go named a key that did nothing. The
/// pages at the ends of the cases don't have all of them.
const IDLE_IN_GO: [(&str, usize, &str); 8] = [
    // The loop that somebody teaches ends with this bar already.
    (MIDDLE_OF_THE_LAST_BAR.0, MIDDLE_OF_THE_LAST_BAR.1, "l"),
    // Somebody pressed J, so the clock stops at the end of the bar, and only shift L does something.
    ("evening-110-0001", 356, "l"),
    ("evening-177-0001", 3220, "l"),
    // The song that plays is near a section.
    ("TestTheKeysOfThePlace-0015", 24, "f"),
    // A song without sound still has a section.
    ("evening-201-0001", 3970, "f"),
    // Somebody just deleted the only layer.
    (
        "TestASongWithoutAGridHasBarsOnceItsLayersAreDeleted-0001",
        23,
        "1",
    ),
    // Nobody hears the layers.
    ("evening-199-0001", 2111, "1"),
    // The song just began to play, and it has no sections.
    ("TestWhatThePlayerRefuses-0003", 29, "shift ← →"),
];

/// Returns the pages at the ends of the cases, each kind of page once and with the name of its
/// case. Two pages are of one kind when they show the same keys and the same keys work.
fn last_pages() -> Vec<(String, Replay)> {
    let text = kept();
    let mut kinds = BTreeSet::new();
    let mut pages = Vec::new();
    for (name, lines) in packed(&text) {
        let (_, mut page) = played(lines).unwrap();
        page.hear_every_key();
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
        let keys = page.idle_keys().into_iter();
        idle.extend(keys.map(|keys| format!("{name}: {keys}")));
    }
    assert!(idle.is_empty(), "{} do nothing: {idle:#?}", idle.len());
}

/// Returns the page after some lines of a case.
fn moment(name: &str, lines: usize) -> Replay {
    let text = kept();
    let cases: BTreeMap<_, _> = packed(&text).into_iter().collect();
    let lines: Vec<_> = cases[name].lines().take(lines).collect();
    played(&lines.join("\n")).unwrap().1
}

#[test]
fn a_key_that_does_nothing_now_is_not_on_the_page() {
    let mut idle = Vec::new();
    for (name, line, key) in IDLE_IN_GO {
        let mut page = moment(name, line);
        page.hear_every_key();
        if page.idle_keys().iter().any(|keys| keys == key) {
            idle.push(format!("{name}, line {line}: {key}"));
        }
    }
    assert!(idle.is_empty(), "{idle:#?}");
}

/// The song plays behind its last section, so only shift ← goes anywhere.
#[test]
fn the_help_has_the_arrows_when_one_of_them_goes_to_a_section() {
    let page = moment("TestTheKeysOfThePlace-0015", 24);
    assert!(page.shown().contains("shift ← →"));
}

/// The end of the song is no section, and nobody hears anything there.
#[test]
fn shift_with_the_right_arrow_does_not_go_to_the_end_while_the_song_plays() {
    let page = moment("TestTheKeysOfThePlace-0015", 24);
    let press = KeyPress {
        code: code_of("→"),
        shift: true,
        ..KeyPress::default()
    };
    assert_eq!(page.after(press).0, "[]");
}

/// A hit takes a moment to get here. The first half beat of the last bar can be over by then, and
/// L is not on the page any more.
#[test]
fn a_late_pad_does_what_the_page_said_when_somebody_hit_it() {
    let mut page = moment(MIDDLE_OF_THE_LAST_BAR.0, MIDDLE_OF_THE_LAST_BAR.1 - 1);
    let hit = KeyPress {
        code: code_of("l"),
        pad: true,
        at: page.facts.now,
        ..KeyPress::default()
    };
    let (at_once, _) = page.after(hit.clone());
    page.facts.now = page.facts.now + Span::millis(60);
    let (late, _) = page.after(hit);
    assert!(at_once.contains(r#""length": Number(3)"#), "{at_once}");
    assert_eq!(late, at_once);
}

/// The song plays on until the hit is here.
#[test]
fn a_late_pad_puts_a_section_where_somebody_hit_it() {
    let mut page = moment("evening-201-0001", 3820);
    let hit = KeyPress {
        code: code_of("f"),
        pad: true,
        at: page.facts.now,
        ..KeyPress::default()
    };
    page.facts.now = page.facts.now + Span::millis(60);
    let (late, _) = page.after(hit);
    assert!(
        late.contains(r#"letter: "C", name: "", at: 102000"#),
        "{late}"
    );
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
