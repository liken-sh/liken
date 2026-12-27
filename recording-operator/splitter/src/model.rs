//! `model.json`, which says what a model expects and what its parts are
//! called. Everything that names a part takes the name from here.

use std::path::{Path, PathBuf};
use std::{fs, io};

use serde::Deserialize;

pub const FILE_NAME: &str = "model.json";

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct Model {
    pub name: String,
    pub format: Format,
    /// The weights, a file beside `model.json`.
    pub file: String,
    pub sample_rate: u32,
    /// The samples of each channel that the model takes at once.
    pub window: usize,
    /// In the order of the model's output.
    pub parts: Vec<Part>,
}

#[derive(Clone, Copy, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum Format {
    Onnx,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(deny_unknown_fields)]
pub struct Part {
    pub name: String,
    pub key: String,
}

impl Model {
    /// Reads `model.json` in a directory.
    pub fn read(directory: &Path) -> Result<Self, String> {
        let path = directory.join(FILE_NAME);
        let failure = |error: String| format!("reading {}: {error}", path.display());
        let json = fs::read(&path).map_err(|error: io::Error| failure(error.to_string()))?;
        Self::parse(&json).map_err(failure)
    }

    fn parse(json: &[u8]) -> Result<Self, String> {
        let model: Self = serde_json::from_slice(json).map_err(|error| error.to_string())?;
        model.check()?;
        Ok(model)
    }

    /// The path of the weights.
    pub fn weights(&self, directory: &Path) -> PathBuf {
        directory.join(&self.file)
    }

    /// The seconds of music that the model takes at once.
    pub fn window_seconds(&self) -> f64 {
        self.window as f64 / f64::from(self.sample_rate)
    }

    fn check(&self) -> Result<(), String> {
        if self.file.is_empty() || self.file.contains('/') {
            return Err(format!(
                "file: got {:?}, want the name of a file beside {FILE_NAME}",
                self.file
            ));
        }
        if !(8_000..=192_000).contains(&self.sample_rate) {
            return Err(format!(
                "sampleRate: got {}, want 8000 to 192000",
                self.sample_rate
            ));
        }
        // Less has no space for a step and the music around it. More is a
        // mistake that would take all of the memory.
        if !(6.0..=60.0).contains(&self.window_seconds()) {
            return Err(format!(
                "window: got {} samples, which is {:.1} seconds, want 6 to 60 seconds",
                self.window,
                self.window_seconds()
            ));
        }
        if !(1..=31).contains(&self.parts.len()) {
            return Err(format!("parts: got {}, want 1 to 31", self.parts.len()));
        }
        for (index, part) in self.parts.iter().enumerate() {
            let is_label = !part.name.is_empty()
                && part.name.len() <= 50
                && part
                    .name
                    .bytes()
                    .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
                && !part.name.starts_with('-')
                && !part.name.ends_with('-');
            if !is_label {
                return Err(format!(
                    "parts[{index}].name: got {:?}, want a DNS label of at most 50 characters",
                    part.name
                ));
            }
            if part.key.len() != 1 || !part.key.bytes().all(|b| b.is_ascii_lowercase()) {
                return Err(format!(
                    "parts[{index}].key: got {:?}, want one letter from a to z",
                    part.key
                ));
            }
            for earlier in &self.parts[..index] {
                if earlier.name == part.name || earlier.key == part.key {
                    return Err(format!(
                        "parts[{index}]: {:?} with the key {:?} repeats a name or a key",
                        part.name, part.key
                    ));
                }
            }
        }
        Ok(())
    }
}

#[cfg(test)]
pub mod tests {
    use super::*;

    const EXAMPLE: &str = include_str!("../testdata/model.json");

    pub fn example() -> Model {
        Model::parse(EXAMPLE.as_bytes()).unwrap()
    }

    #[test]
    fn the_example_names_six_parts_and_a_window_of_seven_point_eight_seconds() {
        let model = example();
        let names: Vec<&str> = model.parts.iter().map(|p| p.name.as_str()).collect();
        assert_eq!(
            names,
            ["drums", "bass", "other", "vocals", "guitar", "piano"]
        );
        assert_eq!(model.window_seconds(), 7.8);
        assert_eq!(
            model.weights(Path::new("/model")),
            Path::new("/model/htdemucs_6s.onnx")
        );
    }

    #[test]
    fn a_wrong_value_is_named_in_the_error() {
        for (from, to, want) in [
            ("htdemucs_6s.onnx", "../a.onnx", "file: got \"../a.onnx\""),
            ("44100", "44", "sampleRate: got 44"),
            ("343980", "3000", "window: got 3000 samples"),
            ("\"drums\"", "\"Drums\"", "parts[0].name: got \"Drums\""),
            ("\"d\"", "\"dd\"", "parts[0].key: got \"dd\""),
            ("\"bass\"", "\"drums\"", "parts[1]: \"drums\""),
            ("\"onnx\"", "\"torch\"", "unknown variant `torch`"),
            ("\"window\"", "\"windows\"", "unknown field `windows`"),
        ] {
            let error = Model::parse(EXAMPLE.replace(from, to).as_bytes()).unwrap_err();
            assert!(error.contains(want), "got {error:?}, want {want:?}");
        }
    }

    #[test]
    fn a_missing_file_is_named_in_the_error() {
        let directory = tempfile::tempdir().unwrap();
        let error = Model::read(directory.path()).unwrap_err();
        assert!(error.starts_with("reading ") && error.contains("model.json: No such file"));
        fs::write(directory.path().join(FILE_NAME), EXAMPLE).unwrap();
        assert_eq!(Model::read(directory.path()), Ok(example()));
    }
}
