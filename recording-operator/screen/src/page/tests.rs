use super::*;
use crate::stream::Heard;
use serde_json::json;

fn row(name: &str, small: &[&str], value: &str) -> Row {
    Row {
        place: grid::lay(&[grid::Item::of(grid::Kind::Sound(0))], 1080. - grid::FOOT)
            .rows
            .remove(0),
        name: name.into(),
        small: small.iter().map(ToString::to_string).collect(),
        value: value.into(),
        bright: false,
        alarm: None,
        tracks: Vec::new(),
        backing: false,
        state: "",
        notes: None,
        sequencer: None,
        plays: None,
        mark: None,
    }
}

/// The grid of this many inputs, and the width of its labels.
fn label(inputs: usize) -> (Grid, f32) {
    let sounds = (0..inputs).map(|i| grid::Item::of(grid::Kind::Sound(i)));
    let grid = grid::lay(&sounds.collect::<Vec<_>>(), 1080. - grid::FOOT);
    let lane = Lane::of(&Layout::new(Size::new(1920., 1080.)), &grid, 0, 0.);
    (grid, lane.number - lane.left)
}

#[test]
fn the_small_print_follows_the_name_and_leaves_the_level_its_room() {
    liken_iced::font::load();
    for (grid, room) in [label(3), label(32)] {
        for name in ["bass", "overhead", "backing-vocal", "a-longer-name-of-one"] {
            let quiet = small_print(&row(name, &["17·18"], ""), &grid, room);
            for level in 0..40 {
                let level = format!("−{level}");
                let row = row(name, &["17·18"], &level);
                let at = small_print(&row, &grid, room);
                assert_eq!(at, quiet, "{name} at {level}");
                let Some((at, _)) = at else { continue };
                let end = at + pen::width("17·18", grid.small);
                let name = pen::width(name, grid.text);
                assert!(at > name + 4., "{at} is in the name");
                let level = room - pen::width(&level, grid.text);
                assert!(end + 4. < level, "{end} is in the level");
            }
        }
    }
}

/// Beside a key, in one column of rows and in two.
#[test]
fn the_word_of_a_song_that_is_heard_directly_has_its_room() {
    liken_iced::font::load();
    for (grid, room) in [label(3), label(18), label(32)] {
        let room = room - INDENT;
        for name in ["phone", "computer"] {
            let row = row(name, &["direct", "in 17·18"], "−7");
            let (_, small) = small_print(&row, &grid, room).unwrap();
            assert!(small.starts_with("direct"), "{name}: {small}");
        }
    }
}

#[test]
fn a_long_name_or_a_fault_has_no_small_print() {
    liken_iced::font::load();
    let (grid, room) = label(32);
    let shown = |row: &Row| small_print(row, &grid, room).is_some();
    assert!(shown(&row("vocal", &["17·18"], "−7")));
    assert!(!shown(&row("vocal", &[], "−7")));
    assert!(!shown(&row("second-guitar-amplifier", &["17·18"], "")));
    for alarm in [Alarm::Clip, Alarm::Fault] {
        let fault = Row {
            alarm: Some(alarm),
            ..row("vocal", &["17·18"], "clip")
        };
        assert!(!shown(&fault), "{alarm:?}");
    }
    let away = Row {
        notes: Some(("organ".into(), rows::Channels::Except(Vec::new()))),
        ..row("Low Tide", &["ch 2", "PR-B 31"], "disconnected")
    };
    assert!(!shown(&away));
}

/// An instrument without its keyboard, in one column of rows and in two. The word can cost
/// some of the name, and never covers the level or the badge.
#[test]
fn a_state_is_never_left_out() {
    liken_iced::font::load();
    for (grid, room) in [label(3), label(18), label(32)] {
        let room = room - INDENT;
        for name in ["organ", "sound-module", "a-longer-name-of-a-synthesizer"] {
            let badges = caps::Badges {
                muted: true,
                short: grid.columns > 1,
                ..caps::Badges::default()
            };
            let muted = badges.width(grid.text);
            for (alarm, badge) in [(None, 0.), (None, muted), (Some(Alarm::Clip), 0.)] {
                let row = Row {
                    state: "disconnected",
                    alarm,
                    ..row(name, &["disconnected", "in 7·8", "Harbor Set"], "−7")
                };
                let level = pen::width(WIDEST, grid.text) + 14.;
                let kept = room - level - badge;
                let (wide, print) = words(&row, &grid, (kept, kept, room - badge));
                let (at, small) = print.unwrap();
                let case =
                    format!("{name} {alarm:?} with a badge of {badge}: {wide}, {at} {small}");
                assert!(small.starts_with("disconnected"), "{case}");
                assert!(at + pen::width(&small, grid.small) <= kept + 5., "{case}");
                assert!(
                    wide >= 40. && at >= wide.min(pen::width(name, grid.text)) + GAP - 0.1,
                    "{case}"
                );
            }
        }
    }
}

/// The last pieces go first, by the widest level and not by the one of the
/// moment.
#[test]
fn small_print_without_room_loses_its_least_useful_pieces() {
    liken_iced::font::load();
    let (grid, _) = label(32);
    let level = GAP + pen::width(WIDEST, grid.text);
    for (name, small, notes) in [
        ("overhead", ["17·18", "Harbor Set"], false),
        ("Reed", ["ch 12", "PR-A 12"], true),
    ] {
        let both = small.join(" · ");
        // The room that the name needs with this print. A row of notes has no level.
        let needed = |print: &str| {
            let level = if notes { 0. } else { level };
            pen::width(name, grid.text) + GAP + pen::width(print, grid.small) + level
        };
        for (room, want) in [
            (needed(&both) + 0.1, Some(&*both)),
            (needed(&both) - 0.1, Some(small[0])),
            (needed(small[0]) + 0.1, Some(small[0])),
            (needed(small[0]) - 0.1, None),
        ] {
            for value in if notes { &[""][..] } else { &["", "−7"] } {
                let row = Row {
                    notes: notes.then(|| ("organ".into(), rows::Channels::Except(Vec::new()))),
                    ..row(name, &small, value)
                };
                let shown = small_print(&row, &grid, room).map(|(_, small)| small);
                assert_eq!(shown.as_deref(), want, "{name} in {room}");
            }
        }
    }
}

/// The labels of two columns have less room than those of one.
#[test]
fn a_short_name_in_two_columns_has_all_of_its_small_print() {
    liken_iced::font::load();
    let (grid, room) = label(32);
    assert_eq!(grid.columns, 2);
    let keys = row("keys", &["17·18", "Harbor Set"], "−7");
    let shown = small_print(&keys, &grid, room).map(|(_, small)| small);
    assert_eq!(shown.as_deref(), Some("17·18 · Harbor Set"));
}

/// Two microphones can differ only in the middle of their names, so a mute never
/// takes letters from one.
#[test]
fn a_muted_input_in_two_columns_has_its_whole_name() {
    liken_iced::font::load();
    let (grid, room) = label(32);
    let badges = caps::Badges {
        muted: true,
        solos: true,
        short: true,
        ..caps::Badges::default()
    };
    let level = pen::width(WIDEST, grid.text) + 14.;
    let room = room - INDENT - level - badges.width(grid.text);
    let least = 16.;
    for name in [
        "overhead",
        "snare-bottom",
        "backing-vocal",
        "guitar-amplifier",
    ] {
        assert!(pen::width(name, least) <= room, "{name} in {room}");
    }
    // One of a usual length is not much smaller than without the mute.
    assert!(pen::width("overhead", 26.) <= room, "{room}");
}

/// The mixer mutes most microphones when nobody plays, and that is when a person
/// checks which input each one is in.
#[test]
fn a_muted_input_in_one_column_has_its_number() {
    liken_iced::font::load();
    let (grid, room) = label(8);
    assert_eq!(grid.columns, 1);
    let badges = caps::Badges {
        muted: true,
        ..caps::Badges::default()
    };
    let room = room - INDENT - badges.width(grid.text);
    for name in ["drum-center", "bass-cabinet"] {
        let shown = small_print(&row(name, &["in 10"], ""), &grid, room);
        assert_eq!(
            shown.map(|(_, small)| small).as_deref(),
            Some("in 10"),
            "{name}"
        );
    }
}

fn page(studio: &Studio, at: f64) -> Page {
    Page::of(studio, Layout::new(Size::new(1920., 1080.)), at, None)
}

/// The rows of a quiet Ready page are those of the page of a player.
#[test]
fn no_row_moves_when_somebody_starts_to_play_on_ready() {
    let line = |now: u32, peak: f64| {
        let line = format!(
            r#"{{"state":"ready","live":true,"now":{now}000,"tracks":[
            {{"name":"kick","number":1,"peak":-90}},{{"name":"voice","number":2,"peak":{peak}}}],
            "instruments":[{{"name":"organ","parts":[{{"patch":"Reed","bank":"PR-A 4"}}]}}]}}"#
        );
        Heard::Line(line)
    };
    let mut studio = Studio::default();
    studio.hear(&line(1, -90.), 1.);
    let quiet = page(&studio, 1.);
    studio.hear(&line(2, -12.), 2.);
    let playing = page(&studio, 2.);
    assert_eq!((quiet.still, playing.still), (true, false));
    assert!(quiet.fixed.grid == playing.fixed.grid);
    let labels = |page: &Page| -> Vec<_> {
        let rows = page.fixed.rows.iter();
        rows.map(|row| (row.name.clone(), row.small.clone()))
            .collect()
    };
    assert_eq!(labels(&quiet), labels(&playing));
    assert_eq!(quiet.fixed.rows.len(), 4);
}

/// Ready can be on for days, and a quiet room still has some noise.
#[test]
fn a_quiet_ready_page_is_one_picture() {
    let mut studio = Studio::default();
    let mut hear = |now: u32, peak: f64| {
        let line = format!(
            r#"{{"state":"ready","live":true,"now":{now}000,
            "tracks":[{{"name":"voice","number":2,"peak":{peak}}}]}}"#
        );
        studio.hear(&Heard::Line(line), f64::from(now));
        (
            page(&studio, f64::from(now)),
            studio.next_change(f64::from(now)),
        )
    };
    let (playing, next) = hear(1, -12.);
    assert_eq!(next, Some(1.));
    assert!(playing != hear(2, -64.).0);
    let (still, next) = hear(18, -64.);
    // The header says for 30 seconds that nothing is saved.
    assert!(still == hear(19, -66.).0);
    assert_eq!(next, Some(23.), "only the end of the stream");
}

const FULL: &str = "Trying again at 19:35. The file server of the archive has no space left";

/// A Ready line with this many inputs, a synthesizer with five parts and a
/// tuner, and with these faults.
fn rig(now: u32, inputs: usize, peak: f64, faults: &serde_json::Value) -> Heard {
    let names = ["kick", "snare", "bass", "guitar", "piano", "vocal", "phone"];
    let track = |(i, name)| json!({"name": format!("{name}-{i}"), "peak": peak});
    let tracks: Vec<_> = (0..inputs)
        .zip(names.into_iter().cycle())
        .map(track)
        .collect();
    let part = |channel| json!({"channel": channel, "patch": "Reed", "bank": "PR-A 4"});
    let parts: Vec<_> = (1..=5).map(part).collect();
    let mut line = json!({
        "state": "ready", "live": true, "now": now * 1000, "tracks": tracks,
        "instruments": [{"name": "organ", "selection": "Harbor Set", "parts": parts}],
        "tuner": {"state": "listening", "reference": 440},
    });
    let line = line.as_object_mut().unwrap();
    line.extend(faults.as_object().unwrap().clone());
    Heard::Line(serde_json::Value::from(line.clone()).to_string())
}

fn unsaved(message: &str) -> serde_json::Value {
    json!({
        "last": {"state": "failed", "directory": "2031-04-05T19-20-evening", "message": message},
        "unsaved": {"state": "failed", "directory": "2031-04-02T18-05-morning", "message": "No"},
    })
}

/// Ready stays on for days, and its sentences are how somebody learns what
/// is wrong.
#[test]
fn a_quiet_ready_page_has_every_sentence_whole() {
    liken_iced::font::load();
    let mut untuned = unsaved(FULL);
    untuned["tuner"] = serde_json::Value::Null;
    let failed = json!({"state": "failed", "message":
        "The tuner can't listen, because the pod of its microphone has no access to it"});
    let mut all = unsaved(FULL);
    all["tuner"] = failed;
    all["message"] = "The key press did nothing. The mixer didn't answer within 5 seconds".into();
    let long = json!({"last": {"state": "failed", "directory": "2031-04-05T19-20-evening",
        "message": format!("{FULL}. ").repeat(3).trim_end()}});
    for (name, faults, count) in [
        ("two sessions", unsaved(FULL), 2),
        ("no tuner", untuned, 2),
        ("all at once", all, 4),
        ("a long message", long, 1),
    ] {
        for (inputs, size) in [
            (7, Size::new(1920., 1080.)),
            (30, Size::new(1920., 1080.)),
            (7, Size::new(1280., 400.)),
        ] {
            let mut studio = Studio::default();
            studio.hear(&rig(1, inputs, -90., &faults), 1.);
            let layout = Layout::new(size);
            let page = Page::of(&studio, layout, 1., None);
            let sentences = &page.fixed.words.sentences;
            assert_eq!(sentences.len(), count, "{name}");
            let written = page.fixed.foot(&layout).written;
            assert!(
                foot::whole(&written, sentences),
                "{name}, {inputs}: {written:#?}"
            );
            // Only a very wide foot has room for them.
            assert!(page.fixed.raised || size.height < 1080., "{name}, {inputs}");
            let grid = &page.fixed.grid;
            let (top, height) = grid.tuner;
            for one in written {
                let end = one.at.y + pen::measure(&one.text, one.size, one.width).height;
                let chart = one.at.y >= top && end <= top + height;
                let foot = one.at.y >= grid.bottom + 44. && end <= layout.height();
                // Four lines are all that a low tuner has room for.
                let place = if grid.dense { chart || foot } else { chart };
                let place = if page.fixed.raised { place } else { foot };
                assert!(place, "{name}, {inputs}: {one:?}");
            }
        }
    }
}

/// The chart is for the player, and nothing else of the page moves.
#[test]
fn the_sentences_go_to_the_foot_when_somebody_plays() {
    liken_iced::font::load();
    let layout = Layout::new(Size::new(1920., 1080.));
    let mut studio = Studio::default();
    studio.hear(&rig(1, 7, -90., &unsaved(FULL)), 1.);
    let quiet = page(&studio, 1.);
    studio.hear(&rig(2, 7, -12., &unsaved(FULL)), 2.);
    let playing = page(&studio, 2.);
    assert_eq!((quiet.fixed.raised, playing.fixed.raised), (true, false));
    assert!(quiet.fixed.grid == playing.fixed.grid);
    let foot = playing.fixed.foot(&layout).written;
    assert!(foot.iter().all(|one| one.at.y > playing.fixed.grid.bottom));

    // With few inputs, the foot has room for all of them.
    let mut studio = Studio::default();
    let line = r#"{"state":"ready","tracks":[{"name":"vocal"}],
        "last":{"state":"failed","directory":"a/b","message":"The archive is full"}}"#;
    studio.hear(&Heard::Line(line.replace('\n', "")), 1.);
    assert!(!page(&studio, 1.).fixed.raised);
}

#[test]
fn a_studio_that_is_not_ready_has_no_rows() {
    let mut studio = Studio::default();
    let line = r#"{"state":"ready","message":"The mixer is off","tuner":{"state":"failed"}}"#;
    studio.hear(&Heard::Line(line.into()), 1.);
    let page = page(&studio, 1.);
    assert!(!page.live());
    assert_eq!(page.fixed.words.sentences[0].text, "The mixer is off");
}
