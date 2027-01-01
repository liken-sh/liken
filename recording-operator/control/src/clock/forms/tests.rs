use std::sync::Arc;

use recording::{Clock, Recorder, Sequencer};
use serde_json::{Value, json};

use crate::decoding::without_nulls;
use crate::effects::Effect;
use crate::facts::Facts;
use crate::keys::KeyPress;
use crate::pages::Pages;

/// `\`.
const BACKSLASH: u16 = 43;

/// The forms of the programs of this room. Their numbers aren't in the order of the list.
fn forms() -> Value {
    json!([
        {"name": "signpost", "number": 2, "beats": 0, "unit": 0, "defaultFor": ["rock"]},
        {"name": "plain", "number": 1, "beats": 0, "unit": 0},
        {"name": "waltz-eight", "number": 3, "beats": 3, "unit": 4},
        {"name": "long-build", "number": 4, "beats": 4, "unit": 4},
    ])
}

/// A `Sequencer` whose pattern has `signpost` as its usual form.
fn sequencer(name: &str, channel: u8, changes: &Value) -> Sequencer {
    let mut fields = json!({
        "metadata": {"name": name, "namespace": "music", "uid": name},
        "spec": {
            "clock": "desk", "pattern": "straight-eighths",
            "plays": {"synthesizer": "sound-module", "channel": channel},
        },
        "status": {
            "conditions": [{"type": "Ready", "status": "True", "reason": "Playing"}],
            "patterns": [
                {"name": "straight-eighths", "style": "rock", "program": 1, "beats": 4, "unit": 4},
            ],
            "forms": forms(),
        },
    });
    for (path, value) in changes.as_object().unwrap() {
        let (parent, field) = path.rsplit_once('/').unwrap();
        fields.pointer_mut(parent).unwrap()[field] = value.clone();
    }
    serde_json::from_value(fields).unwrap()
}

/// A room whose drums and bass follow a clock in 4/4.
struct Room {
    pages: Pages,
    f: Facts,
}

impl Room {
    fn new(drums: &Value, bass: &Value) -> Self {
        let mut f = Facts {
            recorder: Some(Arc::new(Recorder::default())),
            ..Facts::default()
        };
        f.clock.ready.status = "True".into();
        let clock = json!({"name": "desk", "beatsPerMinute": 100, "beats": 4, "unit": 4});
        f.clock.wanted = Some(serde_json::from_value::<Clock>(clock).unwrap());
        let band = [sequencer("bass", 2, bass), sequencer("drums", 10, drums)];
        f.clock.sequencers = band.map(Arc::new).into();
        Self {
            pages: Pages::default(),
            f,
        }
    }

    /// What a press writes: the name of each `Sequencer`, and its form. The page shows it before
    /// the API server answers.
    fn press(&mut self, shift: bool) -> Vec<(String, Value)> {
        let press = KeyPress {
            code: BACKSLASH,
            shift,
            page: self.pages.id(),
            ..KeyPress::default()
        };
        let mut written = Vec::new();
        for effect in self.pages.press(&self.f, &press) {
            let Effect::WriteSequencer { name, fields, .. } = effect else {
                continue;
            };
            let all = &mut self.f.clock.sequencers;
            let of = all.iter_mut().find(|each| each.metadata.name == name);
            let of = Arc::make_mut(of.unwrap());
            let mut spec = serde_json::to_value(&of.spec).unwrap();
            spec["form"] = fields["form"].clone();
            without_nulls(&mut spec);
            of.spec = serde_json::from_value(spec).unwrap();
            written.push((name, fields["form"].clone()));
        }
        written.sort_by(|one, next| one.0.cmp(&next.0));
        written
    }

    fn shown(&mut self) -> Vec<String> {
        let page = self.pages.draw(&self.f).0.unwrap();
        let rows = page.rows.into_iter();
        rows.map(|row| row.form.unwrap_or_default()).collect()
    }

    fn offers_the_key(&mut self) -> bool {
        let page = self.pages.draw(&self.f).0.unwrap();
        page.foot.iter().any(|hint| hint.keys == "\\")
    }
}

fn both(form: Value) -> Vec<(String, Value)> {
    vec![("bass".into(), form.clone()), ("drums".into(), form)]
}

/// The forms go around by their numbers, without the one in 3/4. Where the pattern would bring the
/// next one itself, the key takes the choice away.
#[test]
fn the_drums_and_the_bass_go_around_the_forms_together() {
    let mut room = Room::new(&json!({}), &json!({}));
    assert_eq!(room.shown(), ["signpost", "signpost"]);
    for (shift, writes, shown) in [
        (false, json!("long-build"), "long build"),
        (false, json!("plain"), "plain"),
        (false, Value::Null, "signpost"),
        (true, json!("plain"), "plain"),
        (true, json!("long-build"), "long build"),
        (true, Value::Null, "signpost"),
    ] {
        assert_eq!(room.press(shift), both(writes), "{shown}");
        assert_eq!(room.shown(), [shown, shown]);
    }
}

#[test]
fn a_form_that_somebody_chose_for_one_program_stays() {
    let mut room = Room::new(&json!({}), &json!({"/spec/form": "plain"}));
    let drums = |form| vec![("drums".to_owned(), json!(form))];
    assert_eq!(room.press(false), drums("long-build"));
    assert_eq!(room.shown(), ["plain", "long build"]);
}

/// The arrows select a row, and then the key is for that one.
#[test]
fn the_selected_program_changes_alone() {
    let mut room = Room::new(&json!({}), &json!({}));
    room.pages.sequencer = "bass".into();
    assert_eq!(
        room.press(false),
        [("bass".to_owned(), json!("long-build"))]
    );
    assert_eq!(room.shown(), ["long build", "signpost"]);
}

/// These rows look as usual after the key, because the program plays all the same.
#[test]
fn a_program_that_is_behind_or_muted_changes_too() {
    let not_ready = |reason: &str| json!([{"type": "Ready", "status": "False", "reason": reason}]);
    for (why, drums) in [
        ("muted", json!({"/spec/muted": true})),
        (
            "an unknown form",
            json!({"/spec/form": "gone", "/status/conditions": not_ready("FormNotFound")}),
        ),
        (
            "without a style",
            json!({"/status/patterns/0/form": "signpost"}),
        ),
    ] {
        let mut room = Room::new(&drums, &json!({}));
        assert_eq!(room.shown(), ["signpost", "signpost"], "{why}");
        assert_eq!(room.press(false), both(json!("long-build")), "{why}");
    }
}

/// A program plays another form while the clock is in the wrong meter for the chosen one.
#[test]
fn a_form_in_another_meter_is_plain() {
    let waltz = json!({"/spec/form": "waltz-eight"});
    let mut room = Room::new(&waltz, &waltz);
    assert_eq!(room.shown(), ["plain", "plain"]);
    assert_eq!(room.press(false), both(Value::Null));
}

#[test]
fn without_another_form_no_page_names_the_key() {
    for (why, of, offers) in [
        ("no forms", json!([]), false),
        ("one form", json!([{"name": "plain", "number": 1}]), false),
        ("its forms", forms(), true),
    ] {
        let forms = json!({"/status/forms": of});
        let mut room = Room::new(&forms, &forms);
        assert_eq!(room.offers_the_key(), offers, "{why}");
        assert_eq!(room.press(false).is_empty(), !offers, "{why}");
    }
}
