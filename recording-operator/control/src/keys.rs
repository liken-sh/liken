//! The keys by their codes. A code is a place on the keyboard and not a letter: a keyboard
//! with another layout sends the code that a US keyboard has at that place.

use crate::time::Time;

pub const SPACE_BAR: u16 = 57;
pub const LEFT_SHIFT: u16 = 42;
pub const RIGHT_SHIFT: u16 = 54;
pub const BACKSPACE: u16 = 14;
pub const ENTER: u16 = 28;
pub const ESC: u16 = 1;
pub const LEFT: u16 = 105;
pub const RIGHT: u16 = 106;
pub const COMMA: u16 = 51;
pub const J: u16 = 36;
pub const N: u16 = 49;

/// The code of the key 1. The other digits follow it, and 0 is the last.
pub const FIRST_DIGIT: u16 = 2;

/// The code of each letter.
pub const LETTERS: [(char, u16); 26] = [
    ('a', 30),
    ('b', 48),
    ('c', 46),
    ('d', 32),
    ('e', 18),
    ('f', 33),
    ('g', 34),
    ('h', 35),
    ('i', 23),
    ('j', 36),
    ('k', 37),
    ('l', 38),
    ('m', 50),
    ('n', 49),
    ('o', 24),
    ('p', 25),
    ('q', 16),
    ('r', 19),
    ('s', 31),
    ('t', 20),
    ('u', 22),
    ('v', 47),
    ('w', 17),
    ('x', 45),
    ('y', 21),
    ('z', 44),
];

/// The name of each key that a page can use. The digits 1 to 0 are one name, because they
/// all do the same to another row.
pub const NAMES: [(u16, &str); 39] = [
    (ESC, "esc"),
    (2, "digit"),
    (3, "digit"),
    (4, "digit"),
    (5, "digit"),
    (6, "digit"),
    (7, "digit"),
    (8, "digit"),
    (9, "digit"),
    (10, "digit"),
    (11, "digit"),
    (12, "-"),
    (13, "="),
    (BACKSPACE, "backspace"),
    (19, "r"),
    (20, "t"),
    (23, "i"),
    (26, "["),
    (27, "]"),
    (ENTER, "enter"),
    (31, "s"),
    (33, "f"),
    (34, "g"),
    (J, "j"),
    (37, "k"),
    (38, "l"),
    (45, "x"),
    (46, "c"),
    (48, "b"),
    (49, "n"),
    (50, "m"),
    (53, "/"),
    (SPACE_BAR, "space"),
    (102, "home"),
    (103, "up"),
    (LEFT, "left"),
    (RIGHT, "right"),
    (108, "down"),
    (111, "delete"),
];

/// The keys of a page that go on while somebody holds them. In an open field, only
/// backspace does. On every other page it is a key of a take, which has to stay one press.
pub const REPEATING: [u16; 6] = [12, 13, 103, LEFT, RIGHT, 108];

/// The name of a key, and nothing for one that no page uses.
pub fn name_of(code: u16) -> &'static str {
    NAMES
        .iter()
        .find(|(known, _)| *known == code)
        .map_or("", |(_, name)| name)
}

/// What each key types on a US keyboard, without shift and with it.
const TYPED: [(u16, &str, &str); 5] = [
    (2, "1234567890-=", "!@#$%^&*()_+"),
    (16, "qwertyuiop[]", "QWERTYUIOP{}"),
    (30, "asdfghjkl;'`", "ASDFGHJKL:\"~"),
    (43, "\\zxcvbnm,./", "|ZXCVBNM<>?"),
    (SPACE_BAR, " ", " "),
];

/// The keys that the kernel sends while a field is open. The space bar and the shift keys
/// always come too.
pub fn that_type() -> Vec<u16> {
    let mut codes = vec![BACKSPACE, ENTER, ESC];
    for (first, plain, _) in TYPED {
        codes.extend(
            (first..)
                .take(plain.len())
                .filter(|code| *code != SPACE_BAR),
        );
    }
    codes.sort_unstable();
    codes
}

/// The field that a key opens on the page that is open: the one of a name, or a bar of a loop.
/// The queue of the keys opens its page before the loop of control does.
pub struct NextField {
    /// The keys that open it.
    pub by: &'static [u16],
    pub page: String,
    /// The keys that do something in it.
    pub keys: Vec<u16>,
}

/// A key that somebody pressed, or a pad that does the same.
#[derive(Clone, Debug, Default, PartialEq)]
#[cfg_attr(test, derive(serde::Deserialize), serde(default))]
pub struct KeyPress {
    pub code: u16,
    pub shift: bool,
    /// The kernel repeats a key that somebody holds.
    pub repeat: bool,
    /// The page that was open.
    pub page: String,
    pub pad: bool,
    /// When somebody hit the pad. Only a pad has it.
    pub at: Time,
}

impl KeyPress {
    /// When somebody pressed it. A pad can come a little later than that.
    pub fn when(&self, now: Time) -> Time {
        if self.pad { self.at } else { now }
    }

    /// The row that a digit stands for, from 0. With shift, the digits go on at the eleventh.
    pub fn row(&self) -> usize {
        usize::from(self.code.saturating_sub(FIRST_DIGIT)) + if self.shift { 10 } else { 0 }
    }

    pub fn letter(&self) -> Option<char> {
        TYPED.iter().find_map(|(first, plain, shifted)| {
            let at = usize::from(self.code.checked_sub(*first)?);
            (if self.shift { shifted } else { plain }).chars().nth(at)
        })
    }
}

#[cfg(test)]
mod tests {
    use std::collections::BTreeSet;

    use recording::Pads;
    use serde_yaml_ng::Value;

    use super::*;
    use crate::recorder::mapped;

    /// The API server has to take the name of each key that a page has, for a pad.
    #[test]
    fn a_pad_can_have_every_key_of_a_page() {
        let crd = include_str!("../../deploy/recorders-crd.yaml");
        let crd: Value = serde_yaml_ng::from_str(crd).unwrap();
        let spec = &crd["spec"]["versions"][0]["schema"]["openAPIV3Schema"]["properties"]["spec"];
        let key = &spec["properties"]["pads"]["properties"]["keys"]["items"]["properties"]["key"];
        let accepted = key["enum"].as_sequence().unwrap();
        let accepted: BTreeSet<_> = accepted.iter().map(|name| name.as_str().unwrap()).collect();
        let known = NAMES.iter().map(|(_, name)| *name);
        assert_eq!(accepted, known.filter(|name| *name != "digit").collect());

        for pad in mapped(&Pads::default()) {
            assert!(accepted.contains(&*pad.key), "{}", pad.key);
            assert_eq!(pad.label, (pad.note - 35).to_string());
        }
    }

    /// The page names a pad by the number that is printed on it.
    #[test]
    fn the_usual_pads_have_their_numbers() {
        let pads = mapped(&Pads::default());
        assert!(!pads.is_empty());
        for pad in pads {
            assert_eq!(pad.label, (pad.note - 35).to_string());
        }
    }
}
