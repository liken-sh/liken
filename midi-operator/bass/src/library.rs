use std::collections::BTreeMap;
use std::fs;
use std::path::Path;

use clock::error_text;
use grid::{Label, Listed, check_labels, files_below};

use crate::Pattern;
use crate::notation::parse;

const EXTENSION: &str = ".txt";

/// Reads every file, in the order of the programs. When it can't use some, the error
/// names each of them.
pub fn load_patterns(directory: &Path) -> Result<Vec<Pattern>, String> {
    let shown = directory.display();
    let texts =
        texts(directory).map_err(|error| format!("reading the patterns in {shown}: {error}"))?;
    if texts.is_empty() {
        return Err(format!(
            "{shown} has no patterns, want some such as rock/001-straight-eighths.txt"
        ));
    }
    let named = |name: &str| {
        let has_name =
            |path: &str| Label::read(path, EXTENSION).is_ok_and(|label| label.name == name);
        texts
            .iter()
            .find(|(path, _)| has_name(path))
            .map(|(_, text)| text.as_str())
    };
    let (mut patterns, mut failed) = (Vec::new(), Vec::new());
    for (path, text) in &texts {
        let loaded = Label::read(path, EXTENSION).and_then(|label| parse(label, text, &named));
        match loaded {
            Ok(pattern) => {
                patterns.push((path, pattern));
                let labels = patterns
                    .iter()
                    .map(|(path, pattern)| (path.as_str(), &pattern.label));
                failed.extend(
                    check_labels(labels)
                        .into_iter()
                        .filter(|error| error.starts_with(&format!("{path}: "))),
                );
            }
            Err(error) => failed.push(format!("{path}: {error}")),
        }
    }
    if !failed.is_empty() {
        return Err(format!(
            "the bass can't use these files in {shown}:\n{}",
            failed.join("\n")
        ));
    }
    let mut patterns: Vec<Pattern> = patterns.into_iter().map(|(_, pattern)| pattern).collect();
    patterns.sort_by_key(|pattern| pattern.label.program);
    Ok(patterns)
}

/// Reads the files below a directory, by their path in it.
fn texts(directory: &Path) -> Result<BTreeMap<String, String>, String> {
    let read = |path: String| {
        let text = fs::read(directory.join(&path))
            .map_err(|error| format!("open {path}: {}", error_text(&error)))?;
        Ok((path, String::from_utf8_lossy(&text).into_owned()))
    };
    files_below(directory)?.into_iter().map(read).collect()
}

/// Writes the list that the operator shows in status.patterns.
pub fn describe(patterns: &[Pattern]) -> String {
    grid::describe(patterns.iter().map(|pattern| Listed {
        label: &pattern.label,
        beats: pattern.beats,
        unit: pattern.unit,
        quarter_notes_per_minute: pattern.quarter_notes_per_minute,
        form: None,
    }))
}
