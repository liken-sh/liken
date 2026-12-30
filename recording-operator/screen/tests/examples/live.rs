//! Replay an entire stream with control's clock. A page at the end of a
//! song includes both the overview and the lines that arrived since then.

use crate::song;
use crate::studio::{LAPTOP, Studio};
use crate::{Edge, FROM, Kind, NUMBER, edge, pixels};
use studio_screen::look;

#[test]
fn the_frame_and_the_color_of_the_sound_follow_the_last_line() {
    use Kind::*;
    for (name, want) in [
        ("recording", Edge::Closed(Red)),
        ("recording-10", Edge::Closed(Red)),
        ("recording-start", Edge::Closed(Red)),
        ("recording-rig", Edge::Closed(Red)),
        ("recording-sparse", Edge::Closed(Red)),
        ("recording-live-keys", Edge::Closed(Red)),
        ("recording-sparse-start", Edge::Closed(Red)),
        ("recording-trouble", Edge::Closed(Red)),
        ("recording-parts-16", Edge::Closed(Red)),
        ("recording-crowded", Edge::Closed(Red)),
        ("patch-mode", Edge::Closed(Red)),
        ("flowing", Edge::None),
        ("flowing-sparse", Edge::None),
        ("ready-quiet", Edge::None),
        ("starting", Edge::None),
        ("stopping", Edge::Dashed(Red)),
        ("interrupted", Edge::Top(Amber)),
        ("unknown", Edge::Dashed(Amber)),
        ("dark", Edge::None),
    ] {
        let (lines, overview) = song::example(name);
        let mut studio = Studio::new(LAPTOP);
        studio.replay(&lines, overview.as_deref());
        let picture = studio.draw(name);
        assert_eq!(edge(&picture), want, "{name}");
        // The soft edges of letters have greys near the one of a wave, and a page with two
        // columns has names everywhere. Only a wave has many pixels of exactly its color.
        let drawn = |color: iced_winit::core::Color| {
            let [r, g, b, _] = color.into_rgba8();
            picture
                .pixels()
                .filter(|pixel| pixel.0 == [r, g, b])
                .count()
        };
        let (saved, unsaved) = (drawn(look::SAVED) > 1000, drawn(look::UNSAVED) > 1000);
        match name {
            "recording" | "recording-crowded" | "recording-live-keys" => {
                assert_eq!((saved, unsaved), (true, false), "{name}");
            }
            // The sound check is still in view.
            "recording-start" => assert_eq!((saved, unsaved), (true, true)),
            "flowing" | "flowing-sparse" => assert_eq!((saved, unsaved), (false, true)),
            "dark" => assert!(picture.pixels().all(|p| p.0 == [0; 3])),
            _ => {}
        }
    }
}

/// Time only this thread building the page. Leave out Vulkan readback,
/// PNG compression, and time spent waiting for other tests to run.
pub fn cpu_time() -> std::time::Duration {
    let mut time = libc::timespec {
        tv_sec: 0,
        tv_nsec: 0,
    };
    // SAFETY: clock_gettime initializes the timespec on success.
    let result = unsafe { libc::clock_gettime(libc::CLOCK_THREAD_CPUTIME_ID, &mut time) };
    assert_eq!(result, 0);
    std::time::Duration::new(time.tv_sec as u64, time.tv_nsec as u32)
}

#[test]
fn crowded_frame() {
    let (lines, overview) = song::example("recording-crowded");
    let mut studio = Studio::new(LAPTOP);
    let (warm, frames) = lines.split_at(lines.match_indices('\n').rev().nth(20).unwrap().0 + 1);
    studio.replay(warm, overview.as_deref());
    studio.frame();
    let mut elapsed = std::time::Duration::ZERO;
    for line in frames.lines() {
        studio.replay(line, None);
        let start = cpu_time();
        studio.frame();
        elapsed += cpu_time() - start;
    }
    eprintln!(
        "18 tracks and 16 parts, CPU time per frame: {:?}",
        elapsed / 20
    );
}

const MIC: &str = r#"[{"name":"mic","peak":-10}]"#;

/// A studio that was in each state for this many seconds, with one loud
/// input.
fn through(states: &[(&str, u32)]) -> Studio {
    let mut studio = Studio::new(LAPTOP);
    let (mut now, mut seconds) = (10, 30);
    for (state, length) in states {
        for _ in 0..*length {
            now += 1;
            seconds += u32::from(*state == "recording");
            let session = format!(r#","session":{{"name":"a","seconds":{seconds}}}"#);
            let session = if *state == "ready" { "" } else { &session };
            let line = format!(
                r#"{{"state":"{state}","live":true,"now":{now}000{session},"tracks":{MIC}}}"#
            );
            studio.replay(&line, None);
        }
    }
    studio
}

/// The color of the sound this many seconds ago, just above the ground of the
/// only row.
fn sound(picture: &image::RgbImage, ago: f64) -> [u8; 3] {
    picture.get_pixel((1860. - ago * 100.) as u32, 490).0
}

#[test]
fn a_loss_is_a_hole_and_not_green() {
    let picture =
        through(&[("recording", 8), ("interrupted", 3), ("recording", 3)]).draw("recovery");
    let [r, g, b, _] = look::SAVED.into_rgba8();
    assert_eq!(sound(&picture, 1.), [r, g, b]);
    assert_ne!(sound(&picture, 3.5), [r, g, b]);
    assert_eq!(sound(&picture, 8.), [r, g, b]);
    assert!(pixels(&picture, look::amber()) > 1000);
}

#[test]
fn a_row_changes_where_the_saving_stopped() {
    let [r, g, b, _] = look::SAVED.into_rgba8();
    for state in ["stopping", "interrupted"] {
        let picture = through(&[("recording", 9), (state, 4)]).draw(&format!("{state}-row"));
        assert_ne!(sound(&picture, 2.), [r, g, b], "{state}");
        assert_eq!(sound(&picture, 6.), [r, g, b], "{state}");
    }
}

/// The first and the last line, and the right edge, of the ink in each label
/// without its level, right of the lines from a sound to what plays it.
fn labels(picture: &image::RgbImage) -> Vec<[u32; 3]> {
    let ground = i32::from(picture.get_pixel(50, 440).0[1]);
    let mut labels: Vec<[u32; 3]> = Vec::new();
    for y in 452..970 {
        let ink = |x: &u32| i32::from(picture.get_pixel(*x, y).0[1]) - ground > 40;
        let Some(right) = (97..NUMBER - 66).filter(ink).max() else {
            continue;
        };
        match labels.last_mut() {
            // The dot of an i has a gap below it.
            Some([_, last, edge]) if *last + 6 > y => (*last, *edge) = (y, right.max(*edge)),
            _ => labels.push([y, y, right]),
        }
    }
    labels
}

/// A quiet Ready page, somebody who plays, and a session have the same rows,
/// and the number or the place in the synthesizer after each name.
#[test]
fn a_label_keeps_its_place_and_its_small_print_in_every_state() {
    let (quiet, _) = song::example("ready-quiet");
    let quiet = quiet.lines().next().unwrap();
    let picture = |state: &str, peak: Option<f64>, numbers: bool| {
        let mut studio = Studio::new(LAPTOP);
        for now in 1..5 {
            let mut line: serde_json::Value = serde_json::from_str(quiet).unwrap();
            line["now"] = serde_json::json!(now * 1000);
            line["state"] = state.into();
            if state != "ready" {
                line["session"] = serde_json::json!({"name": "a", "seconds": now});
            }
            for track in line["tracks"].as_array_mut().unwrap() {
                let track = track.as_object_mut().unwrap();
                track.extend(peak.map(|peak| ("peak".into(), peak.into())));
                track.retain(|field, _| numbers || field != "number");
            }
            studio.replay(&line.to_string(), None);
        }
        labels(&studio.draw(&format!("labels-{state}-{}", peak.is_some())))
    };
    let want = picture("ready", None, true);
    assert_eq!(want.len(), 12, "{want:?}");
    for (state, peak) in [
        ("ready", Some(-20.)),
        ("starting", None),
        ("starting", Some(-20.)),
        ("recording", Some(-9.)),
        ("stopping", None),
    ] {
        let got = picture(state, peak, true);
        assert_eq!(got.len(), want.len(), "{state} at {peak:?}");
        let pairs = got.as_flattened().iter().zip(want.as_flattened());
        for (got, want) in pairs {
            // A brighter name has a wider edge.
            assert!(got.abs_diff(*want) < 2, "{state} at {peak:?}: {got} {want}");
        }
    }
    let without = picture("ready", None, false);
    assert!(without[0][2] + 10 < want[0][2], "the number of the kick");
}

/// A row has its place before anybody plays, and keeps it.
#[test]
fn no_row_moves_when_somebody_plays() {
    let line = |now: u32, peaks: [f64; 3]| {
        let [kick, voice, keys] = peaks;
        format!(
            r#"{{"state":"recording","now":{now}000,"session":{{"name":"a","seconds":{now}}},
            "tracks":[{{"name":"kick","peak":{kick}}},{{"name":"voice","peak":{voice}}},{{"name":"keys-1","peak":{keys}}}],
            "instruments":[{{"name":"organ","tracks":["keys-1"],"saving":true,"selection":"Reed"}}]}}"#
        )
        .replace('\n', "")
    };
    let picture = |peaks: [f64; 3]| {
        let mut studio = Studio::new(LAPTOP);
        for now in 1..20 {
            studio.replay(&line(now, peaks), None);
        }
        studio.draw("fixed-rows")
    };
    let silent = labels(&picture([-90., -90., -90.]));
    assert_eq!(silent.len(), 4, "{silent:?}");
    for playing in 0..3 {
        let mut peaks = [-90.; 3];
        peaks[playing] = -12.;
        let got = labels(&picture(peaks));
        // A brighter name has a wider edge.
        let near = |got: &[u32; 3], want: &[u32; 3]| {
            let mut edges = got.iter().zip(want);
            edges.all(|(got, want)| got.abs_diff(*want) < 2)
        };
        let same = got.len() == silent.len() && got.iter().zip(&silent).all(|(a, b)| near(a, b));
        assert!(same, "row {playing}: {got:?} and {silent:?}");
    }
}

/// Every row has its place, so with the full rig only the place of the chart
/// has room for a long story.
#[test]
fn a_full_page_tells_its_faults_in_the_place_of_the_chart() {
    let (lines, _) = song::example("recording-rig");
    let rig: serde_json::Value = serde_json::from_str(lines.lines().next().unwrap()).unwrap();
    let full = "Trying again at 19:35. The file server of the archive has no space left";
    let failed = |directory: &str, message: &str| {
        let directory = format!("2031-04-{directory}");
        serde_json::json!({"state": "failed", "directory": directory, "message": message})
    };
    let sessions = [
        ("last", failed("05T19-20-evening", full)),
        ("unsaved", failed("02T18-05-morning", full)),
    ];
    let press = "The key press started nothing. The mixer didn't answer within 5 seconds";
    let tuner = "The tuner isn't working. Its pod has no access to the microphone";
    let tuner = serde_json::json!({"state": "failed", "message": tuner});
    let mut all = sessions.to_vec();
    all.extend([("message", press.into()), ("tuner", tuner)]);
    let long = [(
        "last",
        failed("05T19-20-evening", &format!("{full}. ").repeat(4)),
    )];
    let draw = |name: &str, faults: &[(&str, serde_json::Value)], peak: Option<f64>| {
        let mut line = rig.clone();
        line["state"] = "ready".into();
        line.as_object_mut().unwrap().remove("session");
        let organ = line["instruments"][0].as_object_mut().unwrap();
        organ.remove("channels");
        for track in line["tracks"].as_array_mut().unwrap() {
            track["peak"] = peak.unwrap_or(-90.).into();
        }
        for (field, value) in faults {
            line[*field] = value.clone();
        }
        let mut studio = Studio::new(LAPTOP);
        studio.replay(&line.to_string(), None);
        studio.draw(name)
    };
    let without = draw("fault-none", &[], None);
    let area = |picture: &image::RgbImage, [x, y, width, height]: [u32; 4]| {
        image::imageops::crop_imm(picture, x, y, width, height).to_image()
    };
    let (chart, foot) = ([FROM, 110, 1860 - FROM, 340], [0, 1010, 1920, 70]);
    let (rows, bar) = ([0, 452, 1920, 560], [46, 410, 480, 20]);
    for (name, faults) in [
        ("fault-two-sessions", &sessions[..]),
        ("fault-all-at-once", &all[..]),
        ("fault-long-message", &long[..]),
    ] {
        let quiet = draw(name, faults, None);
        assert!(area(&quiet, chart) != area(&without, chart), "{name}");
        for place in [foot, rows, bar] {
            assert!(area(&quiet, place) == area(&without, place), "{name}");
        }
        let playing = draw(&format!("{name}-playing"), faults, Some(-20.));
        assert!(area(&playing, chart) == area(&without, chart), "{name}");
        assert!(area(&playing, foot) != area(&without, foot), "{name}");
    }
}
