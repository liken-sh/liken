//! Objects with every field of their CRDs, on their way through the types.

mod schema;

use std::fmt::Debug;
use std::{env, fs};

use recording::{
    MidiClock, Mixer, Object, Recorder, Recording, Sequencer, Song, Studio, Synthesizer,
};
use serde_json::{Value, json};

use schema::{Maker, schema_of};

const RECORDINGS: &str = "recording-operator/deploy/recordings-crd.yaml";
const RECORDERS: &str = "recording-operator/deploy/recorders-crd.yaml";
const SONGS: &str = "recording-operator/deploy/songs-crd.yaml";
const STUDIOS: &str = "studio-operator/deploy/studios-crd.yaml";
const MIXERS: &str = "studio-operator/deploy/mixers-crd.yaml";
const CLOCKS: &str = "midi-operator/deploy/midiclocks-crd.yaml";
const SEQUENCERS: &str = "midi-operator/deploy/sequencers-crd.yaml";
const SYNTHESIZERS: &str = "midi-operator/deploy/synthesizers-crd.yaml";

/// Runs a check for each kind, with its CRD.
macro_rules! for_each_kind {
    ($check:ident: $($name:ident $kind:ident $crd:ident,)+) => {
        mod $check {
            $(#[test] fn $name() { super::$check::<super::$kind>(super::$crd); })+
        }
    };
}

fn full<T: Object>(crd: &str, maker: &mut Maker) -> Value {
    maker.object(T::KIND, &T::api_version(), &schema_of(crd))
}

fn through<T: Object>(object: &Value) -> Value {
    let read: T = serde_json::from_value(object.clone()).unwrap();
    serde_json::to_value(read).unwrap()
}

fn keeps_every_field<T: Object>(crd: &str) {
    let object = full::<T>(crd, &mut Maker::default());
    assert_eq!(through::<T>(&object), object);
}
for_each_kind! { keeps_every_field:
    recording Recording RECORDINGS,
    recorder Recorder RECORDERS,
    song Song SONGS,
    studio Studio STUDIOS,
    mixer Mixer MIXERS,
    midi_clock MidiClock CLOCKS,
    sequencer Sequencer SEQUENCERS,
    synthesizer Synthesizer SYNTHESIZERS,
}

/// A CRD that is newer than the program can have another field in every object.
fn keeps_what_it_does_not_know<T: Object>(crd: &str) {
    let later = json!({"text": "kept", "list": [1, 2.5, null, true]});
    let mut maker = Maker {
        extra: Some(("fieldOfALaterVersion".into(), later)),
        ..Maker::default()
    };
    let mut object = full::<T>(crd, &mut maker);
    object["metadata"]["labels"] = json!({"example.org/label": "kept"});
    assert_eq!(through::<T>(&object), object);
    let read: T = serde_json::from_value(object.clone()).unwrap();
    assert_eq!(read.metadata().name, object["metadata"]["name"]);
}
for_each_kind! { keeps_what_it_does_not_know:
    recording Recording RECORDINGS,
    recorder Recorder RECORDERS,
    song Song SONGS,
    studio Studio STUDIOS,
    mixer Mixer MIXERS,
    midi_clock MidiClock CLOCKS,
    sequencer Sequencer SEQUENCERS,
    synthesizer Synthesizer SYNTHESIZERS,
}

/// A field with a wrong name in a type would go through it as an unknown one. The kinds of
/// midi-operator aren't here, because their types have only what the programs read.
fn knows_every_field<T: Object + Debug>(crd: &str) {
    let object = full::<T>(crd, &mut Maker::default());
    let read: T = serde_json::from_value(object).unwrap();
    let text = format!("{read:?}");
    let unknown: Vec<&str> = text
        .split("other: {")
        .skip(1)
        .filter(|rest| !rest.starts_with('}'))
        .collect();
    let unknown: Vec<&str> = unknown
        .iter()
        .map(|rest| &rest[..rest.len().min(80)])
        .collect();
    assert!(
        unknown.is_empty(),
        "the types of {} don't have {unknown:#?}",
        T::KIND
    );
}
for_each_kind! { knows_every_field:
    recording Recording RECORDINGS,
    recorder Recorder RECORDERS,
    song Song SONGS,
    studio Studio STUDIOS,
    mixer Mixer MIXERS,
}

/// The tests of the Go types read the same files (../objects_test.go). When a CRD has a
/// new field, `make examples` writes them again.
fn has_its_example<T: Object>(crd: &str) {
    let path = format!(
        "{}/testdata/objects/{}.json",
        env!("CARGO_MANIFEST_DIR"),
        T::KIND
    );
    let object = full::<T>(crd, &mut Maker::default());
    if env::var_os("WRITE_EXAMPLES").is_some() {
        fs::write(&path, format!("{object:#}\n")).unwrap();
    }
    let example: Value = serde_json::from_str(&fs::read_to_string(&path).unwrap()).unwrap();
    assert_eq!(
        example, object,
        "{path} is out of date, so run `make examples`"
    );
}
for_each_kind! { has_its_example:
    recording Recording RECORDINGS,
    recorder Recorder RECORDERS,
    song Song SONGS,
    studio Studio STUDIOS,
    mixer Mixer MIXERS,
}

#[test]
fn the_fields_of_midi_operator_have_their_names() {
    let clock: MidiClock = read(CLOCKS);
    assert!(clock.sent_by_itself() && clock.status.running);
    assert!(!clock.status.node.is_empty() && clock.status.conditions.len() == 2);

    let sequencer: Sequencer = read(SEQUENCERS);
    let (spec, status) = (&sequencer.spec, &sequencer.status);
    let texts = [
        &spec.clock,
        &spec.plays.synthesizer,
        &spec.plays.selector,
        &spec.pattern,
        &status.node,
        &status.port,
    ];
    assert!(texts.iter().all(|text| !text.is_empty()), "{texts:?}");
    assert!(spec.muted && spec.plays.channel > 0 && spec.hears.len() == 2 && spec.files.is_some());
    let pattern = &status.patterns[1];
    assert!(
        !pattern.name.is_empty()
            && !pattern.style.is_empty()
            && pattern.beats > 0
            && pattern.unit > 0
    );

    let synthesizer: Synthesizer = read(SYNTHESIZERS);
    let selection = synthesizer.status.selection.unwrap();
    assert!(
        !selection.group.is_empty()
            && !selection.name.is_empty()
            && selection.number > 0
            && selection.channel > 0
    );
    let part = &synthesizer.status.parts[1];
    assert!(
        part.patch.is_some()
            && part.rhythm_set.is_some()
            && part.level.is_some()
            && part.pan.is_some()
    );
    assert!(part.number > 0 && part.channel > 0);
}

fn read<T: Object>(crd: &str) -> T {
    serde_json::from_value(full::<T>(crd, &mut Maker::default())).unwrap()
}
