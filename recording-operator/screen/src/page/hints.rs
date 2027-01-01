//! The keys at the foot, and the list of all keys. A key has one place at the
//! foot on every page, so nothing moves there when another one comes or goes.
use super::{
    Canvas, Fixed, Layout, Sheet, caps,
    foot::{self, SIZE, Written},
    lane::LEFT,
    pen::{self, Side::Left},
};
use crate::{
    contract::Hint,
    look::{self, muted, text},
    words::{Sentence, Tone},
};

/// The baseline of the foot, from the bottom of the page.
const BASE: f32 = 58.;

/// The key that closes and opens the list. It stays also when a sentence has the
/// foot.
const LIST: &str = "/";

/// The space between a key and what it does.
const GAP: f32 = 12.;

/// The places of the keys on a page that is 1920 wide.
fn place(keys: &str) -> Option<f32> {
    Some(match keys {
        "enter" => 60.,
        "backspace" | "delete" | "↑ ↓" | "− =" => 340.,
        "l" => 530.,
        "b" => 550.,
        "m" | "r" | "g" => 752.,
        "← →" => 850.,
        "s" => 904.,
        "[ ]" => 1056.,
        "f" | "n" | "k" => 1160.,
        "j" => 1368.,
        "esc" | "c" => 1400.,
        _ => return None,
    })
}

/// The space between two keys when a pad does only one of them. It is wider than the one
/// between a key and its own pad.
const BETWEEN: f32 = 22.;

/// The keys of a hint with the pads that do the same. `control` names the key when the pads
/// of a pair of keys aren't for both, as in `] pad 4`, and each key is a group then.
fn groups(keys: &str, pad: Option<&str>) -> Vec<(String, Option<String>)> {
    let whole = vec![(keys.to_owned(), pad.map(Into::into))];
    let Some(pad) = pad else {
        return whole;
    };
    let mut own: Vec<_> = keys.split(' ').map(|key| (key.to_owned(), None)).collect();
    for words in pad.split(", ") {
        let of = |(key, _): &&mut (String, Option<String>)| {
            words
                .strip_prefix(&**key)
                .is_some_and(|rest| rest.starts_with(' '))
        };
        let Some((key, pad)) = own.iter_mut().find(of) else {
            return whole;
        };
        *pad = Some(words[key.len() + 1..].to_owned());
    }
    own
}

/// The width of the keys with their pads.
fn width(keys: &str, pad: Option<&str>) -> f32 {
    let groups = groups(keys, pad);
    let group = |(keys, pad): &(String, Option<String>)| {
        let pad = pad.as_ref();
        caps::width(keys, SIZE) + pad.map_or(0., |pad| GAP + pen::width(pad, SIZE))
    };
    groups.iter().map(group).sum::<f32>() + BETWEEN * (groups.len() - 1) as f32
}

/// A hint in its place, with as much of its words as fits there.
#[derive(Debug, Clone, PartialEq)]
pub struct Placed {
    pub keys: String,
    /// The pads that do the same, where they have room.
    pub pad: Option<String>,
    pub does: String,
    pub x: f32,
}

impl Placed {
    /// Where the words after the keys and the pads begin.
    fn words(&self) -> f32 {
        self.x + width(&self.keys, self.pad.as_deref()) + GAP
    }

    fn end(&self) -> f32 {
        self.words() + pen::width(&self.does, SIZE)
    }
}

/// The hints from left to right. A key that this program has no place for is
/// only in the list of all keys.
fn lay(hints: &[Hint], layout: &Layout) -> Vec<Placed> {
    // A page that is narrower than 1920 has the same places closer together.
    let narrow = ((layout.right() - LEFT) / 1800.).min(1.);
    let at = |hint: &Hint| {
        let mut placed = Placed {
            keys: hint.keys.clone(),
            pad: hint.pad.clone(),
            does: hint.does.clone(),
            x: 0.,
        };
        placed.x = if hint.keys == LIST {
            layout.right() - placed.end()
        } else {
            LEFT + (place(&hint.keys)? - LEFT) * narrow
        };
        Some(placed)
    };
    let mut placed: Vec<_> = hints.iter().filter_map(at).collect();
    placed.sort_by(|one, other| one.x.total_cmp(&other.x));
    for i in 1..placed.len() {
        let right = placed[i].x - 24.;
        let hint = &mut placed[i - 1];
        // The list of all keys has the pads too, so they go first.
        if hint.end() > right {
            hint.pad = None;
        }
        hint.does = pen::cut(&hint.does, SIZE, right - hint.words());
    }
    placed
}

/// What the foot of a page with hints has.
#[derive(Debug, Clone, PartialEq, Default)]
pub struct Foot {
    pub written: Vec<Written>,
    pub hints: Vec<Placed>,
}

/// The least room for a sentence beside the hints.
const BESIDE: f32 = 300.;

/// The sentences and the hints. What is wrong is more important than the keys,
/// so it takes their places. Everything else is written after the last key.
pub fn share(sentences: &[Sentence], hints: &[Hint], layout: &Layout) -> Foot {
    let mut hints = lay(hints, layout);
    let list = hints.iter().position(|hint| hint.keys == LIST);
    let right = list.map_or(layout.right(), |i| hints[i].x - 40.);
    if sentences.iter().any(|one| one.tone == Tone::Warning) {
        hints.retain(|hint| hint.keys == LIST);
        return Foot {
            written: foot::line(sentences, layout, (LEFT, right)),
            hints,
        };
    }
    let ends = hints.iter().filter(|hint| hint.keys != LIST);
    let left = ends.map(|hint| hint.end() + 60.).fold(LEFT, f32::max);
    let written = if right - left >= BESIDE {
        foot::line(sentences, layout, (left, right))
    } else {
        Vec::new()
    };
    Foot { written, hints }
}

/// The baseline of the foot.
pub fn base(layout: &Layout) -> f32 {
    layout.height() - BASE
}

/// With more keys than this, the list has two columns.
const COLUMN: usize = 11;

impl Sheet<'_> {
    pub fn hints(&self, f: &mut Canvas, hints: &[Placed]) {
        let base = base(&self.layout);
        for hint in hints {
            let mut x = hint.x;
            for (keys, pad) in groups(&hint.keys, hint.pad.as_deref()) {
                let mut end = self.hint_keys(f, (x, base), &keys, SIZE);
                if let Some(pad) = pad {
                    self.text(f, (end + GAP, base), &*pad, SIZE, look::HAND, Left);
                    end += GAP + pen::width(&pad, SIZE);
                }
                x = end + BETWEEN;
            }
            self.text(f, (hint.words(), base), &*hint.does, SIZE, muted(), Left);
        }
    }

    /// The list of all keys, in the place of the rows.
    pub fn help(&self, f: &mut Canvas) {
        let Fixed { grid, help, .. } = &self.p.fixed;
        let Some(help) = help else {
            return;
        };
        // Only the live view has rows, and the line of the clock is above them.
        let above = if grid.rows.is_empty() {
            grid.tuner.0 + grid.tuner.1
        } else {
            grid.top()
        };
        let top = above + 40.;
        let bottom = base(&self.layout) - 72.;
        // A short list has one column with more air.
        let (rows, most) = if help.len() <= COLUMN - 2 {
            (help.len(), 57.)
        } else {
            (help.len().div_ceil(2), 48.)
        };
        let pitch = ((bottom - top) / (rows.max(2) - 1) as f32).min(most);
        let column = (self.layout.right() - LEFT) / 2.;
        for (i, hint) in help.iter().enumerate() {
            let x = LEFT + (i / rows) as f32 * column;
            let base = top + (i % rows) as f32 * pitch;
            let size = SIZE.min(0.68 * pitch);
            let end = self.hint_keys(f, (x, base), &hint.keys, size);
            let x = (x + 220.).max(end + GAP);
            self.text(f, (x, base), &*hint.does, size + 2., muted(), Left);
            if let Some(pad) = &hint.pad {
                let x = x + pen::width(&hint.does, size + 2.) + 2. * GAP;
                // A key can have many pads, and the next column begins beside it.
                let room = LEFT + (i / rows + 1) as f32 * column - GAP - x;
                let size = (size + 2.) * (room / pen::width(pad, size + 2.)).clamp(0.5, 1.);
                self.text(f, (x, base), &**pad, size, text(), Left);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::contract;
    use iced_winit::core::Size;

    fn hints(example: &str) -> Vec<Hint> {
        contract::read(example).unwrap().page.unwrap().foot
    }

    /// The examples of all pages, by name.
    fn examples() -> Vec<(String, contract::Line)> {
        let directory = concat!(env!("CARGO_MANIFEST_DIR"), "/testdata");
        let files = std::fs::read_dir(directory).unwrap();
        let paths = files.map(|file| file.unwrap().path());
        let read = |path: std::path::PathBuf| {
            let name = path.file_stem()?.to_str()?.to_owned();
            let line = contract::read(&std::fs::read_to_string(path).unwrap()).unwrap();
            name.starts_with("page-").then_some((name, line))
        };
        paths.filter_map(read).collect()
    }

    #[test]
    fn every_hint_of_the_examples_has_its_place_and_room() {
        liken_iced::font::load();
        let layout = Layout::new(Size::new(1920., 1080.));
        for (name, line) in examples() {
            let page = line.page.unwrap();
            let placed = lay(&page.foot, &layout);
            assert_eq!(placed.len(), page.foot.len(), "{name}");
            for [one, next] in placed.array_windows() {
                assert!(one.end() + 20. < next.x, "{name}: {one:?} {next:?}");
            }
            let whole = |one: &Placed| {
                let mut foot = page.foot.iter();
                foot.any(|hint| hint.does == one.does && hint.pad == one.pad)
            };
            assert!(placed.iter().all(whole), "{name}: {placed:?}");
        }
    }

    #[test]
    fn a_pad_follows_the_key_that_it_does() {
        for (keys, pad, want) in [
            ("j", Some("pad 8"), &[("j", Some("pad 8"))][..]),
            ("j", None, &[("j", None)]),
            ("[ ]", None, &[("[ ]", None)]),
            ("[ ]", Some("] pad 4"), &[("[", None), ("]", Some("pad 4"))]),
            ("[ ]", Some("[ pad 3"), &[("[", Some("pad 3")), ("]", None)]),
            (
                "← →",
                Some("← pad 1, → note 41 or 42"),
                &[("←", Some("pad 1")), ("→", Some("note 41 or 42"))],
            ),
            ("← →", Some("pads 1, 2"), &[("← →", Some("pads 1, 2"))]),
        ] {
            let got = groups(keys, pad);
            let got: Vec<_> = got
                .iter()
                .map(|(keys, pad)| (&**keys, pad.as_deref()))
                .collect();
            assert_eq!(got, want, "{keys} {pad:?}");
        }
    }

    /// The hint of a new take says which layer it is for, and a second layer of an
    /// input has a number after its name.
    #[test]
    fn a_new_take_has_the_whole_name_of_its_layer() {
        liken_iced::font::load();
        let layout = Layout::new(Size::new(1920., 1080.));
        let song = hints(include_str!("../../testdata/page-song-layer-lit.json"));
        for name in [
            "backing-vocal",
            "backing-vocal 2",
            "エレキギター",
            "エレキギター 2",
        ] {
            let mut song = song.clone();
            let take = song.iter_mut().find(|hint| hint.keys == "backspace");
            let does = format!("new take: {name}");
            take.unwrap().does.clone_from(&does);
            // The test has no Japanese font. A character of one is as wide as its size.
            let wide = name.chars().filter(|c| !c.is_ascii()).count();
            let ascii: String = does.chars().filter(char::is_ascii).collect();
            let width = pen::width(&ascii, SIZE) + wide as f32 * SIZE;

            let placed = lay(&song, &layout);
            let i = placed.iter().position(|hint| hint.keys == "backspace");
            let [take, next] = &placed[i.unwrap()..][..2] else {
                panic!("{placed:?}");
            };
            let end = take.x + caps::width("backspace", SIZE) + GAP + width;
            assert!(end + 24. <= next.x, "{name} ends at {end} of {}", next.x);
            if wide == 0 {
                assert_eq!(take.does, does);
            }
        }
    }

    /// The keys keep their places when a page is narrow, and lose their words.
    #[test]
    fn hints_never_overlap_on_a_narrow_page() {
        liken_iced::font::load();
        let layout = Layout::new(Size::new(800., 1280.));
        for (name, line) in examples() {
            let placed = lay(&line.page.unwrap().foot, &layout);
            for [one, next] in placed.array_windows() {
                assert!(one.end() < next.x, "{name}: {one:?} {next:?}");
            }
        }
    }

    #[test]
    fn a_fault_takes_the_place_of_the_hints_and_other_words_follow_them() {
        liken_iced::font::load();
        let layout = Layout::new(Size::new(1920., 1080.));
        let main = hints(include_str!("../../testdata/page-main-ready.json"));
        let song = hints(include_str!("../../testdata/page-song-listening.json"));
        let say = |tone, text: &str| Sentence {
            text: text.into(),
            tone,
        };
        let warning = say(Tone::Warning, "The mixer is off");
        let last = say(Tone::Quiet, "Last session saved: 2031-04-05T19-20-evening");
        for (sentences, hints, shown, written) in [
            (vec![], &main, 4, 0),
            (vec![warning.clone()], &main, 1, 1),
            (vec![warning, last.clone()], &main, 1, 2),
            (vec![last.clone()], &main, 4, 1),
            (vec![last], &song, 6, 0),
        ] {
            let foot = share(&sentences, hints, &layout);
            assert_eq!((foot.hints.len(), foot.written.len()), (shown, written));
            let list = foot.hints.last().unwrap();
            assert_eq!(list.keys, LIST);
            for one in &foot.written {
                assert!(one.at.x + pen::width(&one.text, one.size) < list.x);
                let before = foot.hints.iter().filter(|hint| hint.x < one.at.x);
                assert!(before.into_iter().all(|hint| hint.end() < one.at.x));
            }
        }
    }
}
