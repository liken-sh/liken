//! What holds for the keys of every page. The pages are the ones at the end of the packed cases.

use std::sync::Mutex;

use screen_contract::Square;

use super::*;
use crate::effects::Effect;
use crate::keys::NAMES;
use crate::take::Run;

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

/// Moments in the middle of a case at which the program in Go named a key that did nothing. The
/// pages at the ends of the cases don't have all of them.
const IDLE_IN_GO: [(&str, usize, &str); 7] = [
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
            // A pad opens no bar of the loop.
            if ["left", "right"].contains(key) && page.pages.is_live_view() {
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
            let (mut pad, mut press) = (page.after(pad), page.after(press));
            if *key == "b" && page.pages.song.is_some() {
                // Only the key selects the click, and that changes the foot too.
                pad.1.retain(|name, _| name == "message");
                press.1.retain(|name, _| name == "message");
            }
            if pad != press {
                others.push(format!("{name}: {key}"));
            }
        }
    }
    assert!(others.is_empty(), "{} differ: {others:#?}", others.len());
}

/// A Recorder whose pads have these keys, in one row.
fn with_pads(page: &mut Replay, keys: &[&str]) {
    let pads = keys.iter().zip(0..);
    let keys: Vec<_> = pads
        .clone()
        .map(|(key, note)| json!({"note": note, "key": key}))
        .collect();
    let notes: Vec<i32> = pads.map(|(_, note)| note).collect();
    let recorder = page.facts.recorder.as_mut().expect("there is a Recorder");
    let spec = &mut Arc::make_mut(recorder).spec;
    spec.screen = Some(read(json!({})));
    spec.pads = Some(read(
        json!({"port": "keys", "channel": 10, "keys": keys, "rows": [notes]}),
    ));
    page.facts.pads_lost = false;
}

/// The keys that a pad can have. No pad is a digit.
fn keys_of_pads() -> Vec<&'static str> {
    let keys = NAMES.iter().map(|(_, key)| *key);
    keys.filter(|key| *key != "digit").collect()
}

/// These keys do nothing at the end of their way, and the square of such a pad keeps its words
/// there.
const WITH_AN_END: [&str; 7] = ["up", "down", "left", "right", "home", "-", "="];

/// The picture of the pads can't say more or less than they do. So somebody learns from it which
/// of them they can leave alone.
#[test]
fn only_a_pad_with_a_word_does_something() {
    let mut wrong = Vec::new();
    for (name, mut page) in last_pages() {
        if page.facts.recorder.is_none() {
            continue;
        }
        let keys = keys_of_pads();
        with_pads(&mut page, &keys);
        // A pad without a key lets the page look at the facts all the same.
        let nothing = page.after(KeyPress {
            pad: true,
            at: page.facts.now,
            ..KeyPress::default()
        });
        let drawn = page.clone().pages.draw(&page.facts).0;
        let Some(pads) = drawn.and_then(|page| page.pads) else {
            continue;
        };
        for (key, square) in keys.iter().zip(&pads.rows[0]) {
            let hit = KeyPress {
                code: code_of(key),
                pad: true,
                at: page.facts.now,
                ..KeyPress::default()
            };
            let works = page.after(hit) != nothing;
            let says_so = !square.does.is_empty();
            if works != says_so && !(says_so && WITH_AN_END.contains(key)) {
                wrong.push(format!("{name}: {key} {:?}", square.does));
            }
        }
    }
    assert!(wrong.is_empty(), "{} are wrong: {wrong:#?}", wrong.len());
}

/// What somebody at the pads notices of a hit: what begins or ends, and the page that opens.
fn done(before: &Replay, after: &Replay, effects: &[Effect]) -> BTreeSet<&'static str> {
    let run = |page: &Replay| page.pages.song.as_ref().and_then(|song| song.run.clone());
    let (was, is) = (run(before), run(after));
    let takes = |page: &Replay| {
        page.pages
            .song
            .as_ref()
            .is_some_and(|song| song.playing().is_some() || !song.begins.is_never())
    };
    let listens = |run: &Option<Run>| run.as_ref().is_some_and(|run| !run.take);
    // The sound of a count-in is in no take.
    let is_in_take = was
        .as_ref()
        .is_some_and(|run| run.take && (run.inside || run.has_played_early()));
    let is_saved = before.facts.room.active().is_some();
    let presses_room = effects.contains(&Effect::PressRoom);
    let stops_saving = |effect: &Effect| matches!(effect, Effect::StopRecording { .. });
    let mut starts = effects.iter().filter_map(|effect| match effect {
        Effect::WriteClock { fields, .. } => fields.get("startAt").map(|at| !at.is_null()),
        _ => None,
    });
    let starts = starts.next_back();
    let page = |page: &Replay| page.pages.page_id();
    let opens = |kind: &str| page(before) != page(after) && page(after).starts_with(kind);
    let all = [
        (
            "ends a recording",
            effects.iter().any(stops_saving)
                || is_saved && presses_room
                || is_in_take && !takes(after),
        ),
        (
            "records",
            !is_saved && presses_room || !takes(before) && takes(after),
        ),
        (
            "ends a count-in",
            takes(before) && !is_in_take && !takes(after),
        ),
        ("listens", !listens(&was) && listens(&is)),
        ("ends listening", listens(&was) && !listens(&is)),
        ("stops the drums", starts == Some(false)),
        ("starts the drums", starts == Some(true)),
        ("opens the live view", opens("main")),
        ("opens the list", opens("songs")),
        ("opens a song", opens("song ")),
    ];
    let happened = all.into_iter().filter(|(_, happened)| *happened);
    happened.map(|(what, _)| what).collect()
}

/// What [`done`] has to have for the words of a square, and what it can have.
fn promised(page: &str, square: &Square) -> (Vec<&'static str>, Vec<&'static str>) {
    let (must, may) = match (page, &*square.does) {
        ("songs", "record") => (vec!["opens a song", "records"], vec![]),
        ("songs", "record, stop drums") => {
            (vec!["opens a song", "records", "stops the drums"], vec![])
        }
        ("songs", "open") => (vec!["opens a song"], vec![]),
        ("songs", "open, stop drums") => (vec!["opens a song", "stops the drums"], vec![]),
        (_, "record") => (vec!["records"], vec![]),
        (_, "stop") if square.ends => (vec!["ends a recording"], vec![]),
        (_, "stop") => (vec!["ends listening"], vec![]),
        (_, "stop saving") => (vec!["ends a recording"], vec!["ends listening"]),
        ("song", "cancel") => (vec!["ends a count-in"], vec![]),
        (_, "new take") => (vec!["records"], vec!["ends listening"]),
        (_, "listen") => (vec!["listens"], vec![]),
        (_, "leave the song") => (vec!["opens the live view"], vec!["ends listening"]),
        (_, "live view") => (vec!["opens the live view"], vec![]),
        (_, "songs") => (vec!["opens the list"], vec![]),
        (_, "stop the drums") => (vec!["stops the drums"], vec![]),
        // A clock that isn't ready says why. Somebody teaches a loop to drums that play, and the
        // clock starts for that.
        (_, "start the drums" | "teach loop") => (vec![], vec!["starts the drums"]),
        _ => (vec![], vec![]),
    };
    (must, may)
}

/// What is wrong with the squares of a page. `seen` has the kinds of pages that somebody looked at.
fn wrong_squares(mut page: Replay, help: bool, seen: &Mutex<BTreeSet<String>>) -> Vec<String> {
    let keys = keys_of_pads();
    page.hear_every_key();
    page.pages.help = help;
    with_pads(&mut page, &keys);
    // Control does this before it draws. A case has the answer to a write only in its next line,
    // and until then an open bar can be one that the loop doesn't have.
    page.pages.tick(&page.facts);
    let drawn = page.pages.draw(&page.facts).0;
    let Some(pads) = drawn.and_then(|page| page.pads) else {
        return Vec::new();
    };
    let id = page.pages.page_id();
    let kind = id.split(' ').next().unwrap();
    let run = page.pages.song.as_ref().and_then(|song| song.run.as_ref());
    let state = (
        run.map(|run| (run.take, run.inside)),
        page.facts.room.active().is_some(),
        page.pages.clock_goes(&page.facts),
    );
    if !seen
        .lock()
        .unwrap()
        .insert(format!("{kind} {help} {state:?} {pads:?}"))
    {
        return Vec::new();
    }
    let wrong = |(key, square): (&&str, &Square)| {
        let hit = KeyPress {
            code: code_of(key),
            pad: true,
            at: page.facts.now,
            page: page.pages.id(),
            ..KeyPress::default()
        };
        let mut after = page.clone();
        let effects = after.pages.press(&after.facts, &hit);
        let done = done(&page, &after, &effects);
        let (must, may) = promised(kind, square);
        let is_right = must.iter().all(|what| done.contains(what))
            && done
                .iter()
                .all(|what| must.contains(what) || may.contains(what))
            && square.ends == done.contains("ends a recording")
            && (!square.does.is_empty() || effects.is_empty());
        (!is_right).then(|| format!("{kind}, {key}: {square:?} {done:?}"))
    };
    keys.iter().zip(&pads.rows[0]).filter_map(wrong).collect()
}

/// Somebody believes the squares from a few steps away, and red most of all. So this looks at
/// every moment of every case.
#[test]
fn every_square_says_what_its_pad_begins_and_ends() {
    let text = kept();
    let cases = packed(&text);
    let (next, seen, wrong) = (AtomicUsize::new(0), Mutex::default(), Mutex::default());
    let look = || {
        while let Some((name, lines)) = cases.get(next.fetch_add(1, Ordering::Relaxed)) {
            let mut replay = Replay::new();
            for (index, line) in lines.lines().enumerate() {
                let line: Object = serde_json::from_str(line).unwrap();
                if line.contains_key("changed") {
                    break;
                }
                replay.follow(line).unwrap();
                if replay.facts.recorder.is_none() {
                    continue;
                }
                for help in [false, true] {
                    let found = wrong_squares(replay.clone(), help, &seen);
                    let found = found.iter().map(|what| format!("{name}:{index} {what}"));
                    Vec::extend(&mut wrong.lock().unwrap(), found);
                }
            }
        }
    };
    std::thread::scope(|scope| {
        for _ in 0..available_parallelism().map_or(1, NonZero::get) {
            scope.spawn(look);
        }
    });
    let (seen, wrong) = (seen.into_inner().unwrap(), wrong.into_inner().unwrap());
    assert!(
        seen.len() > 200,
        "only {} kinds of pages were there",
        seen.len()
    );
    assert!(wrong.is_empty(), "{} are wrong: {wrong:#?}", wrong.len());
}

/// The words for the squares of all pads, with the key beside them. A test of the screen reads
/// this file too, and finds that each one fits.
const WORDS: &str = "../testdata/words-of-pads.txt";

/// The words on the squares of all pads on this page. Each digit is an 8.
fn words_on(page: &mut Replay) -> Vec<String> {
    with_pads(page, &keys_of_pads());
    let drawn = page.pages.draw(&page.facts).0;
    let pads = drawn.and_then(|page| page.pads).unwrap_or_default();
    let squares = pads.rows.into_iter().flatten();
    let says = squares.filter(|square| !square.does.is_empty());
    says.map(|square| {
        let does = square.does.replace(|c: char| c.is_ascii_digit(), "8");
        format!("{}\t{does}", square.key)
    })
    .collect()
}

#[test]
fn the_screen_knows_the_words_of_every_square() {
    let known = std::fs::read_to_string(WORDS).unwrap();
    let known: BTreeSet<&str> = known.lines().collect();
    let pages = last_pages()
        .into_iter()
        .filter(|(_, page)| page.facts.recorder.is_some());
    let said: BTreeSet<String> = pages
        .flat_map(|(_, mut page)| words_on(&mut page))
        .collect();
    let new: Vec<_> = said
        .iter()
        .filter(|words| !known.contains(&***words))
        .collect();
    assert!(new.is_empty(), "{WORDS} doesn't have these: {new:#?}");
}
