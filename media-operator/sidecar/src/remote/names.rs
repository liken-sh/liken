//! The kernel's names of the codes, as a person writes them in a `Keymap`.

use evdev::{Codes, Kind};

use super::key_names::KEY_NAMES;

/// The axes that a `Keymap` can name. A stick is none of them, because a key cannot say
/// how far somebody pushes it.
pub const HATS: [(u16, &str); 2] = [(0x10, "ABS_HAT0X"), (0x11, "ABS_HAT0Y")];

pub fn key(code: u16) -> Option<&'static str> {
    let at = KEY_NAMES.binary_search_by_key(&code, |&(code, _)| code);
    at.ok().map(|at| KEY_NAMES[at].1)
}

pub fn hat(code: u16) -> Option<&'static str> {
    let hat = HATS.iter().find(|&&(hat, _)| hat == code);
    hat.map(|&(_, name)| name)
}

/// The name and the number of a code, or only the number when it has no name.
pub fn with_number(name: Option<&str>, code: u16) -> String {
    match name {
        Some(name) => format!("{name} ({code})"),
        None => code.to_string(),
    }
}

/// Whether a `Keymap` can bind an event.
pub fn can_bind(kind: u16, code: u16) -> bool {
    kind == Kind::Keys.number() || (kind == Kind::Axes.number() && hat(code).is_some())
}

/// The masks of a node that let through what `can_bind` takes, and nothing else. The
/// motion sensors of a gamepad report all the time, also when it lies still, and reading
/// that wakes the machine for nothing.
pub fn masks() -> [(Kind, Codes); 2] {
    let types = [Kind::Keys.number(), Kind::Axes.number()];
    let hats = HATS.map(|(code, _)| code);
    [
        (Kind::Types, types.into_iter().collect()),
        (Kind::Axes, hats.into_iter().collect()),
    ]
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_code_has_the_first_name_of_the_header() {
        let names = [0, 0x130, 0x131, 0x2fe, 0x2ff].map(key);
        let want = [
            Some("KEY_RESERVED"),
            Some("BTN_SOUTH"),
            Some("BTN_EAST"),
            None,
            None,
        ];
        assert_eq!(names, want);
        assert!(KEY_NAMES.is_sorted_by_key(|&(code, _)| code));
    }

    /// The kernel sends no less than the program uses, and no more.
    #[test]
    fn the_masks_let_through_what_a_keymap_can_bind() {
        let [(_, types), (_, hats)] = masks();
        for kind in 0..32 {
            for code in 0..64 {
                let is_axis = kind == Kind::Axes.number();
                let sent = types.has(kind) && (!is_axis || hats.has(code));
                assert_eq!(sent, can_bind(kind, code), "type {kind}, code {code}");
            }
        }
    }
}
