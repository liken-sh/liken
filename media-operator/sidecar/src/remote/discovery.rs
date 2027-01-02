//! What a `Remote` in discovery mode writes for each event: the entry of a `Keymap` that
//! binds it, ready to paste, or why no entry can. So a person can map a controller that
//! nobody knows yet.

use evdev::{Kind, Record};

use super::names;

const KEY: &str = "    key: <a KEY_* name, or none>";

/// The lines of an event that a `Keymap` can bind. The entry goes under `spec.buttons` or
/// `spec.axes`.
pub fn lines(node: &str, event: &Record) -> Vec<String> {
    if event.kind == Kind::Axes.number() {
        hat(node, event)
    } else {
        button(node, event)
    }
}

/// Only a press has an entry. The other lines say so, so many repeats don't look like a
/// fault.
fn button(node: &str, event: &Record) -> Vec<String> {
    let Record { code, value, .. } = *event;
    let name = names::key(code);
    let word = match value {
        0 => "release ",
        1 => "press ",
        2 => "repeat ",
        _ => "",
    };
    let control = names::with_number(name, code);
    let line = format!("{node} EV_KEY (1) {control} {word}({value})");
    match (name, value) {
        (None, _) => vec![format!(
            "{line}: the kernel gives this code no name, so a Keymap cannot bind it"
        )],
        (Some(name), 1) => vec![
            line,
            format!("  - press: {name}   # code {code}"),
            KEY.to_string(),
        ],
        _ => vec![format!("{line}: a Keymap binds the press alone")],
    }
}

fn hat(node: &str, event: &Record) -> Vec<String> {
    let Record { code, value, .. } = *event;
    let name = names::hat(code);
    let control = names::with_number(name, code);
    let line = format!("{node} EV_ABS (3) {control} {value}");
    if value == 0 {
        return vec![format!(
            "{line}: a Keymap binds -1 and 1, not the return to the middle"
        )];
    }
    vec![
        line,
        format!("  - axis: {}   # code {code}", name.unwrap_or_default()),
        format!("    value: {value}"),
        KEY.to_string(),
    ]
}
