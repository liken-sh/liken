//! Writes the files of an image with a net for the chord finder. The weights come from a .npz file of
//! NumPy, with the names that PyTorch gave them. net/README.md has the format.
//!
//! ```sh
//! cargo run --example pack -- -name small-1 -hop 1024 -norm input -arithmetic 0.2 -net 0.3 \
//!     -license LICENSE -notice NOTICE weights.npz out
//! ```

mod numpy;

use std::collections::BTreeMap;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

use chord_ear::net::{DESCRIPTION_FILE, FORMAT, KIND, Model, RATE};
use serde_json::{Value, json};

use numpy::Array;

const WEIGHTS_FILE: &str = "chords.safetensors";

fn main() -> ExitCode {
    let arguments: Vec<String> = std::env::args().skip(1).collect();
    match run(&arguments) {
        Ok(said) => {
            println!("{said}");
            ExitCode::SUCCESS
        }
        Err(err) => {
            eprintln!("pack: {err}");
            ExitCode::FAILURE
        }
    }
}

/// What the arguments say.
struct Wish {
    about: Value,
    license: PathBuf,
    notice: PathBuf,
    weights: PathBuf,
    out: PathBuf,
}

impl Wish {
    fn read(arguments: &[String]) -> Result<Self, String> {
        let mut about = json!({
            "name": "", "format": FORMAT, "kind": KIND, "file": WEIGHTS_FILE, "sampleRate": RATE,
            "hop": 512, "norm": "layers", "mix": {"arithmetic": 0.2, "net": 0.3},
        });
        let (mut license, mut notice) = (PathBuf::new(), PathBuf::new());
        let mut left = arguments.iter();
        while let Some(flag) = left
            .as_slice()
            .first()
            .filter(|argument| argument.starts_with('-'))
        {
            left.next();
            let value = left.next().ok_or_else(|| format!("{flag} needs a value"))?;
            let number = || {
                serde_json::from_str::<Value>(value)
                    .map_err(|err| format!("{flag} is {value:?}: {err}"))
            };
            match flag.trim_start_matches('-') {
                "name" => about["name"] = json!(value),
                "norm" => about["norm"] = json!(value),
                "hop" => about["hop"] = number()?,
                "arithmetic" => about["mix"]["arithmetic"] = number()?,
                "net" => about["mix"]["net"] = number()?,
                // How likely the likeliest root has to be, so that a chord sounds at all.
                "sounds" => about["sounds"] = number()?,
                // The limits for what is sure, in JSON, if they aren't the usual ones.
                "sure" => about["sure"] = number()?,
                "license" => license = value.into(),
                "notice" => notice = value.into(),
                _ => return Err(format!("there's no flag {flag}")),
            }
        }
        match left.as_slice() {
            [weights, out] if !license.as_os_str().is_empty() && !notice.as_os_str().is_empty() => {
                Ok(Self {
                    about,
                    license,
                    notice,
                    weights: weights.into(),
                    out: out.into(),
                })
            }
            _ => Err("want -license, -notice, a .npz file, and a directory to write to".into()),
        }
    }
}

fn run(arguments: &[String]) -> Result<String, String> {
    let wish = Wish::read(arguments)?;
    let read =
        |path: &Path| std::fs::read(path).map_err(|err| format!("{}: {err}", path.display()));
    let weights = safetensors(&numpy::arrays(&read(&wish.weights)?)?);
    let mut description = serde_json::to_vec_pretty(&wish.about).map_err(|err| err.to_string())?;
    description.push(b'\n');
    let size = weights.len();
    let files = BTreeMap::from([
        (DESCRIPTION_FILE, description),
        (WEIGHTS_FILE, weights),
        ("LICENSE", read(&wish.license)?),
        ("NOTICE", read(&wish.notice)?),
    ]);
    std::fs::create_dir_all(&wish.out).map_err(|err| err.to_string())?;
    for (name, body) in &files {
        std::fs::write(wish.out.join(name), body).map_err(|err| err.to_string())?;
    }
    // The program that reads it knows best whether it's right.
    let written = |name: &str, _| {
        files
            .get(name)
            .cloned()
            .ok_or_else(|| format!("{name} is missing"))
    };
    let model = Model::read(written)
        .map_err(|err| format!("the chord finder can't use the result: {err}"))?;
    Ok(format!(
        "{} has the model {}, {size} bytes",
        wish.out.display(),
        model.name
    ))
}

fn safetensors(arrays: &BTreeMap<String, Array>) -> Vec<u8> {
    let (mut header, mut data) = (serde_json::Map::new(), Vec::new());
    for (name, array) in arrays {
        let offsets = [data.len(), data.len() + array.numbers.len()];
        header.insert(
            name.clone(),
            json!({"dtype": array.kind, "shape": array.shape, "data_offsets": offsets}),
        );
        data.extend_from_slice(&array.numbers);
    }
    let mut text = Value::Object(header).to_string().into_bytes();
    text.resize(text.len().next_multiple_of(8), b' '); // The numbers begin at a multiple of 8.
    [&(text.len() as u64).to_le_bytes(), &text[..], &data].concat()
}

#[cfg(test)]
mod tests;
