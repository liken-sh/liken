//! The names in `spec.tuner.inputs` and `spec.chords.inputs`. One rule finds the channels of a
//! name. What an input is makes no difference.

use recording::{Object, Recorder, Studio};

use crate::studio::{WiredChannel, Wiring, select};

const TUNER_INPUTS: &str = "spec.tuner.inputs";

/// A name of the Studio with its channels. An instrument without returns has none.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct NamedInput {
    pub name: String,
    pub channels: Vec<WiredChannel>,
}

/// The inputs in the order of their names, and the names that the Studio doesn't have.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct NamedInputs {
    pub found: Vec<NamedInput>,
    pub unknown: Vec<String>,
    /// Why no program can hear all of them, because it hears one interface.
    pub fault: Option<String>,
}

/// Finds the channels of some names. The error is a fault of the Studio.
pub fn inputs_named(from: &Studio, names: &[String]) -> Result<NamedInputs, String> {
    let wiring = Wiring::resolve(&from.spec).map_err(|fault| fault.to_string())?;
    let mut inputs = NamedInputs::default();
    let mut channels = Vec::new();
    for name in names {
        match input_named(from, &wiring, name) {
            Some(input) => {
                channels.extend(input.channels.iter().cloned());
                inputs.found.push(input);
            }
            None => inputs.unknown.push(name.clone()),
        }
    }
    inputs.fault = on_one_interface(&channels).err();
    Ok(inputs)
}

/// Looks for a channel or a group, then for an instrument, and then for a backing track.
fn input_named(from: &Studio, wiring: &Wiring, name: &str) -> Option<NamedInput> {
    // A name inside the Studio that is wrong is a fault of the Studio, whose condition says it.
    let of = |names: &[String]| {
        let known = |each: &&String| wiring.select(&[(*each).clone()], &[]).is_ok();
        let names: Vec<String> = names.iter().filter(known).cloned().collect();
        let channels = if names.is_empty() {
            Vec::new()
        } else {
            wiring.select(&names, &[]).unwrap_or_default()
        };
        NamedInput {
            name: name.into(),
            channels,
        }
    };
    let input = of(&[name.into()]);
    if !input.channels.is_empty() {
        return Some(input);
    }
    let mut instruments = from.spec.instruments.iter();
    if let Some(found) = instruments.find(|each| each.name == name) {
        return Some(of(&found.returns));
    }
    let mut tracks = from.spec.backing_tracks.iter();
    tracks
        .find(|each| each.name == name)
        .map(|found| of(&found.channels))
}

fn on_one_interface(channels: &[WiredChannel]) -> Result<(), String> {
    let Some(first) = channels.first() else {
        return Ok(());
    };
    match channels.iter().find(|each| each.source != first.source) {
        None => Ok(()),
        Some(other) => Err(format!(
            "{} is on {} and {} is on {}, and one program hears one interface",
            first.name, first.source, other.name, other.source
        )),
    }
}

/// What the page says about names that the Studio doesn't have.
fn unknown_inputs(field: &str, from: &Studio, names: &[String]) -> String {
    format!(
        "{field} names {}, and the Studio {} has no channel, group, instrument, or backing track with that name. Correct {field} in the Recorder, or add the name to the Studio",
        names.join(" and "),
        from.metadata().name
    )
}

/// Returns the channels that a tuner hears, and what is wrong with a name in its inputs.
/// Without inputs, these are the channels of a session. The error is for a Recorder or a
/// Studio that no session can start with.
pub fn tuned_channels(
    from: &Studio,
    recorder: &Recorder,
) -> Result<(Vec<WiredChannel>, Option<String>), String> {
    let channels = &recorder.spec.channels;
    let recorded = select(&from.spec, &channels.include, &channels.exclude)
        .map_err(|fault| fault.to_string())?;
    on_one_interface(&recorded)?;
    let names = recorder.spec.tuner.as_ref().map(|tuner| &tuner.inputs);
    let Some(names) = names.filter(|names| !names.is_empty()) else {
        return Ok((recorded, None));
    };
    let inputs = inputs_named(from, names)?;
    if let Some(fault) = inputs.fault {
        return Err(fault);
    }
    let mut wrong =
        (!inputs.unknown.is_empty()).then(|| unknown_inputs(TUNER_INPUTS, from, &inputs.unknown));
    let mut tuned: Vec<WiredChannel> = Vec::new();
    for input in inputs.found {
        if input.channels.is_empty() && wrong.is_none() {
            wrong = Some(format!(
                "The tuner has nothing to hear of {}, because that instrument has no returns in the Studio {}. Take it out of {TUNER_INPUTS}, or add its returns",
                input.name,
                from.metadata().name
            ));
        }
        for each in input.channels {
            if tuned.contains(&each) {
                continue;
            }
            if recorded.contains(&each) {
                tuned.push(each);
            } else if wrong.is_none() {
                wrong = Some(format!(
                    "{TUNER_INPUTS} has {}, and spec.channels leaves it out, so the screen has no row for it. Take it out of {TUNER_INPUTS}, or record it",
                    each.name
                ));
            }
        }
    }
    Ok((tuned, wrong))
}
