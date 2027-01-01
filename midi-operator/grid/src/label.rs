use std::collections::HashMap;
use std::fmt::Write;
use std::fs;
use std::io;
use std::path::Path;

use clock::log::quoted;

/// How a person and a Program Change select a pattern. It comes from the name of its
/// file: the directory of the style, the program number, and the name.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Label {
    pub style: String,
    pub program: usize,
    pub name: String,
}

impl Label {
    /// Reads a path such as `rock/001-straight-eighths.mid`.
    pub fn read(path: &str, extension: &str) -> Result<Self, String> {
        let parts = || {
            let (style, file) = path.strip_suffix(extension)?.split_once('/')?;
            let (program, name) = file.split_once('-')?;
            let program = read_number(program)?;
            (is_word(style) && is_word(name)).then_some((style, program, name))
        };
        let (style, program, name) = parts().ok_or_else(|| {
            format!(
                "the file's name isn't <style>/<program>-<name>{extension} in lowercase letters, digits, and hyphens, such as rock/001-straight-eighths{extension}"
            )
        })?;
        if !(1..=128).contains(&program) {
            return Err(format!("the program is {program}, want 1 to 128"));
        }
        Ok(Self {
            style: style.into(),
            program,
            name: name.into(),
        })
    }

    /// The style and the name, as the log says them.
    pub fn path(&self) -> String {
        format!("{}/{}", self.style, self.name)
    }
}

/// Reads the number that the name of a file begins with, which has 1 to 3 digits.
pub(crate) fn read_number(text: &str) -> Option<usize> {
    let is_number = (1..=3).contains(&text.len()) && text.bytes().all(|byte| byte.is_ascii_digit());
    text.parse().ok().filter(|_| is_number)
}

pub(crate) fn is_word(text: &str) -> bool {
    text.split('-').all(|part| {
        !part.is_empty()
            && part
                .bytes()
                .all(|byte| byte.is_ascii_lowercase() || byte.is_ascii_digit())
    })
}

/// A pattern as the list for the operator has it.
pub struct Listed<'a> {
    pub label: &'a Label,
    pub beats: i64,
    pub unit: i64,
    pub quarter_notes_per_minute: i64,
    /// The form that the pattern has by default, when it isn't the one of its style.
    pub form: Option<&'a str>,
}

/// Writes the list that the operator shows in status.patterns.
pub fn describe<'a>(patterns: impl IntoIterator<Item = Listed<'a>>) -> String {
    let mut list = String::from("patterns:\n");
    for Listed {
        label,
        beats,
        unit,
        quarter_notes_per_minute,
        form,
    } in patterns
    {
        let form = form.map_or(String::new(), |form| format!(", form: {}", quoted(form)));
        // The names have only letters, digits, and hyphens, and quotes keep one such
        // as 1-2 or no a string.
        let _ = writeln!(
            list,
            "  - {{ name: {}, style: {}, program: {}, beats: {beats}, unit: {unit}, quarterNotesPerMinute: {quarter_notes_per_minute}{form} }}",
            quoted(&label.name),
            quoted(&label.style),
            label.program,
        );
    }
    list
}

/// Returns what to say about each file whose program or name an earlier file has.
pub fn check_labels<'a>(labels: impl IntoIterator<Item = (&'a str, &'a Label)>) -> Vec<String> {
    let mut taken = HashMap::new();
    let mut failed = Vec::new();
    for (path, label) in labels {
        for claim in [
            format!("the program {}", label.program),
            format!("the name {}", quoted(&label.name)),
        ] {
            if let Some(other) = taken.insert(claim.clone(), path) {
                failed.push(format!(
                    "{path}: {other} already has {claim}, choose another"
                ));
            }
        }
    }
    failed
}

/// Lists the files below a directory by their paths in it. Each directory is in the
/// order of its names.
pub fn files_below(directory: &Path) -> Result<Vec<String>, String> {
    let mut files = Vec::new();
    let failed = |what: &str, error: io::Error| format!("{what}: {}", clock::error_text(&error));
    if fs::metadata(directory)
        .map_err(|error| failed("stat .", error))?
        .is_dir()
    {
        walk(directory, "", &mut files)
            .map_err(|(name, error)| failed(&format!("open {name}"), error))?;
    } else {
        files.push(".".into());
    }
    Ok(files)
}

fn walk(directory: &Path, below: &str, files: &mut Vec<String>) -> Result<(), (String, io::Error)> {
    let failed = |error| {
        (
            if below.is_empty() {
                ".".into()
            } else {
                below.to_owned()
            },
            error,
        )
    };
    let mut entries: Vec<_> = fs::read_dir(directory.join(below))
        .and_then(Iterator::collect::<io::Result<_>>)
        .map_err(failed)?;
    entries.sort_by_key(fs::DirEntry::file_name);
    for entry in entries {
        let name = entry.file_name().to_string_lossy().into_owned();
        let path = if below.is_empty() {
            name
        } else {
            format!("{below}/{name}")
        };
        if entry.file_type().is_ok_and(|kind| kind.is_dir()) {
            walk(directory, &path, files)?;
        } else {
            files.push(path);
        }
    }
    Ok(())
}
