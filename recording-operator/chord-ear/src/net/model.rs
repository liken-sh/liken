//! The two files of a net: `model.json`, which says how to run the weights, and the weights. They
//! come from outside, so nothing in them is trusted.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};
use serde_json::Value;

use super::convolution::Convolution;
use super::memory::{Matrix, Memory};
use super::tensors::Tensors;
use super::{FEW_ANSWERS, LAYERS, MOST_ANSWERS, RATE};

/// The files can't be larger than this. The weights of a net of the largest size are 2 MB.
const MOST_DESCRIPTION: u64 = 64 << 10;
const MOST_WEIGHTS: u64 = 8 << 20;

/// The name of the file that names the weights.
pub const DESCRIPTION_FILE: &str = "model.json";

/// The format that the weights have.
pub const FORMAT: &str = "safetensors";

/// The layers, and how the sound gets to them. A net with other layers is another kind.
pub const KIND: &str = "chords-cqt-1";

/// Each layer measures its planes against what they were in the last seconds.
pub const NORM_LAYERS: &str = "layers";

/// Only the frames that come in are measured like that, and the weights have the rest in them.
pub const NORM_INPUT: &str = "input";

/// Far more than a sensible one.
const MOST_MIX: f64 = 10.0;

/// The names of the convolutions in a file.
const LAYER_NAMES: [&str; LAYERS] = [
    "conv1a", "conv1b", "conv1c", "conv2a", "conv2b", "conv2c", "conv3a", "conv3b", "conv4a",
    "conv4b",
];

// The sizes of the layers. A file can have smaller ones, but none that costs more time.
const MOST_PLANES: [usize; LAYERS] = [16, 16, 16, 32, 32, 32, 64, 64, 80, 80];
const MOST_CELLS: usize = 96;

/// How many bins each plane of the last layer has.
const LAST_BINS: usize = 3;

/// A net that was checked.
pub struct Model {
    /// What the description calls it.
    pub name: String,

    /// How many samples lie between two frames.
    pub(super) hop: usize,
    /// Whether the layers have norms.
    pub(super) norms: bool,
    pub(super) mix: Mix,
    pub(super) sure: Sure,
    pub(super) sounds: f64,

    pub(super) convolutions: Vec<Convolution>,
    pub(super) ahead: Memory,
    pub(super) back: Memory,
    pub(super) answers: usize,
    pub(super) from_ahead: Matrix,
    pub(super) from_back: Matrix,
    pub(super) answer_constant: Vec<f32>,
}

/// Fields that nobody knows. A misspelled limit would else be the same as none.
type Unknown = BTreeMap<String, Value>;

/// `model.json`.
#[derive(Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
struct Description {
    name: String,
    format: String,
    kind: String,
    file: String,
    sample_rate: i64,
    hop: i64,
    norm: String,
    mix: MixFields,
    sure: SureFields,
    sounds: f64,
    #[serde(flatten)]
    unknown: Unknown,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct MixFields {
    #[serde(flatten)]
    known: Mix,
    #[serde(flatten)]
    unknown: Unknown,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct SureFields {
    root: f64,
    third: f64,
    lately: f64,
    longer: f64,
    next: Option<NextFields>,
    #[serde(flatten)]
    unknown: Unknown,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct NextFields {
    #[serde(flatten)]
    known: SureNext,
    #[serde(flatten)]
    unknown: Unknown,
}

/// How much each side counts where both know something about a sound.
#[derive(Clone, Copy, Debug, Default, Deserialize, PartialEq, Serialize)]
#[serde(default)]
pub struct Mix {
    pub arithmetic: f64,
    pub net: f64,
}

/// What has to be true before a person may rely on a chord. A net that is more certain than it's
/// right needs higher limits. A limit that is 0 is the usual one of the ear.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Sure {
    /// How likely the root of a chord is, from 0 to 1.
    pub root: f64,
    /// The same for major or minor, when the root is right.
    pub third: f64,
    /// The same for the roots of the last seconds together.
    pub lately: f64,
    /// The same for the roots of the last minute, or 0 for no limit.
    pub longer: f64,
    /// The next chord, which has the limits above without it.
    pub next: Option<SureNext>,
}

/// What has to be true for the next chord. A `root` that is 0 is the one of [`Sure`], and another
/// limit that is 0 doesn't count.
#[derive(Clone, Copy, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct SureNext {
    /// How likely its root is, from 0 to 1.
    pub root: f64,
    /// The same for the chord that a person hears now.
    pub present: f64,
    /// The same for the roots of the last seconds together.
    pub lately: f64,
    /// The same for the roots of the last minute.
    pub longer: f64,
    /// How many seconds it lasts at least, as far as it was heard.
    pub heard: f64,
    /// How many chords a minute began lately, at most.
    pub changes: f64,
}

impl Sure {
    fn valid(&self) -> bool {
        let likely = |limit: f64| (0.0..=1.0).contains(&limit);
        let next = self.next.unwrap_or_default();
        [self.root, self.third, self.lately, self.longer]
            .into_iter()
            .all(likely)
            && [next.root, next.present, next.lately, next.longer]
                .into_iter()
                .all(likely)
            && next.heard >= 0.0
            && next.changes >= 0.0
    }
}

impl From<&SureFields> for Sure {
    fn from(fields: &SureFields) -> Self {
        let &SureFields {
            root,
            third,
            lately,
            longer,
            ..
        } = fields;
        Self {
            root,
            third,
            lately,
            longer,
            next: fields.next.as_ref().map(|next| next.known),
        }
    }
}

impl Description {
    fn check(&self) -> Result<(), String> {
        let first = |text: &str, count| text.chars().take(count).collect::<String>();
        let Mix { arithmetic, net } = self.mix.known;
        if !self.name.chars().all(readable_char) {
            return Err("name has a character that nobody can read".into());
        }
        if self.name.is_empty() || self.name.len() > 100 {
            return Err("name is empty or longer than 100 characters".into());
        }
        if self.format != FORMAT {
            return Err(format!(
                "format is {:?}, want {FORMAT:?}",
                first(&self.format, 40)
            ));
        }
        if self.kind != KIND {
            return Err(format!(
                "kind is {:?}, want {KIND:?}",
                first(&self.kind, 40)
            ));
        }
        if self.sample_rate != i64::from(RATE) {
            return Err(format!("sampleRate is {}, want {RATE}", self.sample_rate));
        }
        if self.hop != 512 && self.hop != 1024 {
            return Err(format!("hop is {}, want 512 or 1024", self.hop));
        }
        if self.norm != NORM_LAYERS && self.norm != NORM_INPUT {
            return Err(format!(
                "norm is {:?}, want {NORM_LAYERS:?} or {NORM_INPUT:?}",
                first(&self.norm, 40)
            ));
        }
        if !(net > 0.0 && net <= MOST_MIX && (0.0..=MOST_MIX).contains(&arithmetic)) {
            return Err(format!(
                "mix is {{Arithmetic:{arithmetic} Net:{net}}}, want net above 0 and arithmetic from 0 on, both up to {MOST_MIX}"
            ));
        }
        if !(0.0..=1.0).contains(&self.sounds) {
            return Err(format!(
                "sounds is {}, want a number from 0 to 1",
                self.sounds
            ));
        }
        if !Sure::from(&self.sure).valid() {
            return Err("sure has a limit below 0, or a likelihood above 1".into());
        }
        if self.file.is_empty() || self.file.contains('/') || self.file == "." || self.file == ".."
        {
            return Err(format!(
                "file is {:?}, want the name of a file beside it",
                first(&self.file, 100)
            ));
        }
        let next = self.sure.next.iter().flat_map(|next| next.unknown.keys());
        let unknown = [&self.unknown, &self.mix.unknown, &self.sure.unknown]
            .into_iter()
            .flat_map(BTreeMap::keys)
            .chain(next);
        match unknown.into_iter().next() {
            Some(field) => Err(format!("unknown field {field:?}")),
            None => Ok(()),
        }
    }
}

impl Model {
    /// Reads the net from its files. `file` returns the bytes of one of them, by its name, unless
    /// it has more than so many. The error is for a log and a condition.
    pub fn read(file: impl Fn(&str, u64) -> Result<Vec<u8>, String>) -> Result<Self, String> {
        Self::read_files(file).map_err(|err| readable(&err))
    }

    fn read_files(file: impl Fn(&str, u64) -> Result<Vec<u8>, String>) -> Result<Self, String> {
        let within = |err: String| format!("{DESCRIPTION_FILE}: {err}");
        let body = file(DESCRIPTION_FILE, MOST_DESCRIPTION)?;
        let about: Description =
            serde_json::from_slice(&body).map_err(|err| within(err.to_string()))?;
        about.check().map_err(within)?;
        let body = file(&about.file, MOST_WEIGHTS)?;
        parse(&body, about).map_err(|(file, err)| format!("{file}: {err}"))
    }

    /// Returns the net that is part of the program. ../../net/train has the scripts that made it.
    pub fn own() -> Self {
        let file = |name: &str, _| {
            Ok(match name {
                DESCRIPTION_FILE => include_bytes!("../../net/own/model.json").to_vec(),
                _ => include_bytes!("../../net/own/chords.safetensors").to_vec(),
            })
        };
        Self::read_files(file).expect("a test reads the net of the program")
    }
}

/// Whether Go's `unicode.IsPrint` would say so, or nearly: letters, marks, numbers, punctuation,
/// symbols, and the ASCII space.
fn readable_char(each: char) -> bool {
    each == ' '
        || !(each.is_control() || each.is_whitespace() || each == char::REPLACEMENT_CHARACTER)
}

/// Cuts a text that can have a piece of somebody's file in it, because it goes into the log and
/// into a condition.
fn readable(text: &str) -> String {
    const MOST: usize = 300;
    let clean = |each: char| if readable_char(each) { each } else { ' ' };
    let mut out: String = text.chars().take(MOST).map(clean).collect();
    if text.chars().nth(MOST).is_some() {
        out.push_str("...");
    }
    out
}

/// Builds the net from its weights, with the names that PyTorch gave them. The error has the name
/// of the file.
fn parse(body: &[u8], about: Description) -> Result<Model, (String, String)> {
    let sure = Sure::from(&about.sure);
    let layers = Layers::parse(body).map_err(|err| (about.file, err))?;
    Ok(Model {
        name: about.name,
        hop: about.hop as usize,
        norms: about.norm == NORM_LAYERS,
        mix: about.mix.known,
        sure,
        sounds: about.sounds,
        convolutions: layers.convolutions,
        ahead: layers.ahead,
        back: layers.back,
        answers: layers.answers,
        from_ahead: layers.from_ahead,
        from_back: layers.from_back,
        answer_constant: layers.answer_constant,
    })
}

struct Layers {
    convolutions: Vec<Convolution>,
    ahead: Memory,
    back: Memory,
    answers: usize,
    from_ahead: Matrix,
    from_back: Matrix,
    answer_constant: Vec<f32>,
}

impl Layers {
    fn parse(body: &[u8]) -> Result<Self, String> {
        let tensors = Tensors::open(body)?;
        let mut convolutions = Vec::with_capacity(LAYERS);
        let mut planes = 1;
        for (name, most) in LAYER_NAMES.into_iter().zip(MOST_PLANES) {
            let to = tensors.size(&format!("{name}.bias"), most)?;
            let constant = tensors.array(&format!("{name}.bias"), &[to])?;
            let weights = tensors.array(&format!("{name}.weight"), &[to, planes, 3, 3])?;
            let weights = weights.as_chunks().0.to_vec();
            convolutions.push(Convolution {
                from: planes,
                to,
                weights,
                constant,
            });
            planes = to;
        }
        let ahead = memory(&tensors, planes * LAST_BINS, "")?;
        let back = memory(&tensors, planes * LAST_BINS, "_reverse")?;
        if back.cells != ahead.cells {
            return Err(format!(
                "the LSTM has {} cells one way and {} the other",
                ahead.cells, back.cells
            ));
        }
        let answers = tensors.size("final_fc1.bias", MOST_ANSWERS)?;
        if answers != MOST_ANSWERS && answers != FEW_ANSWERS {
            return Err(format!(
                "final_fc1.bias has the length {answers}, want {FEW_ANSWERS} or {MOST_ANSWERS}"
            ));
        }
        let weights = tensors.array("final_fc1.weight", &[answers, 2 * ahead.cells])?;
        let rows = || weights.chunks_exact(2 * ahead.cells);
        let from_ahead: Vec<f32> = rows()
            .flat_map(|row| &row[..ahead.cells])
            .copied()
            .collect();
        let from_back: Vec<f32> = rows()
            .flat_map(|row| &row[ahead.cells..])
            .copied()
            .collect();
        Ok(Self {
            convolutions,
            answers,
            from_ahead: Matrix::new(answers, &from_ahead),
            from_back: Matrix::new(answers, &from_back),
            answer_constant: tensors.array("final_fc1.bias", &[answers])?,
            ahead,
            back,
        })
    }
}

/// Reads one direction of the LSTM. PyTorch has two constants for each gate, which only ever count
/// together.
fn memory(tensors: &Tensors, inputs: usize, direction: &str) -> Result<Memory, String> {
    let name = |of: &str| format!("lstm1.{of}_l0{direction}");
    let gates = tensors.size(&name("bias_ih"), 4 * MOST_CELLS)?;
    if !gates.is_multiple_of(4) {
        return Err(format!(
            "{} has the length {gates}, want a multiple of 4",
            name("bias_ih")
        ));
    }
    let cells = gates / 4;
    let from_input = tensors.array(&name("weight_ih"), &[gates, inputs])?;
    let from_last = tensors.array(&name("weight_hh"), &[gates, cells])?;
    let mut constant = tensors.array(&name("bias_ih"), &[gates])?;
    for (constant, other) in constant
        .iter_mut()
        .zip(tensors.array(&name("bias_hh"), &[gates])?)
    {
        *constant += other;
    }
    Ok(Memory {
        inputs,
        cells,
        from_input: Matrix::new(gates, &from_input),
        from_last: Matrix::new(gates, &from_last),
        constant,
    })
}

#[cfg(test)]
mod tests;
