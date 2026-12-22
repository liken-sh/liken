//! The main part of a page: the state, the length of the session, and the
//! sentences that explain them.
//!
//! A page of a session has its state along the top, over the time. Ready
//! and Starting have no time, so their word is the large thing on the page.

use iced_wgpu::Renderer;
use iced_widget::canvas::Frame;
use iced_winit::core::{Color, Point, Rectangle, Size};

use super::pen::{self, Side};
use super::{Layout, foot};
use crate::look;
use crate::studio::Status;
use crate::words::{Sentence, Tone, Words, records};

/// The part of a wide surface that the time gets. The meters are beside it.
const TIME_SHARE: f32 = 0.38;

/// The most of the room below the time that a warning may take from the
/// meters.
const WARNING_SHARE: f32 = 0.35;

/// The most tracks that fit below a time of the full size.
const FEW: usize = 7;

/// Draws everything but a time that moves. Returns the room below it.
pub fn draw(frame: &mut Frame<Renderer>, layout: &Layout, words: &Words) -> Rectangle {
    head(frame, layout, words);
    if let Some(time) = &words.stood_at {
        self::time(frame, layout, words, time);
    }
    if large_word(words.status) {
        let size = layout.of(look::WORD);
        pen::write(
            frame,
            words.state,
            Point::new(
                layout.inside().x - look::BEARING * size,
                body(layout, words).y - look::ABOVE * size,
            ),
            Side::Left,
            size,
            f32::INFINITY,
            match words.status {
                Status::Ready => look::muted(),
                _ => look::text(),
            },
        );
    }
    for placed in sentences(layout, words) {
        pen::write(
            frame,
            placed.text,
            placed.at,
            Side::Left,
            placed.size,
            placed.width,
            placed.color,
        );
    }
    below(layout, words)
}

/// Draws the length of the session.
pub fn time(frame: &mut Frame<Renderer>, layout: &Layout, words: &Words, time: &str) {
    let room = time_room(layout, words);
    let fits = room.width / pen::measure(time, 1000.0, f32::INFINITY).width * 1000.0;
    let size = (room.height / look::CAPITAL).min(fits);
    let color = match words.status {
        Status::Stopping => look::muted(),
        _ => look::text(),
    };
    // Every digit of Source Sans 3 has the same width, so the time doesn't
    // shift as it counts.
    pen::write(
        frame,
        time,
        Point::new(room.x - look::BEARING * size, room.y - look::ABOVE * size),
        Side::Left,
        size,
        f32::INFINITY,
        color,
    );
}

/// The room between the last sentence and the foot, where the meters go.
pub fn below(layout: &Layout, words: &Words) -> Rectangle {
    let body = body(layout, words);
    let bottom = body.y + body.height;
    if layout.wide {
        let time = time_room(layout, words);
        let left = time.x + time.width + layout.of(70.0);
        return Rectangle {
            x: left,
            width: body.x + body.width - left,
            ..body
        };
    }
    let top = sentences(layout, words)
        .last()
        .map_or(after_large(layout, words), |last| last.bottom)
        + layout.of(12.0);
    Rectangle {
        y: top,
        height: (bottom - top).max(1.0),
        ..body
    }
}

fn large_word(status: Status) -> bool {
    matches!(status, Status::Ready | Status::Starting)
}

/// The top line: the state, unless it is the large word, and the studio.
fn head(frame: &mut Frame<Renderer>, layout: &Layout, words: &Words) {
    let inside = layout.inside();
    let name = layout.text(look::LABEL);
    let title = layout.text(look::TITLE);
    // The box of the name starts at the margin, as the clock's does on the
    // idle screen. The capitals of the state are level with the name's.
    let capitals = inside.y + look::ABOVE * name;
    let (side, x, color) = match words.status {
        Status::Ready => (Side::Left, inside.x, look::quiet()),
        Status::Starting => (Side::Left, inside.x, look::muted()),
        _ => (Side::Right, inside.x + inside.width, look::muted()),
    };
    let mut room = inside.width;
    if !large_word(words.status) {
        pen::write(
            frame,
            words.state,
            Point::new(inside.x, capitals - look::ABOVE * title),
            Side::Left,
            title,
            f32::INFINITY,
            match words.status {
                Status::Recording | Status::Stopping => look::RED_TEXT,
                _ => look::amber(),
            },
        );
        room -= pen::measure(words.state, title, f32::INFINITY).width + layout.of(40.0);
    }
    pen::write(
        frame,
        pen::cut(&words.studio, name, room),
        Point::new(x, inside.y),
        side,
        name,
        f32::INFINITY,
        color,
    );
}

/// The room between the top line and the foot.
fn body(layout: &Layout, words: &Words) -> Rectangle {
    let inside = layout.inside();
    let head = layout.text(look::TITLE * look::CAPITAL);
    // The large word is in the middle of the page and not under the top
    // line, except on a surface with little height.
    let gap = match (large_word(words.status), layout.wide) {
        (true, false) => 216.0,
        (true, true) => 56.0,
        (false, _) => 70.0,
    };
    let top = inside.y + head + layout.of(gap);
    let bottom = inside.y + inside.height - layout.text(foot::HEIGHT) - layout.of(24.0);
    Rectangle {
        y: top,
        height: (bottom - top).max(1.0),
        ..inside
    }
}

/// The room of the time, from the top to the bottom of its digits.
fn time_room(layout: &Layout, words: &Words) -> Rectangle {
    let body = body(layout, words);
    let size = match words.tracks.len() {
        _ if layout.wide => look::TIME * 1.35,
        0..=FEW => look::TIME,
        // A long list of tracks needs the height more.
        _ if words.status == Status::Recording => look::TIME * 0.72,
        _ => look::TIME,
    };
    let beside_meters = layout.wide && words.status == Status::Recording;
    Rectangle {
        width: body.width * if beside_meters { TIME_SHARE } else { 1.0 },
        height: layout.of(size * look::CAPITAL),
        ..body
    }
}

/// The y below the large word or the time.
fn after_large(layout: &Layout, words: &Words) -> f32 {
    let body = body(layout, words);
    match words.status {
        Status::Unknown(_) => body.y,
        // The word has a letter that reaches below its line.
        status if large_word(status) => body.y + layout.of(look::WORD * look::CAPITAL + 70.0),
        _ => body.y + time_room(layout, words).height + layout.of(48.0),
    }
}

/// A sentence with its place on the page.
struct Placed {
    text: String,
    at: Point,
    size: f32,
    width: f32,
    color: Color,
    bottom: f32,
}

/// The sentences below the large word or the time. Each one has the largest
/// of its sizes that leaves room for the ones after it. A text that is too
/// long at the smallest size loses its end, because it would otherwise cover
/// the foot or the meters.
fn sentences(layout: &Layout, words: &Words) -> Vec<Placed> {
    let body = body(layout, words);
    let bottom = body.y + body.height;
    let beside_meters = layout.wide && words.status == Status::Recording;
    let width = match beside_meters {
        true => time_room(layout, words).width,
        // Long lines are hard to read from a distance.
        false => body.width.min(layout.text(1560.0)),
    };
    let gap = layout.of(18.0);
    let mut y = after_large(layout, words);
    let bottom = match words.status {
        Status::Recording if !layout.wide => y + (bottom - y) * WARNING_SHARE,
        _ => bottom,
    };
    let count = words.sentences.len();
    words
        .sentences
        .iter()
        .enumerate()
        .map(|(index, sentence)| {
            let later = (count - index - 1) as f32;
            let share = ((bottom - y) / (later + 1.0) - gap).max(1.0);
            let sizes = sizes(sentence).map(|size| layout.text(size));
            // The later sentences need at least a small line each.
            let line = look::line_box(sizes[4]);
            let most = (bottom - y - later * (line + gap) - gap).max(line);
            let text = shortened(sentence, sizes[0], width);
            let size = pen::fit(&text, &sizes, Size::new(width, share));
            let text = pen::start(&text, size, Size::new(width, most));
            let height = pen::measure(&text, size, width).height;
            let at = Point::new(body.x, y);
            y += height + gap;
            Placed {
                text,
                at,
                size,
                width,
                color: color(sentence.tone, words.status),
                bottom: y,
            }
        })
        .collect()
}

/// A sentence that lists the tracks, with as many names as fit on two lines.
fn shortened(sentence: &Sentence, size: f32, width: f32) -> String {
    let room = 2.5 * look::line_box(size);
    let fits = |text: &String| pen::measure(text, size, width).height < room;
    if sentence.names.is_empty() || fits(&sentence.text) {
        return sentence.text.clone();
    }
    (1..sentence.names.len())
        .rev()
        .map(|shown| records(&sentence.names, shown))
        .find(fits)
        .unwrap_or_else(|| sentence.text.clone())
}

fn sizes(sentence: &Sentence) -> [f32; 5] {
    match sentence.tone {
        Tone::Loud => [110.0, 90.0, 72.0, 58.0, look::SENTENCE],
        Tone::Plain | Tone::Warning => [look::SENTENCE, 38.0, look::LABEL, look::SMALL, look::TINY],
        Tone::Quiet => [look::LABEL, 28.0, look::SMALL, 23.0, look::TINY],
    }
}

fn color(tone: Tone, status: Status) -> Color {
    match tone {
        Tone::Loud | Tone::Plain => look::text(),
        Tone::Warning => look::amber(),
        Tone::Quiet if status == Status::Ready => look::quiet(),
        Tone::Quiet => look::muted(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::stream::Heard;
    use crate::studio::Studio;

    const MESSAGE: &str = "The outbox has space for less than an hour of audio, and the archive \
        hasn't answered since the last session, so nothing in the outbox can be deleted";

    fn words(state: &str, tracks: usize) -> Words {
        let tracks: Vec<String> = (1..=tracks)
            .map(|track| format!(r#"{{"name":"track-{track}"}}"#))
            .collect();
        let session = if state == "ready" {
            "null"
        } else {
            r#"{"name":"a","seconds":83}"#
        };
        let line = format!(
            r#"{{"state":"{state}","message":"{MESSAGE}","tracks":[{}],
                "session":{session},"last":{{"state":"failed","message":"{MESSAGE}"}},
                "unsaved":{{"state":"failed","directory":"practice-room/2026-12-21-1915"}}}}"#,
            tracks.join(",")
        );
        let mut studio = Studio::default();
        studio.hear(&Heard::Line(line), 0.0);
        Words::of(&studio, 0.0)
    }

    #[test]
    fn the_longest_page_of_every_state_stays_above_the_foot() {
        liken_iced::font::load();
        for (width, height) in [(1920.0, 1080.0), (1280.0, 400.0), (800.0, 1280.0)] {
            let layout = Layout::new(Size::new(width, height));
            let inside = layout.inside();
            let foot = inside.y + inside.height - layout.text(foot::HEIGHT);
            for state in ["ready", "starting", "interrupted", "stopping", "unknown"] {
                let words = words(state, 32);
                let last = sentences(&layout, &words).pop().expect("a sentence");
                assert!(
                    last.bottom <= foot + layout.of(20.0),
                    "{state} at {width}x{height}: the text ends at {}, and the foot is at {foot}",
                    last.bottom
                );
            }
        }
    }

    /// A message can have a program's whole output, or a path without a
    /// space to break it at.
    #[test]
    fn a_message_that_is_too_long_ends_with_an_ellipsis() {
        liken_iced::font::load();
        let messages = [
            "The archive refused kick.wav. ".repeat(200),
            "/archive/practice-room".repeat(200),
        ];
        for (width, height) in [(1920.0, 1080.0), (1280.0, 400.0), (800.0, 1280.0)] {
            let layout = Layout::new(Size::new(width, height));
            let inside = layout.inside();
            let foot = inside.y + inside.height - layout.text(foot::HEIGHT);
            for message in &messages {
                let line = format!(
                    r#"{{"state":"ready","tracks":[{{"name":"kick"}}],
                        "last":{{"state":"saving","directory":"a/b","message":"{message}"}}}}"#
                );
                let mut studio = Studio::default();
                studio.hear(&Heard::Line(line), 0.0);
                let last = sentences(&layout, &Words::of(&studio, 0.0))
                    .pop()
                    .expect("a sentence");
                let size = pen::measure(&last.text, last.size, last.width);
                assert!(
                    last.at.y + size.height <= foot && size.width <= last.width,
                    "at {width}x{height}, a text of {size:?} starts at {} and the foot is at {foot}",
                    last.at.y
                );
                assert!(last.text.starts_with("The session a/b isn't saved yet."));
                assert!(last.text.ends_with('…'), "{}", last.text);
            }
        }
    }

    #[test]
    fn a_long_list_of_tracks_ends_after_two_lines() {
        liken_iced::font::load();
        let layout = Layout::new(Size::new(1920.0, 1080.0));
        let list = |tracks| {
            let mut words = words("ready", tracks);
            words
                .sentences
                .retain(|sentence| !sentence.names.is_empty());
            sentences(&layout, &words).remove(0)
        };

        assert!(list(18).text.ends_with("track-17, and track-18"));
        let long = list(32);
        assert!(long.text.ends_with(" more"), "{}", long.text);
        let height = pen::measure(&long.text, long.size, long.width).height;
        assert!(height < 2.5 * look::line_box(long.size));
    }

    #[test]
    fn the_meters_have_room_below_or_beside_the_time() {
        liken_iced::font::load();
        for (width, height) in [(1920.0, 1080.0), (1280.0, 400.0), (800.0, 1280.0)] {
            let layout = Layout::new(Size::new(width, height));
            let words = words("recording", 32);
            let room = below(&layout, &words);
            assert_eq!(room.intersection(&time_room(&layout, &words)), None);
            assert!(
                room.height > height * 0.25,
                "{width}x{height} leaves the meters {} pixels",
                room.height
            );
        }
    }
}
