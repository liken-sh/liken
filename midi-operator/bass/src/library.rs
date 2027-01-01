use std::collections::BTreeMap;
use std::fs;
use std::path::Path;

use clock::error_text;
use clock::log::quoted;
use grid::form::{self, Named};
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

/// Checks that the patterns and the forms find each other by their names, as for the drums. An
/// image without forms plays each pattern as it is.
pub(crate) fn check_names(patterns: &[Pattern], forms: &[Named]) -> Result<(), String> {
    let names: Vec<&str> = forms.iter().map(|form| &form.name[..]).collect();
    for pattern in patterns.iter().filter(|_| !forms.is_empty()) {
        if let Some(name) = &pattern.form
            && !names.contains(&&name[..])
        {
            return Err(format!(
                "{}: form is {}, want {}",
                pattern.label.path(),
                quoted(name),
                form::either(&names)
            ));
        }
    }
    for Named { name, form, .. } in forms {
        let has = |style: &String| patterns.iter().any(|each| each.label.style == *style);
        if let Some(style) = form.default_for.iter().find(|style| !has(style)) {
            let mut styles: Vec<&str> = Vec::new();
            for Pattern { label, .. } in patterns {
                if !styles.contains(&&label.style[..]) {
                    styles.push(&label.style);
                }
            }
            return Err(format!(
                "the form {name}: no pattern has the style {}, want {}",
                quoted(style),
                form::either(&styles)
            ));
        }
        for (line, other) in form.all_patterns() {
            let found = patterns.iter().find(|pattern| pattern.label.name == other);
            let found = found.ok_or_else(|| {
                format!(
                    "the form {name}: line {line}: there's no pattern named {}",
                    quoted(other)
                )
            })?;
            if let Some((beats, unit)) = form.meter
                && (found.beats, found.unit) != (beats, unit)
            {
                return Err(format!(
                    "the form {name}: line {line}: the pattern {other} is in {}/{}, want one in {beats}/{unit}",
                    found.beats, found.unit
                ));
            }
        }
    }
    Ok(())
}

/// Writes the list that the operator shows in status.patterns and status.forms.
pub fn describe(patterns: &[Pattern], forms: &[Named]) -> String {
    let patterns = grid::describe(patterns.iter().map(|pattern| Listed {
        label: &pattern.label,
        beats: pattern.beats,
        unit: pattern.unit,
        quarter_notes_per_minute: pattern.quarter_notes_per_minute,
        form: pattern.form.as_deref(),
    }));
    patterns + &form::describe(forms)
}
