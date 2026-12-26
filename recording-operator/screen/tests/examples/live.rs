//! Replay an entire stream with control's clock. A page at the end of a
//! song includes both the overview and the lines that arrived since then.

use crate::song;
use crate::studio::{LAPTOP, Studio};
use crate::{Kind, border};
use studio_screen::look;

#[test]
fn the_border_follows_the_last_line() {
    use Kind::*;
    for (name, want) in [
        ("recording", (Red, Red)),
        ("recording-10", (Red, Red)),
        ("recording-start", (Red, Red)),
        ("recording-rig", (Red, Red)),
        ("recording-sparse", (Red, Red)),
        ("recording-sparse-start", (Red, Red)),
        ("recording-trouble", (Red, Red)),
        ("recording-parts-16", (Red, Red)),
        ("recording-crowded", (Red, Red)),
        ("patch-mode", (Red, Red)),
        ("flowing", (Ground, Ground)),
        ("flowing-sparse", (Ground, Ground)),
        ("ready-quiet", (Ground, Ground)),
        ("starting", (Pale, Pale)),
        ("stopping", (Red, Ground)),
        ("interrupted", (Amber, Amber)),
        ("unknown", (Amber, Ground)),
        ("dark", (Ground, Ground)),
    ] {
        let (lines, overview) = song::example(name);
        let mut studio = Studio::new(LAPTOP);
        studio.replay(&lines, overview.as_deref());
        let picture = studio.draw(name);
        assert_eq!(border(&picture), want, "{name}");
        // Both columns of the recording must contain saved sound. A
        // sound check before the key press must never get its color.
        let sound = |left, right| {
            let [r, g, b, _] = look::LIGHT.into_rgba8();
            (left..right).any(|x| (190..990).any(|y| picture.get_pixel(x, y).0 == [r, g, b]))
        };
        let bright_silent_label =
            || (64..152).any(|x| (998..1034).any(|y| picture.get_pixel(x, y).0[0] > 215));
        match name {
            "recording-sparse-start" => assert!(bright_silent_label()),
            "recording-sparse" => assert!(!bright_silent_label()),
            "recording" | "recording-crowded" => {
                assert!(sound(352, 792), "{name}: overview");
                assert!(sound(836, 1716), "{name}: detail");
            }
            "recording-start" => {
                assert!(!sound(836, 1060));
                assert!(sound(1080, 1716));
            }
            "flowing" | "flowing-sparse" => assert!(!sound(356, 1716)),
            "dark" => assert!(picture.pixels().all(|p| p.0 == [0; 3])),
            _ => {}
        }
    }
}

/// Time only this thread building the page. Leave out Vulkan readback,
/// PNG compression, and time spent waiting for other tests to run.
fn cpu_time() -> std::time::Duration {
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

#[test]
fn the_clock_does_not_turn_unsaved_audio_green() {
    let mut studio = Studio::new(LAPTOP);
    studio.replay(r#"{"state":"recording","now":10000,"session":{"name":"a","seconds":30},"tracks":[{"name":"mic","peak":-10}]}
{"state":"interrupted","now":11000,"session":{"name":"a","seconds":30},"tracks":[{"name":"mic","peak":-10}]}
{"state":"recording","now":12000,"session":{"name":"a","seconds":31},"tracks":[{"name":"mic","peak":-10}]}"#, None);
    let image = studio.draw("recovery");
    let [r, g, b, _] = look::LIGHT.into_rgba8();
    assert_eq!(image.get_pixel(1554, 310).0, [r, g, b]);
    assert_ne!(image.get_pixel(1634, 310).0, [r, g, b]);
}
