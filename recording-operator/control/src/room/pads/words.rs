//! The pads in the help of the page.

use recording::{PadKey, Recorder};

use crate::recorder::{OnScreen, mapped};

/// The keys that the help prints as signs.
fn key_of(shown: &str) -> String {
    match shown {
        "↑" => "up".into(),
        "↓" => "down".into(),
        "←" => "left".into(),
        "→" => "right".into(),
        "−" => "-".into(),
        _ => shown.to_lowercase(),
    }
}

/// Says which pads do what the keys of a line of the help do, such as pad 5, by the label that
/// is printed on it. A pad without a label is note 40. Two keys with one pad each are
/// pads 1, 2, and otherwise the text names the key, as in ← pad 1. A pad has no shift, so it
/// never does what such a key does.
pub fn pad_words(recorder: Option<&Recorder>, shown: &str) -> String {
    let Some(pads) = recorder.and_then(|recorder| recorder.spec.reads_pads()) else {
        return String::new();
    };
    let keys: Vec<_> = shown.split_whitespace().collect();
    if keys.contains(&"shift") {
        return String::new();
    }
    let pads = mapped(pads);
    let mut words = Vec::new();
    // The kind and the name of each pad that is the only one of its key.
    let mut single = Vec::new();
    for shown in &keys {
        let key = key_of(shown);
        let (labels, notes): (Vec<_>, Vec<_>) = pads
            .iter()
            .filter(|pad| pad.key == key)
            .map(name_of)
            .partition(|(kind, _)| *kind == "pad");
        let found: Vec<_> = [&labels, &notes]
            .into_iter()
            .filter(|pads| !pads.is_empty())
            .map(|pads| {
                let names: Vec<_> = pads.iter().map(|(_, name)| &**name).collect();
                format!("{} {}", pads[0].0, names.join(" or "))
            })
            .collect();
        if found.is_empty() {
            continue;
        }
        let text = found.join(" or ");
        words.push(if keys.len() > 1 {
            format!("{shown} {text}")
        } else {
            text
        });
        if labels.len() + notes.len() == 1 {
            single.extend(labels.into_iter().chain(notes));
        }
    }
    match &single[..] {
        [(kind, one), (other, two)] if keys.len() == 2 && kind == other => {
            format!("{kind}s {one}, {two}")
        }
        _ => words.join(", "),
    }
}

fn name_of(pad: &PadKey) -> (&'static str, String) {
    if pad.label.is_empty() {
        ("note", pad.note.to_string())
    } else {
        ("pad", pad.label.clone())
    }
}
