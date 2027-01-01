//! The pads beside the keys that a page shows. Somebody hits the pad that does the same.

use recording::Recorder;
use screen_contract::Page;

use super::{Pages, text};
use crate::facts::Facts;
use crate::recorder::{OnScreen, mapped};

/// The signs of keys in a hint, and what `spec.pads` calls them.
const SIGNS: [(&str, &str); 5] = [
    ("←", "left"),
    ("→", "right"),
    ("↑", "up"),
    ("↓", "down"),
    ("−", "-"),
];

/// The pads of the keys in a hint, such as pad 5. The number is the label that is printed on it.
/// A pad without a label is note 40. Two keys with one pad each are pads 1, 2, and otherwise the
/// text names the key, as in ← pad 1. A pad has no shift, so it never does what such a key does.
fn pad_words(recorder: Option<&Recorder>, shown: &str) -> String {
    let Some(pads) = recorder.and_then(|recorder| recorder.spec.reads_pads()) else {
        return String::new();
    };
    let keys: Vec<&str> = shown.split_whitespace().collect();
    if keys.contains(&"shift") {
        return String::new();
    }
    let pads = mapped(pads);
    let mut words = Vec::new();
    // The kind and the name of each key that has one pad.
    let mut singles: Vec<(&str, String)> = Vec::new();
    for shown in &keys {
        let sign = SIGNS
            .iter()
            .find(|(sign, _)| sign == shown)
            .map(|(_, key)| (*key).to_owned());
        let key = sign.unwrap_or_else(|| shown.to_lowercase());
        let of_key = pads.iter().filter(|pad| pad.key == key);
        let (labeled, plain): (Vec<_>, Vec<_>) = of_key.partition(|pad| !pad.label.is_empty());
        let labels: Vec<_> = labeled.iter().map(|pad| pad.label.clone()).collect();
        let notes: Vec<_> = plain.iter().map(|pad| pad.note.to_string()).collect();
        let found: Vec<_> = [("pad", &labels), ("note", &notes)]
            .into_iter()
            .filter(|(_, names)| !names.is_empty())
            .collect();
        if found.is_empty() {
            continue;
        }
        if let [(kind, names)] = &found[..]
            && let [name] = &names[..]
        {
            singles.push((kind, name.clone()));
        }
        let mut text = found
            .iter()
            .map(|(kind, names)| format!("{kind} {}", names.join(" or ")))
            .collect::<Vec<_>>()
            .join(" or ");
        if keys.len() > 1 {
            text = format!("{shown} {text}");
        }
        words.push(text);
    }
    match &singles[..] {
        [(kind, one), (other_kind, other)] if keys.len() == 2 && kind == other_kind => {
            format!("{kind}s {one}, {other}")
        }
        _ => words.join(", "),
    }
}

/// The pads beside a hint. The usual pads have backspace, which does the same as L on the live
/// view, and the page names only the L.
pub(super) fn pads_beside(recorder: Option<&Recorder>, keys: &str) -> Option<String> {
    let pads = text(pad_words(recorder, keys));
    let is_l = keys == "l";
    pads.or_else(|| text(pad_words(recorder, "backspace")).filter(|_| is_l))
}

impl Pages {
    /// Names the pad beside each hint and the space bar. There is none while no pad works.
    pub(super) fn show_pads(&self, f: &Facts, page: &mut Page) {
        if f.pads_lost {
            return;
        }
        let recorder = f.recorder.as_deref();
        page.pad = text(pad_words(recorder, "space"));
        for hint in &mut page.foot {
            if hint.keys == "enter" && self.chords.is_some() {
                // The pad opens the songs all the same.
                continue;
            }
            hint.pad = pads_beside(recorder, &hint.keys);
        }
    }
}
